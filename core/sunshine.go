package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrNoPendingPair = errors.New("no pairing request waiting yet")
	ErrNoSunshine    = errors.New("Sunshine is missing from the duskshine folder. Extract the download again; an antivirus may have removed it.")
)

func sunshineBin() (string, error) {
	return findBin("DUSKSHINE_SUNSHINE", "sunshine", `C:\Program Files\Sunshine\sunshine.exe`)
}

// Sunshine talks to a Sunshine's web API on 127.0.0.1:Port+1.
type Sunshine struct {
	User, Pass string
	Port       uint16 // base (HTTP) port

	// set for a Sunshine we run ourselves
	mu    sync.Mutex
	ctx   context.Context
	bin   string
	dir   string
	name  string
	prefs HostPrefs
	cmd   *exec.Cmd
	done  chan struct{} // closed when cmd exits
}

// HostPrefs are the Sunshine settings the app exposes. Empty means Sunshine's
// own default, or the value from the user's regular sunshine.conf.
type HostPrefs struct {
	Display string `json:"display,omitempty"` // output_name
	Encoder string `json:"encoder,omitempty"` // nvenc, vaapi, quicksync, amdvce, software
	Capture string `json:"capture,omitempty"` // kms, wlr, kwin, x11, nvfbc, portal / ddx, wgc
}

// Display is a monitor the host can stream.
type Display struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// managedKeys are the settings duskshine always decides itself.
var managedKeys = map[string]bool{
	"sunshine_name": true, "bind_address": true, "port": true, "origin_web_ui_allowed": true, "upnp": true,
	"system_tray": true, "file_state": true, "credentials_file": true, "pkey": true, "cert": true, "log_path": true,
	"csrf_allowed_origins": true, "output_name": true, "encoder": true, "capture": true, "file_apps": true,
}

// userSunshineConf is where a regular Sunshine install keeps its settings.
func userSunshineConf() string {
	if runtime.GOOS == "windows" {
		return `C:\Program Files\Sunshine\config\sunshine.conf`
	}
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "sunshine", "sunshine.conf")
}

// StartSunshine runs a Sunshine owned by duskshine: its own state, pairings and
// credentials under dir, bound to 127.0.0.1 so it is only reachable through the mesh.
// Settings from the user's regular sunshine.conf carry over (encoder tweaks,
// bitrate caps...), and apps are shared with it.
func StartSunshine(ctx context.Context, dir, name string, prefs HostPrefs) (*Sunshine, error) {
	port := uint16(ManagedPort)
	if p, err := strconv.ParseUint(os.Getenv("DUSKSHINE_PORT"), 10, 16); err == nil && p > 1024 {
		port = uint16(p) // a second host on one machine, mostly for testing
	}
	if !waitPort(port) {
		return nil, fmt.Errorf("port %d is busy: is duskshine already hosting?", port)
	}
	bin, err := sunshineBin()
	if err != nil {
		return nil, ErrNoSunshine
	}
	if dir, err = filepath.Abs(dir); err != nil { // Sunshine may run from another folder
		return nil, err
	}
	s := &Sunshine{User: "duskshine", Port: port, ctx: ctx, bin: bin, dir: filepath.Join(dir, "sunshine"), name: name, prefs: prefs}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	if err := s.writeConf(); err != nil {
		return nil, err
	}
	passFile := filepath.Join(s.dir, "webui-pass")
	if b, err := os.ReadFile(passFile); err == nil {
		s.Pass = string(b)
	} else {
		r := make([]byte, 16)
		rand.Read(r)
		s.Pass = hex.EncodeToString(r)
		if out, err := s.command(s.conf(), "--creds", s.User, s.Pass).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("sunshine --creds: %v\n%s", err, out)
		}
		if err := os.WriteFile(passFile, []byte(s.Pass), 0o600); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s, s.start()
}

func (s *Sunshine) conf() string { return filepath.Join(s.dir, "sunshine.conf") }

