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
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var ErrNoPendingPair = errors.New("no pairing request waiting yet")

// Sunshine talks to a Sunshine's web API on 127.0.0.1:Port+1.
type Sunshine struct {
	User, Pass string
	Port       uint16 // base (HTTP) port
	cmd        *exec.Cmd
}

// StartSunshine runs a Sunshine owned by duskshine: its own state, pairings and
// credentials under dir, bound to 127.0.0.1 so it is only reachable through the mesh.
func StartSunshine(ctx context.Context, dir, name string) (*Sunshine, error) {
	if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", ManagedPort)); err != nil {
		return nil, fmt.Errorf("port %d is busy: is duskshine already hosting?", ManagedPort)
	} else {
		ln.Close()
	}
	bin, err := findBin("DUSKSHINE_SUNSHINE", "sunshine", `C:\Program Files\Sunshine\sunshine.exe`)
	if err != nil {
		return nil, fmt.Errorf("Sunshine not found: %w", err)
	}
	sd := filepath.Join(dir, "sunshine")
	if err := os.MkdirAll(sd, 0o700); err != nil {
		return nil, err
	}
	conf := filepath.Join(sd, "sunshine.conf")
	err = os.WriteFile(conf, []byte(strings.Join([]string{
		"# written by duskshine on every start",
		"sunshine_name = " + name,
		"bind_address = 127.0.0.1",
		fmt.Sprintf("port = %d", ManagedPort),
		"origin_web_ui_allowed = pc",
		"upnp = disabled",
		"system_tray = disabled",
		"file_state = " + filepath.Join(sd, "state.json"),
		"credentials_file = " + filepath.Join(sd, "credentials.json"),
		"pkey = " + filepath.Join(sd, "pkey.pem"),
		"cert = " + filepath.Join(sd, "cert.pem"),
		"log_path = " + filepath.Join(sd, "sunshine.log"),
		"",
	}, "\n")), 0o600)
	if err != nil {
		return nil, err
	}

	s := &Sunshine{User: "duskshine", Port: ManagedPort}
	passFile := filepath.Join(sd, "webui-pass")
	if b, err := os.ReadFile(passFile); err == nil {
		s.Pass = string(b)
	} else {
		r := make([]byte, 16)
		rand.Read(r)
		s.Pass = hex.EncodeToString(r)
		if out, err := exec.Command(bin, conf, "--creds", s.User, s.Pass).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("sunshine --creds: %v\n%s", err, out)
		}
		if err := os.WriteFile(passFile, []byte(s.Pass), 0o600); err != nil {
			return nil, err
		}
	}

	s.cmd = exec.CommandContext(ctx, bin, conf)
	if err := s.cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- s.cmd.Wait() }()
	for i := 0; i < 60; i++ { // wait for the web API
		select {
		case err := <-exited:
			return nil, fmt.Errorf("sunshine exited: %v (see %s)", err, filepath.Join(sd, "sunshine.log"))
		case <-time.After(500 * time.Millisecond):
		}
		if _, err := s.call("GET", "/api/pin", nil, nil); err == nil {
			return s, nil
		}
	}
	s.cmd.Process.Kill()
	return nil, errors.New("sunshine did not come up")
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
		Timeout: 5 * time.Second,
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
		p := filepath.Join(filepath.Dir(exe), name, bin)
		if _, err := os.Stat(p); err == nil {
			return p, nil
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
