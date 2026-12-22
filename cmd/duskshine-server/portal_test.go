package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// what headscale lists, and the ids it was asked to delete
var (
	testNodes = `{"nodes":[]}`
	deleted   []string
)

// fakeHeadscale implements the few REST calls the server makes.
func fakeHeadscale(t *testing.T) *url.URL {
	var mu sync.Mutex
	users, next := map[string]string{}, 0
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/v1/user":
			var req struct{ Name string }
			json.NewDecoder(r.Body).Decode(&req)
			if users[req.Name] != "" {
				http.Error(w, "exists", http.StatusConflict)
				return
			}
			next++
			users[req.Name] = strconv.Itoa(next)
			writeJSON(w, map[string]any{"user": map[string]string{"id": users[req.Name]}})
		case r.URL.Path == "/api/v1/preauthkey":
			writeJSON(w, map[string]any{"preAuthKey": map[string]string{"id": "7", "key": "k"}})
		case r.Method == "GET" && r.URL.Path == "/api/v1/node":
			io.WriteString(w, testNodes)
		case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, "/api/v1/node/"):
			deleted = append(deleted, path.Base(r.URL.Path))
			writeJSON(w, map[string]any{})
		default: // deletes succeed
			writeJSON(w, map[string]any{})
		}
	}))
	t.Cleanup(hs.Close)
	u, _ := url.Parse(hs.URL)
	return u
}

func newTestServer(t *testing.T) (*server, *httptest.Server) {
	dir := t.TempDir()
	s := &server{hs: fakeHeadscale(t), dbPath: filepath.Join(dir, "users.json"), setPath: filepath.Join(dir, "settings.json"),
		users: map[string]user{}, lim: limiter{hits: map[string]*window{}}, settings: settings{SignupOpen: true},
		admins: map[string]bool{"boss@example.com": true}, sessions: sessions{m: map[string]session{}}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /ds/enroll", s.enroll)
	s.portalRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return s, srv
}

// do sends a request without following redirects and returns status, body and response.
func do(t *testing.T, method, u, cookie, origin string, form url.Values, hdr ...string) (int, string, *http.Response) {
	t.Helper()
	req, _ := http.NewRequest(method, u, strings.NewReader(form.Encode()))
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, b.String(), resp
}

func TestAccountLifecycle(t *testing.T) {
	s, srv := newTestServer(t)
	signup := func(email string) (int, string) {
		code, _, resp := do(t, "POST", srv.URL+"/signup", "", srv.URL, url.Values{"email": {email}, "password": {"hunter2hunter2"}, "password2": {"hunter2hunter2"}})
		for _, c := range resp.Cookies() {
			return code, c.Name + "=" + c.Value
		}
		return code, ""
	}
	code, cookie := signup("alex@example.com")
	if code != http.StatusSeeOther || cookie == "" {
		t.Fatalf("sign-up: %d %q", code, cookie)
	}
	if code, _ := signup("Alex@Example.com"); code != http.StatusConflict {
		t.Errorf("second sign-up with the same email: %d, want 409", code)
	}

	// signing in on a device
	enroll := func(pass string) (int, string) {
		req, _ := http.NewRequest("POST", srv.URL+"/ds/enroll", strings.NewReader(`{"Email":"alex@example.com","Password":"`+pass+`","Machine":"m1"}`))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]string
		json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out["auth_key"] + out["error"]
	}
	if code, key := enroll("hunter2hunter2"); code != 200 || key != "k" {
		t.Errorf("enroll: %d %q", code, key)
	}
	if code, msg := enroll("wrong-password"); code != 401 || msg != "Wrong email or password." {
		t.Errorf("enroll with a wrong password: %d %q", code, msg)
	}

	// what must be refused
	form := url.Values{"action": {"delete"}, "current": {"hunter2hunter2"}}
	if code, _, _ := do(t, "POST", srv.URL+"/account", cookie, "https://evil.example", form); code != http.StatusForbidden {
		t.Errorf("cross-site post: %d, want 403", code)
	}
	if code, _, _ := do(t, "GET", srv.URL+"/admin", cookie, "", nil); code != http.StatusSeeOther {
		t.Errorf("admin page as a normal account: %d, want a redirect", code)
	}
	if do(t, "POST", srv.URL+"/account", cookie, srv.URL, url.Values{"action": {"delete"}, "current": {"nope-nope-nope"}}); len(s.users) != 1 {
		t.Error("account deleted with a wrong password")
	}

	// deleting your own account
	if code, _, _ := do(t, "POST", srv.URL+"/account", cookie, srv.URL, form); code != http.StatusSeeOther || len(s.users) != 0 {
		t.Errorf("delete own account: %d, %d users left", code, len(s.users))
	}
	if b, _ := os.ReadFile(s.dbPath); strings.Contains(string(b), "alex@") {
		t.Error("deleted account is still on disk")
	}

	// admins can't: their address would be free for anyone to sign up with
	_, boss := signup("boss@example.com")
	if do(t, "POST", srv.URL+"/account", boss, srv.URL, form); len(s.users) != 1 {
		t.Error("an admin account deleted itself")
	}
	if code, body, _ := do(t, "GET", srv.URL+"/admin", boss, "", nil); code != 200 || !strings.Contains(body, "boss@example.com") {
		t.Errorf("admin page as admin: %d", code)
	}
}