func (s *Sunshine) writeConf() error {
	var lines []string
	userApps := filepath.Join(filepath.Dir(userSunshineConf()), "apps.json")
	if b, err := os.ReadFile(userSunshineConf()); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(l, "=")
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if k == "file_apps" && v != "" {
				userApps = v
				if !filepath.IsAbs(v) {
					userApps = filepath.Join(filepath.Dir(userSunshineConf()), v)
				}
			}
			if ok && !managedKeys[k] && !strings.HasPrefix(strings.TrimSpace(l), "#") {
				lines = append(lines, strings.TrimSpace(l))
			}
		}
	}
	if err := writeApps(filepath.Join(s.dir, "apps.json"), userApps); err != nil {
		return err
	}
	sd := s.dir
	lines = append(lines,
		"sunshine_name = "+s.name,
		"bind_address = 127.0.0.1",
		fmt.Sprintf("port = %d", s.Port),
		"origin_web_ui_allowed = pc",
		"upnp = disabled",
		"system_tray = disabled",
		"file_state = "+filepath.Join(sd, "state.json"),
		"credentials_file = "+filepath.Join(sd, "credentials.json"),
		"pkey = "+filepath.Join(sd, "pkey.pem"),
		"cert = "+filepath.Join(sd, "cert.pem"),
		"log_path = "+filepath.Join(sd, "sunshine.log"),
		"file_apps = "+filepath.Join(sd, "apps.json"),
	)
	capture := s.prefs.Capture
	if capture == "" && appDir(s.bin) != "" {
		capture = autoCapture(os.Getenv("XDG_CURRENT_DESKTOP"), os.Getenv("WAYLAND_DISPLAY"))
	}
	for k, v := range map[string]string{"output_name": s.prefs.Display, "encoder": s.prefs.Encoder, "capture": capture} {
		if v = strings.TrimSpace(v); v != "" && !strings.ContainsAny(v, "\r\n") {
			lines = append(lines, k+" = "+v)
		}
	}
	return os.WriteFile(s.conf(), []byte("# written by duskshine on every start\n"+strings.Join(lines, "\n")+"\n"), 0o600)
}

// DesktopApp is the plain desktop session every duskshine host offers first,
// so connecting never runs one of the user's apps (with its prep commands) by surprise.
const DesktopApp = "Desktop"

