package main

// The web portal: sign-up, a page where people manage their own devices, and
// an admin page (for ADMIN_EMAILS) to manage accounts, open/close sign-up and
// set up a captcha. Server-rendered forms, no JavaScript of our own.

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type settings struct {
	SignupOpen bool    `json:"signup_open"`
	Captcha    captcha `json:"captcha"`
}

// captcha is one of the widget providers that share the same siteverify protocol.
type captcha struct {
	Provider string `json:"provider"` // "", turnstile, recaptcha, hcaptcha
	SiteKey  string `json:"site_key"`
	Secret   string `json:"secret"`
}

var captchaProviders = map[string]struct {
	Name, Script, Class, Field, Verify, Origins string
}{
	"turnstile": {"Cloudflare Turnstile", "https://challenges.cloudflare.com/turnstile/v0/api.js", "cf-turnstile", "cf-turnstile-response",
		"https://challenges.cloudflare.com/turnstile/v0/siteverify", "https://challenges.cloudflare.com"},
	"recaptcha": {"Google reCAPTCHA v2", "https://www.google.com/recaptcha/api.js", "g-recaptcha", "g-recaptcha-response",
		"https://www.google.com/recaptcha/api/siteverify", "https://www.google.com https://www.gstatic.com"},
	"hcaptcha": {"hCaptcha", "https://js.hcaptcha.com/1/api.js", "h-captcha", "h-captcha-response",
		"https://api.hcaptcha.com/siteverify", "https://hcaptcha.com https://*.hcaptcha.com"},
}

func (c captcha) on() bool {
	_, ok := captchaProviders[c.Provider]
	return ok && c.SiteKey != "" && c.Secret != ""
}

// verify checks the widget's token with the provider. Without a captcha set up it always passes.
func (c captcha) verify(r *http.Request, ip string) bool {
	if !c.on() {
		return true
	}
	p := captchaProviders[c.Provider]
	tok := r.PostFormValue(p.Field)
	if tok == "" {
		return false
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).PostForm(p.Verify, url.Values{"secret": {c.Secret}, "response": {tok}, "remoteip": {ip}})
	if err != nil {
		log.Printf("captcha verify: %v", err)
		return false
	}
	defer resp.Body.Close()
	var out struct{ Success bool }
	json.NewDecoder(resp.Body).Decode(&out)
	return out.Success
}

// --- sessions ---

type session struct {
	email string
	exp   time.Time
}

// ponytail: in-memory sessions, everyone logs in again after a restart; persist them if that bothers anyone
type sessions struct {
	mu sync.Mutex
	m  map[string]session
}

const sessionCookie = "ds_session"

func (s *server) startSession(w http.ResponseWriter, r *http.Request, email string) {
	b := make([]byte, 32)
	rand.Read(b)
	tok := hex.EncodeToString(b)
	s.sessions.mu.Lock()
	now := time.Now()
	for k, v := range s.sessions.m {
		if now.After(v.exp) {
			delete(s.sessions.m, k)
		}
	}
	s.sessions.m[tok] = session{email, now.Add(7 * 24 * time.Hour)}
	s.sessions.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: tok, Path: "/", MaxAge: 7 * 24 * 3600,
		HttpOnly: true, Secure: strings.HasPrefix(publicURL(r), "https"), SameSite: http.SameSiteStrictMode})
}

// who returns the signed-in account's email, or "" (also when the account was deleted).
func (s *server) who(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	s.sessions.mu.Lock()
	sess, ok := s.sessions.m[c.Value]
	s.sessions.mu.Unlock()
	if !ok || time.Now().After(sess.exp) {
		return ""
	}
	s.mu.Lock()
	_, exists := s.users[sess.email]
	s.mu.Unlock()
	if !exists {
		return ""
	}
	return sess.email
}

func (s *server) endSessions(email string, keep string) {
	s.sessions.mu.Lock()
	defer s.sessions.mu.Unlock()
	for k, v := range s.sessions.m {
		if v.email == email && k != keep {
			delete(s.sessions.m, k)
		}
	}
}

// --- pages ---

//go:embed portal.html
var portalFS embed.FS

//go:embed static
var staticFS embed.FS

