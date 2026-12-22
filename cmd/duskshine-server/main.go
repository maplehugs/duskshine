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
	Hash    []byte    `json:"hash"`
	HSID    string    `json:"hs_id"` // headscale user id
	Created time.Time `json:"created,omitempty"`
	// Machines maps a device's machine-id hash to the preauth key it last
	// enrolled with, so enrolling the same pc again replaces its old node.
	Machines map[string]string `json:"machines,omitempty"`
}

type server struct {
	hs      *url.URL
	hsKey   string
	dbPath  string
	trustXF bool

	mu    sync.Mutex // guards users and the db file
	users map[string]user

	lim limiter

	settings settings // guarded by mu
	setPath  string
	admins   map[string]bool
	sessions sessions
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
	s.setPath = filepath.Join(filepath.Dir(s.dbPath), "settings.json")
	s.settings = settings{SignupOpen: true}
	if b, err := os.ReadFile(s.setPath); err == nil {
		if err := json.Unmarshal(b, &s.settings); err != nil {
			log.Fatal(err)
		}
	}
	s.admins = map[string]bool{}
	for _, e := range strings.Split(os.Getenv("ADMIN_EMAILS"), ",") {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			s.admins[e] = true
		}
	}
	s.sessions.m = map[string]session{}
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
	s.portalRoutes(mux)
	mux.HandleFunc("GET /ds/health", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.Handle("/api/", http.NotFoundHandler()) // headscale's admin API stays internal
	mux.Handle("/", proxy)

	addr := env("LISTEN", ":8000")
	log.Printf("duskshine-server on %s, headscale at %s, %d accounts", addr, hs, len(s.users))
	log.Fatal(http.ListenAndServe(addr, mux))
}

// errBadInput is returned by checkCreds with a message safe to show users.
type errBadInput string

func (e errBadInput) Error() string { return string(e) }

func checkCreds(email, password string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if a, err := mail.ParseAddress(email); err != nil || a.Address != email || len(email) > 254 {
		return "", errBadInput("email inválido")
	}
	if len(password) < 8 || len(password) > 72 { // bcrypt caps at 72 bytes
		return "", errBadInput("la contraseña debe tener entre 8 y 72 caracteres")
	}
	return email, nil
}

// createAccount makes a new account; it returns an HTTP status and a message for the user.
func (s *server) createAccount(email, password, ip string) (int, string) {
	email, err := checkCreds(email, password)
	if err != nil {
		return http.StatusBadRequest, err.Error()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.users[email]; exists {
		return http.StatusConflict, "ese email ya tiene una cuenta"
	}
	if ip != "" { // admins create accounts without the sign-up limit
		if !s.lim.ok("create:"+ip, 5, time.Hour) {
			return http.StatusTooManyRequests, "demasiadas cuentas nuevas desde esta conexión, intenta más tarde"
		}
		s.lim.hit("create:" + ip)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return http.StatusInternalServerError, "algo falló"
	}
	id, err := s.hsCreateUser(email)
	if err != nil {
		log.Printf("create user: %v", err)
		return http.StatusBadGateway, "algo falló, intenta de nuevo"
	}
	s.users[email] = user{Hash: hash, HSID: id, Created: time.Now().UTC()}
	if err := s.save(); err != nil {
		log.Printf("save: %v", err)
		return http.StatusInternalServerError, "no se pudo guardar la cuenta"
	}
	return http.StatusOK, ""
}

// enroll logs a device in and returns a one-shot pre-auth key for the
// account's headscale user. Accounts are made on the web page, not here.
func (s *server) enroll(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	var req struct{ Email, Password, Machine, Host string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		httpErr(w, http.StatusBadRequest, "bad json")
		return
	}
	email, err := checkCreds(req.Email, req.Password)
	if err != nil {
		httpErr(w, http.StatusUnauthorized, "email o contraseña incorrectos")
		return
	}
	if !s.lim.ok("fail:"+ip, 10, 15*time.Minute) {
		httpErr(w, http.StatusTooManyRequests, "demasiados intentos, espera un rato")
		return
	}

	s.mu.Lock()
	u, exists := s.users[email]
	s.mu.Unlock()
	// compare against a dummy hash when the account is missing so timing doesn't leak which emails exist
	hash := u.Hash
	if !exists {
		hash = dummyHash
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(req.Password)) != nil || !exists {
		s.lim.hit("fail:" + ip)
		httpErr(w, http.StatusUnauthorized, "email o contraseña incorrectos")
		return
	}

	key, keyID, err := s.hsPreAuthKey(u.HSID)
	if err != nil {
		log.Printf("preauthkey: %v", err)
		httpErr(w, http.StatusBadGateway, "control server error")
		return
	}
	if m := req.Machine; m != "" && len(m) <= 64 {
		s.mu.Lock()
		old := s.users[email].Machines[m]
		u := s.users[email]
		if u.Machines == nil {
			u.Machines = map[string]string{}
		}
		u.Machines[m] = keyID
		s.users[email] = u
		err := s.save()
		s.mu.Unlock()
		if err != nil {
			log.Printf("save: %v", err)
		}
		if old != "" {
			s.dropNodes(u.HSID, func(keyID, _ string, _ bool) bool { return keyID == old })
		} else if h := req.Host; h != "" && !strings.EqualFold(h, "localhost") {
			// first enroll since we track machines: its earlier copies are the
			// offline nodes with the same hostname
			s.dropNodes(u.HSID, func(_, host string, online bool) bool { return !online && strings.EqualFold(host, h) })
		}
	}
	writeJSON(w, map[string]string{"auth_key": key})
}

var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("duskshine-dummy"), bcrypt.DefaultCost)

func (s *server) save() error { return writeJSONFile(s.dbPath, s.users) }

func writeJSONFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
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

func (s *server) hsPreAuthKey(userID string) (key, id string, err error) {
	var out struct {
		PreAuthKey struct {
			Key string `json:"key"`
			ID  string `json:"id"`
		} `json:"preAuthKey"`
	}
	err = s.hsCall("POST", "/api/v1/preauthkey", map[string]any{
		"user":       userID,
		"reusable":   false,
		"ephemeral":  false,
		"expiration": time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339),
	}, &out)
	if err == nil && out.PreAuthKey.Key == "" {
		err = errors.New("empty key")
	}
	return out.PreAuthKey.Key, out.PreAuthKey.ID, err
}

// dropNodes deletes the account's nodes that match: the old entries of a pc
// that just enrolled again.
func (s *server) dropNodes(userID string, match func(keyID, host string, online bool) bool) {
	var out struct {
		Nodes []struct {
			ID, Name   string // Name is the hostname the device reported
			Online     bool
			User       struct{ ID string }
			PreAuthKey struct{ ID string }
		}
	}
	if err := s.hsCall("GET", "/api/v1/node", nil, &out); err != nil {
		log.Printf("list nodes: %v", err)
		return
	}
	for _, n := range out.Nodes {
		if n.User.ID == userID && match(n.PreAuthKey.ID, n.Name, n.Online) {
			log.Printf("replacing old node %s (%s)", n.ID, n.Name)
			if err := s.hsCall("DELETE", "/api/v1/node/"+url.PathEscape(n.ID), nil, &struct{}{}); err != nil {
				log.Printf("delete node %s: %v", n.ID, err)
			}
		}
	}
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
