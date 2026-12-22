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

	upMu   sync.Mutex // one bringUp at a time
	hostMu sync.Mutex // one hosting change at a time; Sunshine takes seconds to start

	mu       sync.Mutex // guards the fields below; never held while waiting on anything
	cfg      core.Config
	node     *core.Node
	upErr    string             // last error bringing the node up
	stop     func()             // stops hosting and waits until Sunshine is gone
	starting context.CancelFunc // set while hosting is starting
	sun      *core.Sunshine
	hostErr  string
	hangUp   context.CancelFunc // ends the current connection
}

func main() {
	a := &App{dir: core.Dir()}
	// The GUI has no console, so everything (ours, tsnet's, Moonlight's) goes to a file.
	os.MkdirAll(a.dir, 0o700)
	os.Rename(a.logPath(), filepath.Join(a.dir, "duskshine.old.log")) // the session that failed is usually the previous one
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
		OnBeforeClose:    a.beforeClose,
		OnShutdown:       func(context.Context) { a.shutdown() },
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "com.maplehugs.duskshine",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) {
				runtime.WindowUnminimise(a.ctx)
				runtime.Show(a.ctx)
			},
		},
		Bind: []any{a},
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

// beforeClose asks first when closing would cut off this computer's hosting.
func (a *App) beforeClose(ctx context.Context) (prevent bool) {
	a.mu.Lock()
	hosting := a.stop != nil
	a.mu.Unlock()
	if !hosting {
		return false
	}
	msg := "Hosting stops when duskshine closes, and your other computers won't be able to connect to this one. Close it?"
	if core.Lang == "es" {
		msg = "Al cerrar duskshine se apaga el hosting y tus otras computadoras no podrán conectarse a esta. ¿Cerrar?"
	}
	answer, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: "duskshine", Message: msg})
	return err == nil && answer == "No"
}

func (a *App) shutdown() {
	a.mu.Lock()
	hangUp, starting := a.hangUp, a.starting
	a.mu.Unlock()
	if hangUp != nil {
		hangUp()
	}
	if starting != nil {
		starting()
		a.hostMu.Lock() // free once that Sunshine has ended
		defer a.hostMu.Unlock()
	}
	a.mu.Lock()
	stop, n := a.stop, a.node
	a.mu.Unlock()
	if stop != nil {
		stop()
	}
	if n != nil {
		n.Close()
	}
}

// SetLang is the UI telling us its language, for the server's messages and native dialogs.
func (a *App) SetLang(lang string) { core.Lang = lang }

func (a *App) changed() { runtime.EventsEmit(a.ctx, "changed") }

// bringUp joins the mesh (authKey only on first login) and resumes hosting if it was on.
func (a *App) bringUp(authKey string) error {
	a.upMu.Lock()
	defer a.upMu.Unlock()
	a.mu.Lock()
	cfg, up := a.cfg, a.node != nil
	a.upErr = ""
	a.mu.Unlock()
	if up {
		return nil
	}
	defer a.changed()
	n := core.NewNode(a.dir, cfg.Server, cfg.Name, authKey)
	ctx, cancel := context.WithTimeout(a.ctx, 45*time.Second)
	defer cancel()
	if err := n.Up(ctx); err != nil {
		n.Close()
		if errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("the server didn't answer")
		}
		log.Printf("joining the network: %v", err)
		a.mu.Lock()
		a.upErr = err.Error()
		a.mu.Unlock()
		return err
	}
	n.OnDisplay = func(id string) { // a client picked another monitor: remember it
		a.mu.Lock()
		a.cfg.HostPrefs.Display = id
		core.SaveConfig(a.dir, a.cfg)
		a.mu.Unlock()
		a.changed()
	}
	a.mu.Lock()
	a.node = n
	a.mu.Unlock()
	if cfg.Host {
		go a.SetHosting(true)
	}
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
	HostBusy      bool   `json:"hostBusy"`   // hosting is starting
	CanControl    bool   `json:"canControl"` // clients can use this computer's mouse and keyboard
	Version       string `json:"version"`
	HostError     string `json:"hostError"`
	DefaultServer string `json:"defaultServer"`
	LogPath       string `json:"logPath"`

	Stream    core.StreamPrefs `json:"stream"`
	HostPrefs core.HostPrefs   `json:"hostPrefs"`
	Displays  []core.Display   `json:"displays"` // this computer's, while hosting
	Active    core.Active      `json:"active"`   // what Sunshine is using right now, while hosting
	Panel     *Panel           `json:"panel"`    // this computer's Sunshine web UI, while hosting
}

type Panel struct{ URL, User, Pass string }

func (a *App) State() State {
	a.mu.Lock()
	sun := a.sun
	st := State{
		LoggedIn: a.cfg.Email != "", Ready: a.node != nil, Error: a.upErr,
		Email: a.cfg.Email, Server: a.cfg.Server, Name: a.cfg.Name,
		Hosting: a.stop != nil, HostBusy: a.starting != nil, HostError: a.hostErr,
		DefaultServer: core.DefaultServer, LogPath: a.logPath(), Version: core.Version,
		Stream: a.cfg.Stream.Filled(), HostPrefs: a.cfg.HostPrefs,
	}
	a.mu.Unlock()
	st.CanControl = core.CanControl()
	if sun != nil {
		st.Displays, st.Active = sun.Displays(), sun.Active()
		st.Panel = &Panel{URL: sun.PanelURL(), User: sun.User, Pass: sun.Pass}
	}
	return st
}