var portalTmpl = template.Must(template.New("").Funcs(template.FuncMap{
	"since": func(t time.Time) string {
		if t.IsZero() {
			return "—"
		}
		d := time.Since(t)
		switch {
		case d < time.Minute:
			return "ahora"
		case d < time.Hour:
			return strconv.Itoa(int(d.Minutes())) + " min"
		case d < 48*time.Hour:
			return strconv.Itoa(int(d.Hours())) + " h"
		}
		return strconv.Itoa(int(d.Hours()/24)) + " días"
	},
}).ParseFS(portalFS, "portal.html"))

type device struct {
	ID, Name, OS string
	Online       bool
	LastSeen     time.Time
}

type accountRow struct {
	Email   string
	Created time.Time
	Devices int
	Online  int
	Admin   bool
}

type page struct {
	Page, Title   string
	Server        string
	Email         string // signed-in account
	Admin         bool
	Error, Notice string
	Form          string // email to refill
	SignupOpen    bool
	Captcha       captcha
	CaptchaClass  string
	CaptchaScript string
	Devices       []device
	Accounts      []accountRow
	TotalDevices  int
	OnlineDevices int
	Providers     map[string]string
	CaptchaSet    bool
}

func (s *server) render(w http.ResponseWriter, r *http.Request, p page, code int) {
	s.mu.Lock()
	p.SignupOpen, p.Captcha = s.settings.SignupOpen, s.settings.Captcha
	s.mu.Unlock()
	p.Server = publicURL(r)
	p.Admin = p.Email != "" && s.admins[p.Email]
	script, frames := "'none'", "'none'"
	if p.Captcha.on() && (p.Page == "signup" || p.Page == "login") {
		cp := captchaProviders[p.Captcha.Provider]
		p.CaptchaClass, p.CaptchaScript = cp.Class, cp.Script
		script, frames = cp.Origins, cp.Origins
	}
	p.Captcha.Secret = "" // never rendered
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; media-src 'self'; script-src "+script+
		"; frame-src "+frames+"; connect-src "+script+"; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.WriteHeader(code)
	if err := portalTmpl.ExecuteTemplate(w, "page", p); err != nil {
		log.Printf("render %s: %v", p.Page, err)
	}
}

func (s *server) portalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		s.render(w, r, page{Page: "home", Title: "Tus computadoras, desde cualquier lado", Email: s.who(r)}, http.StatusOK)
	})
	static := http.FileServerFS(staticFS)
	mux.Handle("GET /static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		static.ServeHTTP(w, r)
	}))
	mux.HandleFunc("GET /signup", s.signupPage)
	mux.HandleFunc("POST /signup", s.post(s.signupPage))
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.post(s.loginPage))
	mux.HandleFunc("POST /logout", s.post(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(sessionCookie); err == nil {
			s.sessions.mu.Lock()
			delete(s.sessions.m, c.Value)
			s.sessions.mu.Unlock()
		}
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1})
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	}))
	mux.HandleFunc("GET /account", s.signedIn(s.accountPage))
	mux.HandleFunc("POST /account", s.post(s.signedIn(s.accountPage)))
	mux.HandleFunc("GET /admin", s.signedIn(s.adminPage))
	mux.HandleFunc("POST /admin", s.post(s.signedIn(s.adminPage)))
}

// post guards form posts against cross-site requests (on top of the SameSite cookie).
func (s *server) post(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && o != publicURL(r) {
			http.Error(w, "cross-site request", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		h(w, r)
	}
}

func (s *server) signedIn(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.who(r) == "" {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		h(w, r)
	}
}

func (s *server) signupPage(w http.ResponseWriter, r *http.Request) {
	p := page{Page: "signup", Title: "Crear cuenta", Email: s.who(r)}
	if r.Method != http.MethodPost {
		s.render(w, r, p, http.StatusOK)
		return
	}
	s.mu.Lock()
	open, cap := s.settings.SignupOpen, s.settings.Captcha
	s.mu.Unlock()
	ip := s.clientIP(r)
	p.Form = r.PostFormValue("email")
	pass := r.PostFormValue("password")
	code := http.StatusBadRequest
	switch {
	case !open:
		p.Error, code = "El registro está cerrado en este servidor.", http.StatusForbidden
	case pass != r.PostFormValue("password2"):
		p.Error = "Las contraseñas no coinciden."
	case !cap.verify(r, ip):
		p.Error = "Completa la verificación de que no eres un robot."
	default:
		var msg string
		if code, msg = s.createAccount(p.Form, pass, ip); code == http.StatusOK {
			email, _ := checkCreds(p.Form, pass)
			s.startSession(w, r, email)
			http.Redirect(w, r, "/account?new=1", http.StatusSeeOther)
			return
		}
		p.Error = upper(msg)
	}
	s.render(w, r, p, code)
}

func (s *server) loginPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		if s.who(r) != "" {
			http.Redirect(w, r, "/account", http.StatusSeeOther)
			return
		}
		s.render(w, r, page{Page: "login", Title: "Iniciar sesión"}, http.StatusOK)
		return
	}
	p := page{Page: "login", Title: "Iniciar sesión", Form: r.PostFormValue("email")}
	ip := s.clientIP(r)
	s.mu.Lock()
	cap := s.settings.Captcha
	s.mu.Unlock()
	if !s.lim.ok("fail:"+ip, 10, 15*time.Minute) {
		p.Error = "Demasiados intentos, espera un rato."
		s.render(w, r, p, http.StatusTooManyRequests)
		return
	}
	if !cap.verify(r, ip) {
		p.Error = "Completa la verificación de que no eres un robot."
		s.render(w, r, p, http.StatusBadRequest)
		return
	}
	email, ok := s.checkPassword(p.Form, r.PostFormValue("password"))
	if !ok {
		s.lim.hit("fail:" + ip)
		p.Error = "Email o contraseña incorrectos."
		s.render(w, r, p, http.StatusUnauthorized)
		return
	}
	s.startSession(w, r, email)
	http.Redirect(w, r, "/account", http.StatusSeeOther)
}

