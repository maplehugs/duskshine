// duskshine-app is the desktop client: log in, see your computers, click to
// connect, and flip a switch to host this one. The UI is plain HTML in ui/,
// rendered by the system webview (WebView2 on Windows, WebKitGTK on Linux).
package main

import (
	"context"
	"embed"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/maplehugs/duskshine/core"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed ui
var ui embed.FS

type App struct {
	ctx context.Context
	dir string

	mu      sync.Mutex
	cfg     core.Config
	node    *core.Node
	upErr   string             // last error bringing the node up
	stop    context.CancelFunc // stops hosting
	sun     *core.Sunshine
	hostErr string
}

func main() {
	a := &App{dir: core.Dir()}
	// The GUI has no console, so everything (ours, tsnet's, Moonlight's) goes to a file.
	os.MkdirAll(a.dir, 0o700)
	if f, err := os.Create(a.logPath()); err == nil {
		os.Stdout, os.Stderr = f, f
		log.SetOutput(f)
	}
	err := wails.Run(&options.App{
		Title:            "duskshine",
		Width:            1100,
		Height:           700,
		MinWidth:         760,
		MinHeight:        520,
		BackgroundColour: &options.RGBA{R: 17, G: 18, B: 22, A: 255},
		AssetServer:      &assetserver.Options{Assets: ui},
		OnStartup:        a.startup,
		OnShutdown:       func(context.Context) { a.shutdown() },
		Bind:             []any{a},
	})
	if err != nil {
		log.Fatal(err)
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	if cfg, err := core.LoadConfig(a.dir); err == nil {
		a.cfg = cfg
		go a.bringUp("")
	}
}

func (a *App) shutdown() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stop != nil {
		a.stop()
	}
	if a.node != nil {
		a.node.Close()
	}
}

// bringUp joins the mesh (authKey only on first login) and resumes hosting if it was on.
func (a *App) bringUp(authKey string) error {
	n := core.NewNode(a.dir, a.cfg.Server, a.cfg.Name, authKey)
	ctx, cancel := context.WithTimeout(a.ctx, 45*time.Second)
	defer cancel()
	err := n.Up(ctx)
	a.mu.Lock()
	if err != nil {
		a.upErr = err.Error()
		a.mu.Unlock()
		n.Close()
		runtime.EventsEmit(a.ctx, "changed")
		return err
	}
	a.node, a.upErr = n, ""
	host := a.cfg.Host
	a.mu.Unlock()
	if host {
		a.SetHosting(true)
	}
	runtime.EventsEmit(a.ctx, "changed")
	return nil
}

type State struct {
	LoggedIn      bool   `json:"loggedIn"`
	Ready         bool   `json:"ready"` // on the mesh
	Error         string `json:"error"`
	Email         string `json:"email"`
	Server        string `json:"server"`
	Name          string `json:"name"`
	Hosting       bool   `json:"hosting"`
	HostError     string `json:"hostError"`
	DefaultServer string `json:"defaultServer"`
	LogPath       string `json:"logPath"`

	Stream    core.StreamPrefs `json:"stream"`
	HostPrefs core.HostPrefs   `json:"hostPrefs"`
	Displays  []core.Display   `json:"displays"` // this computer's, while hosting
	Panel     *Panel           `json:"panel"`    // this computer's Sunshine web UI, while hosting
}

type Panel struct{ URL, User, Pass string }

func (a *App) State() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	return State{
		LoggedIn: a.cfg.Email != "", Ready: a.node != nil, Error: a.upErr,
		Email: a.cfg.Email, Server: a.cfg.Server, Name: a.cfg.Name,
		Hosting: a.stop != nil, HostError: a.hostErr, DefaultServer: core.DefaultServer, LogPath: a.logPath(),
		Stream: a.cfg.Stream, HostPrefs: a.cfg.HostPrefs, Displays: a.sun.DisplaysOrNil(), Panel: a.panel(),
	}
}

func (a *App) panel() *Panel {
	if a.sun == nil {
		return nil
	}
	return &Panel{URL: a.sun.PanelURL(), User: a.sun.User, Pass: a.sun.Pass}
}

func (a *App) SaveStream(p core.StreamPrefs) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.Stream = p
	return core.SaveConfig(a.dir, a.cfg)
}

// SaveHostPrefs stores the Sunshine settings and restarts Sunshine if hosting.
func (a *App) SaveHostPrefs(p core.HostPrefs) error {
	a.mu.Lock()
	a.cfg.HostPrefs = p
	err := core.SaveConfig(a.dir, a.cfg)
	sun := a.sun
	a.mu.Unlock()
	if err == nil && sun != nil {
		err = sun.Restart(p)
	}
	runtime.EventsEmit(a.ctx, "changed")
	return err
}

func (a *App) OpenMoonlight() error { return core.OpenMoonlight() }