// writeApps puts DesktopApp in front of the user's own Sunshine apps.
func writeApps(path, userApps string) error {
	var doc struct {
		Env  map[string]any   `json:"env"`
		Apps []map[string]any `json:"apps"`
	}
	if b, err := os.ReadFile(userApps); err == nil {
		json.Unmarshal(b, &doc) // a broken file just means no extra apps
	}
	apps := []map[string]any{{"name": DesktopApp, "image-path": "desktop.png"}}
	for _, a := range doc.Apps {
		if n, _ := a["name"].(string); !strings.EqualFold(n, DesktopApp) {
			apps = append(apps, a)
		}
	}
	if doc.Env == nil {
		doc.Env = map[string]any{}
	}
	b, err := json.MarshalIndent(map[string]any{"env": doc.Env, "apps": apps}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// start runs the process and waits for its web API; s.mu must be held.
// command runs Sunshine itself, not the AppImage's AppRun: that one is a shell
// script, and killing it would leave Sunshine running. An unpacked AppImage
// looks for its assets in the current directory.
func (s *Sunshine) command(args ...string) *exec.Cmd {
	cmd := quiet(exec.CommandContext(s.ctx, s.bin, args...))
	cmd.Dir = appDir(s.bin)
	cmd.Cancel = func() error { return quit(cmd.Process) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// quit asks Sunshine to end. Killed during a stream, it would leave the
// computer's sound going to its virtual output.
// ponytail: Windows has no such signal for a process without a console window.
func quit(p *os.Process) error {
	if runtime.GOOS == "windows" {
		return p.Kill()
	}
	return p.Signal(os.Interrupt)
}

// appDir is the unpacked AppImage that bin belongs to, or "".
func appDir(bin string) string {
	if root, ok := strings.CutSuffix(bin, "/usr/bin/sunshine"); ok {
		if _, err := os.Stat(filepath.Join(root, "AppRun")); err == nil {
			return root
		}
	}
	return ""
}

// autoCapture picks how the bundled Linux Sunshine reads the screen. Left alone
// it asks the desktop portal first, which waits for a click on a dialog, or
// forever where there is none. "" leaves it to Sunshine: KDE and GNOME need it.
// ponytail: X11 always gets x11; NVIDIA users can pick the faster NvFBC in Settings.
func autoCapture(desktop, waylandDisplay string) string {
	if waylandDisplay == "" {
		return "x11"
	}
	for d := range strings.SplitSeq(strings.ToLower(desktop), ":") {
		switch d {
		case "niri", "sway", "hyprland", "river", "labwc", "wayfire", "wlroots":
			return "wlr"
		}
	}
	return ""
}

func (s *Sunshine) start() error {
	waitPort(s.Port)
	cmd := s.command(s.conf())
	cmd.Stderr = os.Stderr // crashes print here, not in sunshine.log
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	var waitErr error
	go func() { waitErr = cmd.Wait(); close(done) }()
	s.cmd, s.done = cmd, done
	for range 240 { // wait for the web API; the desktop may be asking the user to share the screen
		select {
		case <-done:
			return fmt.Errorf("sunshine exited: %v (see %s)", waitErr, filepath.Join(s.dir, "sunshine.log"))
		case <-time.After(500 * time.Millisecond):
		}
		if _, err := s.call("GET", "/api/pin", nil, nil); err == nil {
			go s.watch(cmd, done)
			return nil
		}
	}
	cmd.Process.Kill()
	<-done
	return errors.New("sunshine did not come up")
}

// Wait returns once Sunshine has ended. Cancel its context first.
func (s *Sunshine) Wait() {
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done != nil { // nil when duskshine doesn't manage it
		<-done
	}
}

// watch brings Sunshine back if it dies on its own (not via Restart or ctx).
func (s *Sunshine) watch(cmd *exec.Cmd, done chan struct{}) {
	<-done
	for delay := 2 * time.Second; ; delay = min(delay*2, time.Minute) {
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(delay):
		}
		s.mu.Lock()
		if s.cmd != cmd { // Restart already replaced it
			s.mu.Unlock()
			return
		}
		log.Printf("sunshine stopped unexpectedly, restarting (log: %s)", filepath.Join(s.dir, "sunshine.log"))
		err := s.start()
		s.mu.Unlock()
		if err == nil {
			return // the new process has its own watcher
		}
		log.Printf("sunshine restart: %v", err)
	}
}

// Restart applies new prefs by restarting a Sunshine we run.
func (s *Sunshine) Restart(prefs HostPrefs) error {
	if s.bin == "" {
		return errors.New("this Sunshine isn't managed by duskshine")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prefs = prefs
	if err := s.writeConf(); err != nil {
		return err
	}
	if old, done := s.cmd, s.done; old != nil { // nil if the last restart failed
		s.cmd = nil // tells the old watcher not to restart it
		quit(old.Process)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			old.Process.Kill()
			<-done
		}
	}
	return s.start()
}

// Apps lists the names of the apps Sunshine offers (Desktop, Steam Big Picture...).
func (s *Sunshine) Apps() []string {
	var out struct{ Apps []struct{ Name string } }
	if code, err := s.call("GET", "/api/apps", nil, &out); err != nil || code != 200 {
		return nil
	}
	names := make([]string, 0, len(out.Apps))
	for _, a := range out.Apps {
		names = append(names, a.Name)
	}
	return names
}

// PanelURL is Sunshine's own web UI, for the settings duskshine doesn't show.
func (s *Sunshine) PanelURL() string { return fmt.Sprintf("https://127.0.0.1:%d", s.Port+1) }

func (s *Sunshine) Prefs() HostPrefs {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prefs
}

var (
	monLinux = regexp.MustCompile(`Monitor (\d+) is ([^:\s]+)(?:: (.*))?`)
	monWin   = regexp.MustCompile(`Output Name\s*:\s*(\S+)`)
	monX11   = regexp.MustCompile(`Detected display: (\S+) \(id: (\d+)\)\S* connected: true`)
)

// Displays lists the monitors Sunshine found, from its log.
// ponytail: scrapes the log Sunshine writes at start; switch to an API if Sunshine grows one
func (s *Sunshine) Displays() []Display {
	if s.dir == "" {
		return nil
	}
	b, _ := os.ReadFile(filepath.Join(s.dir, "sunshine.log"))
	var out []Display
	seen := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		var d Display
		if m := monLinux.FindStringSubmatch(l); m != nil {
			d = Display{ID: m[1], Name: m[2]}
			if m[3] != "" {
				d.Name = strings.TrimSpace(m[3])
			}
		} else if m := monX11.FindStringSubmatch(l); m != nil {
			d = Display{ID: m[2], Name: m[1]}
		} else if m := monWin.FindStringSubmatch(l); m != nil {
			d = Display{ID: m[1], Name: strings.TrimPrefix(m[1], `\\.\`)}
		} else {
			continue
		}
		if !seen[d.ID] {
			seen[d.ID] = true
			out = append(out, d)
		}
	}
	return out
}

// Pin enters pin for the pairing request Moonlight just made.
func (s *Sunshine) Pin(pin, name string) error {
	body := map[string]string{"pin": pin, "name": name}
	// newer Sunshine lists pending requests and wants the id; older ones take the PIN alone
	var pend struct {
		Pairings *[]struct{ ID string }
	}
	if code, err := s.call("GET", "/api/pin", nil, &pend); err == nil && code == 200 && pend.Pairings != nil {
		if len(*pend.Pairings) == 0 {
			return ErrNoPendingPair
		}
		// every request arrives from 127.0.0.1 through the mesh, so take the newest
		body["pairing_id"] = (*pend.Pairings)[len(*pend.Pairings)-1].ID
	}
	var out struct{ Status any }
	code, err := s.call("POST", "/api/pin", body, &out)
	if err != nil {
		return err
	}
	if code != 200 {
		return fmt.Errorf("sunshine /api/pin: HTTP %d", code)
	}
	if fmt.Sprint(out.Status) != "true" {
		return ErrNoPendingPair
	}
	return nil
}

func (s *Sunshine) call(method, path string, body, out any) (int, error) {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, fmt.Sprintf("https://127.0.0.1:%d%s", s.Port+1, path), rd)
	req.SetBasicAuth(s.User, s.Pass)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := &http.Client{
		Timeout: 15 * time.Second, // POST /api/pin answers once pairing is over; Sunshine gives that 10 s
		// Sunshine's web UI uses a self-signed cert and we only ever talk to loopback
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode == 200 {
		json.NewDecoder(resp.Body).Decode(out) // older versions answer HTML here; caller checks fields
	}
	return resp.StatusCode, nil
}

// findBin looks in $env, then a portable copy next to our executable
// (<exe dir>/<name>/<name>[.exe]), then PATH, then a Windows default install path.
func findBin(envVar, name, winPath string) (string, error) {
	if p := os.Getenv(envVar); p != "" {
		return p, nil
	}
	if exe, err := os.Executable(); err == nil {
		bin := name
		if runtime.GOOS == "windows" {
			bin = filepath.Base(winPath)
		}
		for _, f := range []string{bin, "usr/bin/sunshine", "AppRun"} { // the last two: unpacked AppImages, on Linux
			p := filepath.Join(filepath.Dir(exe), name, f)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(winPath); err == nil {
			return winPath, nil
		}
	}
	return "", fmt.Errorf("%s not in PATH (set %s)", name, envVar)
}

// waitPort waits up to 5 s for a loopback port to be free: a Sunshine that was
// just stopped takes a moment to let go of it.
func waitPort(port uint16) bool {
	for range 20 {
		if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			ln.Close()
			return true
		}
		time.Sleep(250 * time.Millisecond)
	}
	return false
}

// Active is what Sunshine is really using, which matters when a setting is on
// automatic. Fields it hasn't reported are empty.
type Active struct {
	Display string `json:"display"` // a Display.ID
	Encoder string `json:"encoder"`
	Capture string `json:"capture"`
}

var (
	usedMonitor = regexp.MustCompile(`Selected monitor \[(.+)\] for streaming`)
	usedEncoder = regexp.MustCompile(`Found \S+ encoder: \S+ \[(\w+)\]`)
	usedCapture = regexp.MustCompile(`Screencasting with (.+)`)
)

// Active reads the choices from Sunshine's log, like Displays.
func (s *Sunshine) Active() Active {
	if s.dir == "" {
		return Active{}
	}
	b, _ := os.ReadFile(filepath.Join(s.dir, "sunshine.log"))
	last := func(re *regexp.Regexp) string {
		if m := re.FindAllStringSubmatch(string(b), -1); m != nil {
			return strings.TrimSpace(m[len(m)-1][1])
		}
		return ""
	}
	a := Active{Display: s.Prefs().Display, Encoder: last(usedEncoder), Capture: strings.TrimSuffix(last(usedCapture), "'s protocol")}
	if a.Display == "" {
		mon, all := last(usedMonitor), s.Displays()
		for _, d := range all {
			if d.Name == mon || len(all) == 1 {
				a.Display = d.ID
			}
		}
	}
	return a
}