// checkPassword compares in constant-ish time whether or not the account exists.
func (s *server) checkPassword(email, password string) (string, bool) {
	email, err := checkCreds(email, password)
	s.mu.Lock()
	u, exists := s.users[email]
	s.mu.Unlock()
	hash := u.Hash
	if !exists || err != nil {
		hash = dummyHash
	}
	ok := bcrypt.CompareHashAndPassword(hash, []byte(password)) == nil && exists && err == nil
	return email, ok
}

func (s *server) accountPage(w http.ResponseWriter, r *http.Request) {
	email := s.who(r)
	p := page{Page: "account", Title: "Tu cuenta", Email: email}
	if r.URL.Query().Get("new") == "1" {
		p.Notice = "Cuenta creada. Descarga duskshine e inicia sesión con este email."
	}
	if r.Method == http.MethodPost {
		switch r.PostFormValue("action") {
		case "device-delete":
			if err := s.deleteDevice(email, r.PostFormValue("id")); err != nil {
				p.Error = "No se pudo quitar el dispositivo."
			} else {
				p.Notice = "Dispositivo quitado. Tendrá que iniciar sesión otra vez."
			}
		case "password":
			cur, n1, n2 := r.PostFormValue("current"), r.PostFormValue("new"), r.PostFormValue("new2")
			if _, ok := s.checkPassword(email, cur); !ok {
				p.Error = "La contraseña actual no es correcta."
			} else if n1 != n2 {
				p.Error = "Las contraseñas nuevas no coinciden."
			} else if err := s.setPassword(email, n1); err != nil {
				p.Error = upper(err.Error())
			} else {
				c, _ := r.Cookie(sessionCookie)
				s.endSessions(email, c.Value)
				p.Notice = "Contraseña cambiada."
			}
		}
	}
	devs, err := s.devices()
	if err != nil {
		log.Printf("devices: %v", err)
		p.Error = "No se pudo leer la lista de dispositivos."
	}
	s.mu.Lock()
	id := s.users[email].HSID
	s.mu.Unlock()
	p.Devices = devs[id]
	s.render(w, r, p, http.StatusOK)
}