func TestSignedOutDevicesGoAway(t *testing.T) {
	testNodes = `{"nodes":[
		{"id":"1","givenName":"on","online":true,"user":{"id":"9"},"expiry":null},
		{"id":"2","givenName":"off","user":{"id":"9"},"expiry":"0001-01-01T00:00:00Z"},
		{"id":"3","givenName":"later","user":{"id":"9"},"expiry":"2999-01-01T00:00:00Z"},
		{"id":"4","givenName":"gone","user":{"id":"9"},"expiry":"2026-01-01T00:00:00Z"}]}`
	deleted = nil
	defer func() { testNodes = `{"nodes":[]}` }()
	s, _ := newTestServer(t)
	devs, err := s.devices()
	if err != nil || len(devs["9"]) != 3 {
		t.Errorf("listed %v, %v; want the 3 that didn't sign out", devs, err)
	}
	if s.dropNodes("test", hsNode.signedOut); !slices.Equal(deleted, []string{"4"}) {
		t.Errorf("deleted %v, want only 4", deleted)
	}
}

func TestLanguage(t *testing.T) {
	_, srv := newTestServer(t)
	for _, c := range []struct{ path, accept, cookie, want string }{
		{"/", "", "", "en"}, {"/", "fr-FR,fr;q=0.9", "", "en"}, {"/", "es-CO,es;q=0.9,en;q=0.8", "", "es"},
		{"/", "en-US,en;q=0.9,es;q=0.8", "", "en"}, {"/?lang=es", "en", "", "es"}, {"/", "en", "ds_lang=es", "es"}, {"/?lang=xx", "", "", "en"},
	} {
		_, body, _ := do(t, "GET", srv.URL+c.path, c.cookie, "", nil, "Accept-Language", c.accept)
		if !strings.Contains(body, `<html lang="`+c.want+`">`) {
			t.Errorf("%+v: got another language", c)
		}
	}
}

// TestSpanish catches text added without a translation.
func TestSpanish(t *testing.T) {
	var src string
	for _, f := range []string{"portal.html", "portal.go", "main.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src += string(b)
	}
	for _, re := range []string{`{{t "([^"]+)"}}`, `(?:Title|p\.Error|p\.Notice)(?:, code)?(?:: | = )"([^"]+)"`, `(?:Status\w+, |errBadInput\()"([A-Z][^"]+)"`} {
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(src, -1) {
			if esText[m[1]] == "" {
				t.Errorf("no Spanish for %q", m[1])
			}
		}
	}
	for s := range esText {
		if !strings.Contains(src, `"`+s+`"`) && s != "days" {
			t.Errorf("unused translation %q", s)
		}
	}
}
