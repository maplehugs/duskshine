// duskshine-server: email/password accounts in front of headscale.
//
// The server only introduces devices: an account maps to a headscale user, and
// logging in on a device hands it a one-shot pre-auth key so it can join the
// mesh. Streams go peer to peer (or via headscale's DERP relay when NAT
// traversal fails). Everything outside /ds/ is reverse-proxied to headscale, so
// a self-hoster exposes a single HTTPS port (plus UDP 3478 for STUN).
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type user struct {
	Hash []byte `json:"hash"`
	HSID string `json:"hs_id"` // headscale user id
}

type server struct {
	hs      *url.URL
	hsKey   string
	dbPath  string
	trustXF bool

	mu    sync.Mutex // guards users and the db file
	users map[string]user

	lim limiter
}

func main() {
	hs, err := url.Parse(env("HEADSCALE_URL", "http://headscale:8080"))
	if err != nil {
		log.Fatal(err)
	}
	s := &server{
		hs:      hs,
		hsKey:   os.Getenv("HEADSCALE_API_KEY"),
		dbPath:  env("DUSKSHINE_DB", "/data/users.json"),
		trustXF: os.Getenv("TRUST_PROXY") == "1",
		users:   map[string]user{},
		lim:     limiter{hits: map[string]*window{}},
	}
	if s.hsKey == "" {
		log.Fatal("HEADSCALE_API_KEY is required (headscale apikeys create)")
	}
	if b, err := os.ReadFile(s.dbPath); err == nil {
		if err := json.Unmarshal(b, &s.users); err != nil {
			log.Fatal(err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Fatal(err)
	}

	proxy := &httputil.ReverseProxy{
		Rewrite:       func(r *httputil.ProxyRequest) { r.SetURL(hs); r.SetXForwarded() },
		FlushInterval: -1,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /ds/enroll", s.enroll)
	mux.HandleFunc("GET /ds/health", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.Handle("/api/", http.NotFoundHandler()) // headscale's admin API stays internal
	mux.Handle("/", proxy)

	addr := env("LISTEN", ":8000")
	log.Printf("duskshine-server on %s, headscale at %s, %d accounts", addr, hs, len(s.users))
	log.Fatal(http.ListenAndServe(addr, mux))
}

type enrollReq struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Create   bool   `json:"create"`
}

// enroll logs a device in (or creates the account) and returns a one-shot
// pre-auth key for the account's headscale user.
func (s *server) enroll(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	var req enrollReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		httpErr(w, http.StatusBadRequest, "bad json")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if a, err := mail.ParseAddress(email); err != nil || a.Address != email || len(email) > 254 {
		httpErr(w, http.StatusBadRequest, "invalid email")
		return
	}
	if len(req.Password) < 8 || len(req.Password) > 72 { // bcrypt caps at 72 bytes
		httpErr(w, http.StatusBadRequest, "password must be 8-72 characters")
		return
	}
	if !s.lim.ok("fail:"+ip, 10, 15*time.Minute) {
		httpErr(w, http.StatusTooManyRequests, "too many attempts, try later")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	u, exists := s.users[email]
	switch {
	case req.Create && exists:
		httpErr(w, http.StatusConflict, "account already exists")
		return
	case req.Create:
		if !s.lim.ok("create:"+ip, 5, time.Hour) {
			httpErr(w, http.StatusTooManyRequests, "too many new accounts from this address")
			return
		}
		s.lim.hit("create:" + ip)
		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			httpErr(w, http.StatusInternalServerError, "hash failed")
			return
		}
		id, err := s.hsCreateUser(email)
		if err != nil {
			log.Printf("create user: %v", err)
			httpErr(w, http.StatusBadGateway, "control server error")
			return
		}
		u = user{Hash: hash, HSID: id}
		s.users[email] = u
		if err := s.save(); err != nil {
			log.Printf("save: %v", err)
			httpErr(w, http.StatusInternalServerError, "could not save account")
			return
		}
	default:
		// compare against a dummy hash when the account is missing so timing doesn't leak which emails exist
		hash := u.Hash
		if !exists {
			hash = dummyHash
		}
		if bcrypt.CompareHashAndPassword(hash, []byte(req.Password)) != nil || !exists {
			s.lim.hit("fail:" + ip)
			httpErr(w, http.StatusUnauthorized, "wrong email or password")
			return
		}
	}

	key, err := s.hsPreAuthKey(u.HSID)
	if err != nil {
		log.Printf("preauthkey: %v", err)
		httpErr(w, http.StatusBadGateway, "control server error")
		return
	}
	writeJSON(w, map[string]string{"auth_key": key})
}

var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("duskshine-dummy"), bcrypt.DefaultCost)

func (s *server) save() error {
	b, err := json.MarshalIndent(s.users, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.dbPath + ".tmp"
	if err := os.MkdirAll(filepath.Dir(s.dbPath), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.dbPath)
}

// --- headscale REST API ---

func (s *server) hsCreateUser(email string) (string, error) {
	sum := sha256.Sum256([]byte(email))
	var out struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	err := s.hsCall("POST", "/api/v1/user", map[string]any{
		"name":  "u-" + hex.EncodeToString(sum[:8]),
		"email": email,
	}, &out)
	return out.User.ID, err
}

func (s *server) hsPreAuthKey(userID string) (string, error) {
	var out struct {
		PreAuthKey struct {
			Key string `json:"key"`
		} `json:"preAuthKey"`
	}
	err := s.hsCall("POST", "/api/v1/preauthkey", map[string]any{
		"user":       userID,
		"reusable":   false,
		"ephemeral":  false,
		"expiration": time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339),
	}, &out)
	if err == nil && out.PreAuthKey.Key == "" {
		err = errors.New("empty key")
	}
	return out.PreAuthKey.Key, err
}

func (s *server) hsCall(method, path string, body, out any) error {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, s.hs.JoinPath(path).String(), bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+s.hsKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		var e bytes.Buffer
		e.ReadFrom(resp.Body)
		return fmt.Errorf("%s %s: %s %s", method, path, resp.Status, e.String())
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// --- helpers ---

func (s *server) clientIP(r *http.Request) string {
	if s.trustXF {
		// the proxy in front appends the address it saw; take the last hop
		if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
			parts := strings.Split(xf, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

// limiter counts events per key in fixed windows.
// ponytail: in-memory, resets on restart and isn't shared between replicas; fine for one instance.
type limiter struct {
	mu   sync.Mutex
	hits map[string]*window
}

type window struct {
	n     int
	reset time.Time
}

func (l *limiter) ok(key string, max int, per time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.hits[key]
	if w == nil || time.Now().After(w.reset) {
		l.hits[key] = &window{reset: time.Now().Add(per)}
		return true
	}
	return w.n < max
}

func (l *limiter) hit(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.hits[key]; w != nil {
		w.n++
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