func (a *App) Login(server, email, password string) error {
	server = strings.TrimRight(strings.TrimSpace(server), "/")
	if server == "" {
		server = core.DefaultServer
	}
	if !strings.Contains(server, "://") {
		server = "https://" + server
	}
	email = strings.TrimSpace(email)
	key, err := core.Enroll(a.ctx, server, email, password)
	if err != nil {
		return err
	}
	name, _ := os.Hostname()
	a.mu.Lock()
	a.cfg = core.Config{Server: server, Email: email, Name: name}
	a.mu.Unlock()
	if err := a.bringUp(key); err != nil {
		a.mu.Lock()
		a.cfg = core.Config{}
		a.mu.Unlock()
		return err
	}
	return core.SaveConfig(a.dir, a.cfg)
}

func (a *App) Logout() error {
	a.mu.Lock()
	n := a.node
	if a.stop != nil {
		a.stop()
		a.stop = nil
	}
	a.node, a.cfg, a.upErr = nil, core.Config{}, ""
	a.sun = nil
	a.mu.Unlock()
	if n != nil {
		ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
		n.Logout(ctx) // best effort: the device is forgotten locally either way
		cancel()
		n.Close()
	}
	return core.Forget(a.dir)
}

func (a *App) Retry() error {
	return a.bringUp("")
}

type Device struct {
	Name     string         `json:"name"`
	OS       string         `json:"os"`
	Online   bool           `json:"online"`
	Hosting  bool           `json:"hosting"`
	Displays []core.Display `json:"displays"`
	Display  string         `json:"display"`
	Apps     []string       `json:"apps"`
	Path     *core.Path     `json:"path"` // nil if it didn't answer
}

func (a *App) Devices() ([]Device, error) {
	a.mu.Lock()
	n := a.node
	a.mu.Unlock()
	if n == nil {
		return []Device{}, nil
	}
	peers, err := n.Peers(a.ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Device, len(peers))
	var wg sync.WaitGroup
	for i, p := range peers {
		out[i] = Device{Name: p.Name, OS: p.OS, Online: p.Online}
		if !p.Online {
			continue
		}
		wg.Add(2)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(a.ctx, 2*time.Second)
			defer cancel()
			if path, err := n.Ping(ctx, p); err == nil {
				out[i].Path = &path
			}
		}()
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(a.ctx, 3*time.Second)
			defer cancel()
			info, err := n.Info(ctx, p)
			out[i].Hosting = err == nil
			out[i].Displays, out[i].Display, out[i].Apps = info.Displays, info.Display, info.Apps
		}()
	}
	wg.Wait()
	return out, nil
}

func (a *App) logPath() string { return filepath.Join(a.dir, "duskshine.log") }

type Network struct {
	IP    string `json:"ip"`
	Relay string `json:"relay"`
}

// Network is this computer's place on the mesh, for the Red settings tab.
func (a *App) Network() (Network, error) {
	a.mu.Lock()
	n := a.node
	a.mu.Unlock()
	if n == nil {
		return Network{}, errors.New("todavía conectando a la red")
	}
	ip, relay, err := n.Self(a.ctx)
	return Network{ip, relay}, err
}

// Connect switches the host to display (if given), pairs if needed and
// streams; it returns when Moonlight closes.

func (a *App) Connect(name, display, app string) (err error) {
	log.Printf("connect %s (display %q)", name, display)
	defer func() {
		if err != nil {
			log.Printf("connect %s failed: %v", name, err)
		}
	}()
	a.mu.Lock()
	n, prefs := a.node, a.cfg.Stream
	a.mu.Unlock()
	if n == nil {
		return errors.New("todavía conectando a la red")
	}
	peer, err := n.FindPeer(a.ctx, name)
	if err != nil {
		return err
	}
	if display != "" {
		info, err := n.Info(a.ctx, peer)
		if err != nil {
			return err
		}
		if info.Display != display {
			if err := n.SetDisplay(a.ctx, peer, display); err != nil {
				return err
			}
		}
	}
	return n.Connect(a.ctx, peer, app, prefs)
}

func (a *App) SetHosting(on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	defer runtime.EventsEmit(a.ctx, "changed")
	if a.stop != nil {
		a.stop()
		a.stop, a.sun = nil, nil
	}
	a.hostErr = ""
	if on && a.node != nil {
		ctx, cancel := context.WithCancel(a.ctx)
		sun, err := core.StartSunshine(ctx, a.dir, a.cfg.Name, a.cfg.HostPrefs)
		if err == nil {
			err = a.node.Host(ctx, sun)
		}
		if err != nil {
			cancel()
			a.hostErr = err.Error()
			return err
		}
		a.stop, a.sun = cancel, sun
		a.node.OnDisplay = func(id string) { // a client picked another monitor: remember it
			a.mu.Lock()
			a.cfg.HostPrefs.Display = id
			core.SaveConfig(a.dir, a.cfg)
			a.mu.Unlock()
			runtime.EventsEmit(a.ctx, "changed")
		}
	}
	if a.cfg.Host != on {
		a.cfg.Host = on
		return core.SaveConfig(a.dir, a.cfg)
	}
	return nil
}