func (a *App) SaveStream(p core.StreamPrefs) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.Stream = p
	return core.SaveConfig(a.dir, a.cfg)
}

// SaveHostPrefs stores the Sunshine settings and restarts Sunshine if hosting.
func (a *App) SaveHostPrefs(p core.HostPrefs) error {
	a.hostMu.Lock()
	defer a.hostMu.Unlock()
	defer a.changed()
	a.mu.Lock()
	a.cfg.HostPrefs = p
	err := core.SaveConfig(a.dir, a.cfg)
	sun := a.sun
	a.mu.Unlock()
	if err == nil && sun != nil {
		err = sun.Restart(p)
	}
	return err
}

// AllowControl asks for the admin password once, then restarts Sunshine so it notices.
func (a *App) AllowControl() error {
	if err := core.AllowControl(); err != nil {
		log.Print(err)
		return errors.New("Permission wasn't granted")
	}
	a.mu.Lock()
	p := a.cfg.HostPrefs
	a.mu.Unlock()
	return a.SaveHostPrefs(p)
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
		a.cfg, a.upErr = core.Config{}, ""
		a.mu.Unlock()
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return core.SaveConfig(a.dir, a.cfg)
}

func (a *App) Logout() error {
	a.HangUp()
	a.hostMu.Lock() // wait out a Sunshine that is still starting
	defer a.hostMu.Unlock()
	a.mu.Lock()
	n, stop := a.node, a.stop
	a.node, a.cfg, a.upErr, a.hostErr = nil, core.Config{}, "", ""
	a.stop, a.sun = nil, nil
	a.mu.Unlock()
	if stop != nil {
		stop()
	}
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
	IP       string         `json:"ip"` // identifies it; names can repeat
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
		out[i] = Device{IP: p.IP.String(), Name: p.Name, OS: p.OS, Online: p.Online}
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

var errNotUp = errors.New("still connecting to the network")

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
		return Network{}, errNotUp
	}
	ip, relay, err := n.Self(a.ctx)
	return Network{ip, relay}, err
}

// Connect switches the host to display (if given), pairs if needed and
// streams; it returns when Moonlight closes or HangUp is called. The UI follows
// along through "stage" events.
func (a *App) Connect(ip, display, app string) (err error) {
	log.Printf("connect %s (display %q)", ip, display)
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	defer func() {
		if ctx.Err() != nil {
			err = nil // hung up on purpose
		}
		if err != nil {
			log.Printf("connect %s failed: %v", ip, err)
		}
	}()
	a.mu.Lock()
	n, prefs, busy := a.node, a.cfg.Stream, a.hangUp != nil
	if n != nil && !busy {
		a.hangUp = cancel
	}
	a.mu.Unlock()
	if n == nil {
		return errNotUp
	}
	if busy {
		return errors.New("already connected to a computer")
	}
	defer func() {
		a.mu.Lock()
		a.hangUp = nil
		a.mu.Unlock()
	}()
	peer, err := n.FindPeer(ctx, ip)
	if err != nil {
		return err
	}
	if display != "" {
		info, err := n.Info(ctx, peer)
		if err != nil {
			return err
		}
		if info.Display != display {
			if err := n.SetDisplay(ctx, peer, display); err != nil {
				return err
			}
		}
	}
	return n.Connect(ctx, peer, app, prefs, func(s core.Stage) { runtime.EventsEmit(a.ctx, "stage", s) })
}

// HangUp cancels the connection in progress or closes the stream.
func (a *App) HangUp() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hangUp != nil {
		a.hangUp()
	}
}

func (a *App) SetHosting(on bool) error {
	a.hostMu.Lock()
	defer a.hostMu.Unlock()
	defer a.changed()

	a.mu.Lock()
	stop, n := a.stop, a.node
	a.stop, a.sun, a.hostErr = nil, nil, ""
	if n == nil { // logged out meanwhile
		a.mu.Unlock()
		return errNotUp
	}
	a.cfg.Host = on
	cfg := a.cfg
	err := core.SaveConfig(a.dir, cfg)
	a.mu.Unlock()
	if stop != nil {
		stop()
	}
	if err != nil || !on {
		return err
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	a.starting = cancel
	a.mu.Unlock()
	a.changed()

	sun, err := core.StartSunshine(ctx, a.dir, cfg.Name, cfg.HostPrefs)
	if err == nil {
		err = n.Host(ctx, sun)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.starting = nil
	if err != nil {
		cancel()
		log.Printf("hosting: %v", err)
		a.hostErr = err.Error()
		return err
	}
	a.stop, a.sun = func() { cancel(); sun.Wait() }, sun
	return nil
}