func (s *server) adminPage(w http.ResponseWriter, r *http.Request) {
	email := s.who(r)
	if !s.admins[email] {
		http.Redirect(w, r, "/account", http.StatusSeeOther)
		return
	}
	p := page{Page: "admin", Title: "Administración", Email: email, Providers: map[string]string{}}
	for k, v := range captchaProviders {
		p.Providers[k] = v.Name
	}
	if r.Method == http.MethodPost {
		target := strings.ToLower(strings.TrimSpace(r.PostFormValue("email")))
		switch r.PostFormValue("action") {
		case "settings":
			s.mu.Lock()
			st := s.settings
			st.SignupOpen = r.PostFormValue("signup_open") == "on"
			st.Captcha.Provider = r.PostFormValue("captcha_provider")
			if _, ok := captchaProviders[st.Captcha.Provider]; !ok {
				st.Captcha.Provider = ""
			}
			st.Captcha.SiteKey = strings.TrimSpace(r.PostFormValue("captcha_site_key"))
			if sec := strings.TrimSpace(r.PostFormValue("captcha_secret")); sec != "" {
				st.Captcha.Secret = sec // blank keeps the saved secret
			}
			err := writeJSONFile(s.setPath, st)
			if err == nil {
				s.settings = st
			}
			s.mu.Unlock()
			if err != nil {
				p.Error = "No se pudieron guardar los ajustes."
			} else {
				p.Notice = "Ajustes guardados."
			}
		case "create":
			if code, msg := s.createAccount(target, r.PostFormValue("password"), ""); code != http.StatusOK {
				p.Error, p.Form = upper(msg), target
			} else {
				p.Notice = "Cuenta " + target + " creada."
			}
		case "password":
			if err := s.setPassword(target, r.PostFormValue("password")); err != nil {
				p.Error = upper(err.Error())
			} else {
				s.endSessions(target, "")
				p.Notice = "Contraseña de " + target + " cambiada."
			}
		case "delete":
			if target == email {
				p.Error = "No puedes borrar tu propia cuenta desde aquí."
			} else if err := s.deleteAccount(target); err != nil {
				log.Printf("delete %s: %v", target, err)
				p.Error = "No se pudo borrar la cuenta."
			} else {
				p.Notice = "Cuenta " + target + " borrada."
			}
		}
	}
	devs, err := s.devices()
	if err != nil {
		log.Printf("devices: %v", err)
		p.Error = "No se pudo leer la lista de dispositivos."
	}
	s.mu.Lock()
	for e, u := range s.users {
		row := accountRow{Email: e, Created: u.Created, Devices: len(devs[u.HSID]), Admin: s.admins[e]}
		for _, d := range devs[u.HSID] {
			if d.Online {
				row.Online++
			}
		}
		p.TotalDevices += row.Devices
		p.OnlineDevices += row.Online
		p.Accounts = append(p.Accounts, row)
	}
	p.CaptchaSet = s.settings.Captcha.Secret != ""
	s.mu.Unlock()
	sort.Slice(p.Accounts, func(i, j int) bool { return p.Accounts[i].Email < p.Accounts[j].Email })
	s.render(w, r, p, http.StatusOK)
}

func upper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// --- account operations ---

func (s *server) setPassword(email, password string) error {
	if _, err := checkCreds(email, password); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[email]
	if !ok {
		return errBadInput("esa cuenta no existe")
	}
	u.Hash = hash
	s.users[email] = u
	return s.save()
}

// devices lists every headscale node, grouped by headscale user id.
func (s *server) devices() (map[string][]device, error) {
	var out struct {
		Nodes []struct {
			ID, GivenName string
			Online        bool
			LastSeen      time.Time
			User          struct{ ID string }
		}
	}
	if err := s.hsCall("GET", "/api/v1/node", nil, &out); err != nil {
		return map[string][]device{}, err
	}
	m := map[string][]device{}
	for _, n := range out.Nodes {
		m[n.User.ID] = append(m[n.User.ID], device{ID: n.ID, Name: n.GivenName, Online: n.Online, LastSeen: n.LastSeen})
	}
	for _, d := range m {
		sort.Slice(d, func(i, j int) bool { return d[i].Name < d[j].Name })
	}
	return m, nil
}

func (s *server) deleteDevice(email, id string) error {
	devs, err := s.devices()
	if err != nil {
		return err
	}
	s.mu.Lock()
	hsid := s.users[email].HSID
	s.mu.Unlock()
	for _, d := range devs[hsid] {
		if d.ID == id { // only the account's own devices
			return s.hsCall("DELETE", "/api/v1/node/"+url.PathEscape(id), nil, &struct{}{})
		}
	}
	return errBadInput("not your device")
}

func (s *server) deleteAccount(email string) error {
	s.mu.Lock()
	u, ok := s.users[email]
	s.mu.Unlock()
	if !ok {
		return errBadInput("no such account")
	}
	devs, err := s.devices()
	if err != nil {
		return err
	}
	for _, d := range devs[u.HSID] {
		if err := s.hsCall("DELETE", "/api/v1/node/"+url.PathEscape(d.ID), nil, &struct{}{}); err != nil {
			return err
		}
	}
	if err := s.hsCall("DELETE", "/api/v1/user/"+url.PathEscape(u.HSID), nil, &struct{}{}); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.users, email)
	s.endSessions(email, "")
	return s.save()
}

func publicURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}
