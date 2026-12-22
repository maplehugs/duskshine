// Package mobile is the gomobile surface the Android app calls: log in, keep
// the mesh up, forward every device of the account to loopback, and type
// pairing PINs on the host. Everything returns plain strings/errors so gobind
// can export it.
package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "tailscale.com/feature/androidbin" // interfaces, DNS and CA roots without Java help

	"github.com/maplehugs/duskshine/core"
)

var (
	mu        sync.Mutex
	node      *core.Node
	forwarded = map[netip.Addr]string{} // peer mesh IP -> loopback addr
	cancel    context.CancelFunc
)

// SetDevice tells the core what only Java can read: a stable id for this phone,
// so signing in again replaces its old entry, and the language for messages.
func SetDevice(id, lang string) { core.MachineID, core.Lang = id, lang }

// LoggedIn reports whether dir holds a logged-in device.
func LoggedIn(dir string) bool {
	_, err := core.LoadConfig(dir)
	return err == nil
}

// Login enrolls this phone and starts the mesh (accounts are made on the server's web page).
func Login(dir, server, email, password, name string) error {
	ctx, c := context.WithTimeout(context.Background(), 45*time.Second)
	defer c()
	key, err := core.Enroll(ctx, server, email, password)
	if err != nil {
		return err
	}
	cfg := core.Config{Server: server, Email: email, Name: name}
	if err := start(dir, cfg, key); err != nil {
		return err
	}
	return core.SaveConfig(dir, cfg)
}

// Start brings the mesh up for an already logged-in device.
func Start(dir string) error {
	cfg, err := core.LoadConfig(dir)
	if err != nil {
		return err
	}
	return start(dir, cfg, "")
}

func start(dir string, cfg core.Config, key string) error {
	mu.Lock()
	defer mu.Unlock()
	if node != nil {
		return nil
	}
	// Android apps have no $HOME or writable /tmp; tsnet needs a cache and temp dir
	for k, sub := range map[string]string{"XDG_CACHE_HOME": "cache", "TMPDIR": "tmp", "HOME": "home"} {
		d := filepath.Join(dir, sub)
		os.MkdirAll(d, 0o700)
		os.Setenv(k, d)
	}
	n := core.NewNode(dir, cfg.Server, cfg.Name, key)
	ctx, c := context.WithTimeout(context.Background(), 45*time.Second)
	defer c()
	if err := n.Up(ctx); err != nil {
		n.Close()
		return err
	}
	node = n
	var bg context.Context
	bg, cancel = context.WithCancel(context.Background())
	go func() { // pick up devices added later
		for {
			refresh(bg)
			select {
			case <-bg.Done():
				return
			case <-time.After(10 * time.Second):
			}
		}
	}()
	return nil
}

type device struct {
	Name    string `json:"name"`
	Address string `json:"address"` // loopback host[:port] to give Moonlight
	Online  bool   `json:"online"`
	OS      string `json:"os"`
}

func refresh(ctx context.Context) ([]device, error) {
	mu.Lock()
	n := node
	mu.Unlock()
	if n == nil {
		return nil, errors.New("not started")
	}
	peers, err := n.Peers(ctx)
	if err != nil {
		return nil, err
	}
	out := []device{} // "[]" not "null" for Java
	for _, p := range peers {
		mu.Lock()
		addr, ok := forwarded[p.IP]
		mu.Unlock()
		if !ok {
			if !p.Online {
				continue
			}
			base, err := n.HostPort(ctx, p)
			if err != nil {
				continue // not hosting (yet); try again next round
			}
			lo, err := n.Forward(ctx, p, base)
			if err != nil {
				continue
			}
			addr = core.MoonlightAddr(lo, base)
			mu.Lock()
			forwarded[p.IP] = addr
			mu.Unlock()
		}
		out = append(out, device{Name: p.Name, Address: addr, Online: p.Online, OS: p.OS})
	}
	return out, nil
}

// Devices returns the account's other devices as JSON, forwarding new ones.
func Devices() (string, error) {
	ctx, c := context.WithTimeout(context.Background(), 10*time.Second)
	defer c()
	d, err := refresh(ctx)
	if err != nil {
		return "", err
	}
	b, _ := json.Marshal(d)
	return string(b), nil
}

// RequestPin asks the host behind loopback address addr to enter pin into its
// Sunshine. Call it repeatedly while Moonlight's pairing is in progress; it
// returns "waiting" until Sunshine has the pairing request.
func RequestPin(addr, pin, name string) (string, error) {
	mu.Lock()
	n := node
	var peer core.Peer
	for ip, a := range forwarded {
		if a == addr || strings.HasPrefix(a, addr+":") {
			peer = core.Peer{Name: a, IP: ip}
		}
	}
	mu.Unlock()
	if n == nil || !peer.IP.IsValid() {
		return "", errors.New("not a duskshine device")
	}
	ctx, c := context.WithTimeout(context.Background(), 10*time.Second)
	defer c()
	switch err := n.RequestPin(ctx, peer, pin, name); {
	case errors.Is(err, core.ErrNoPendingPair):
		return "waiting", nil
	case err != nil:
		return "", err
	}
	return "ok", nil
}

// Logout removes this device from the account and forgets local state.
func Logout(dir string) error {
	mu.Lock()
	n := node
	node = nil
	if cancel != nil {
		cancel()
	}
	forwarded = map[netip.Addr]string{}
	mu.Unlock()
	if n == nil {
		return errors.New("not started")
	}
	ctx, c := context.WithTimeout(context.Background(), 15*time.Second)
	defer c()
	err := n.Logout(ctx)
	n.Close()
	return errors.Join(err, core.Forget(dir))
}
