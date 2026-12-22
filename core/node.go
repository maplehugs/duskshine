// Package core is everything a duskshine device does: join the mesh, host
// (expose the local Sunshine to the account's other devices) and connect
// (forward a peer's Sunshine to loopback and drive Moonlight against it).
package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/logtail"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
)

// Sunshine derives all its ports from one base (its HTTP port). The host side
// listens on them inside the mesh and the client side on a per-peer loopback
// IP, so Moonlight sees exactly what Sunshine announces.
const (
	DefaultPort = 47989 // a Sunshine the user already runs
	ManagedPort = 57989 // the one duskshine runs, so both fit on one machine
)

func ports(base uint16) (tcp, udp []uint16) {
	return []uint16{base - 5, base, base + 21}, // https, http, rtsp
		[]uint16{base + 9, base + 10, base + 11, base + 13, base + 21} // video, control, audio, mic, rtsp
}

// tsnet ships diagnostics to Tailscale's log servers by default; duskshine never talks to Tailscale.
func init() { logtail.Disable() }

// DefaultServer is the public duskshine server; anyone can self-host their own.
const DefaultServer = "https://ds.5maple.com"

// pairPort is the host agent's PIN endpoint inside the mesh.
const pairPort = 47900

type Config struct {
	Server string `json:"server"`
	Email  string `json:"email"`
	Name   string `json:"name"`           // this device's name on the account
	Host   bool   `json:"host,omitempty"` // the desktop app hosts on start

	Stream    StreamPrefs `json:"stream,omitempty"`     // Moonlight settings when connecting
	HostPrefs HostPrefs   `json:"host_prefs,omitempty"` // Sunshine settings when hosting
}

// Dir is where a device keeps its config, mesh state and managed Sunshine files:
// $DUSKSHINE_DIR, else <exe dir>/data when a "portable" file sits next to the
// executable, else the user's config dir.
func Dir() string {
	if d := os.Getenv("DUSKSHINE_DIR"); d != "" {
		return d
	}
	if exe, err := os.Executable(); err == nil {
		if _, err := os.Stat(filepath.Join(filepath.Dir(exe), "portable")); err == nil {
			return filepath.Join(filepath.Dir(exe), "data")
		}
	}
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "duskshine")
}

func LoadConfig(dir string) (Config, error) {
	var c Config
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

// Forget drops the login and mesh identity (not the managed Sunshine's pairings).
func Forget(dir string) error {
	return errors.Join(os.Remove(filepath.Join(dir, "config.json")), os.RemoveAll(filepath.Join(dir, "mesh")))
}

func SaveConfig(dir string, c Config) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	// write and rename, so a crash can't leave a half-written config behind
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// Lang is the language to ask the server's messages in.
var Lang = "en"

// Enroll trades email/password for a one-shot mesh auth key.
// Accounts are created on the server's web page.
func Enroll(ctx context.Context, server, email, password string) (string, error) {
	host, _ := os.Hostname()
	b, _ := json.Marshal(map[string]any{"email": email, "password": password, "machine": machineID(), "host": host})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(server, "/")+"/ds/enroll", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Language", Lang)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		AuthKey string `json:"auth_key"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("server: %s", resp.Status)
	}
	if out.Error != "" || out.AuthKey == "" {
		if out.Error == "" {
			out.Error = resp.Status
		}
		return "", errors.New(out.Error)
	}
	return out.AuthKey, nil
}

type Node struct {
	ts     *tsnet.Server
	lc     *local.Client
	dir    string
	unlock func()

	OnDisplay func(id string) // a peer switched the hosted display
}

// NewNode prepares the mesh node; authKey is only needed the first time.
func NewNode(dir, server, hostname, authKey string) *Node {
	logf := func(string, ...any) {} // tsnet is chatty; errors still surface via Up/Dial
	if os.Getenv("DUSKSHINE_DEBUG") != "" {
		logf = log.Printf
	}
	return &Node{dir: dir, ts: &tsnet.Server{
		Dir:        filepath.Join(dir, "mesh"),
		Hostname:   hostname,
		ControlURL: server,
		AuthKey:    authKey,
		Logf:       logf,
		UserLogf:   logf, // its messages are about browser logins we never use
	}}
}

// Up joins the mesh. It returns ErrInUse if another process already runs from the same dir.
func (n *Node) Up(ctx context.Context) error {
	unlock, err := Lock(n.dir)
	if err != nil {
		return err
	}
	n.unlock = unlock
	if _, err := n.ts.Up(ctx); err != nil {
		return err
	}
	lc, err := n.ts.LocalClient()
	n.lc = lc
	return err
}

func (n *Node) Close() error {
	if n.unlock == nil {
		return nil // never got past the lock, so the mesh never started
	}
	err := n.ts.Close()
	n.unlock()
	n.unlock = nil
	return err
}

// Logout removes this device from the account.
func (n *Node) Logout(ctx context.Context) error { return n.lc.Logout(ctx) }

type Peer struct {
	Name   string
	IP     netip.Addr
	Online bool
	OS     string
}

// Peers lists the account's other devices (the ACL only lets us see our own).
func (n *Node) Peers(ctx context.Context) ([]Peer, error) {
	st, err := n.lc.Status(ctx)
	if err != nil {
		return nil, err
	}
	var out []Peer
	for _, p := range st.Peer {
		for _, ip := range p.TailscaleIPs {
			if ip.Is4() {
				out = append(out, Peer{Name: p.HostName, IP: ip, Online: p.Online, OS: p.OS})
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name); a != b {
			return a < b
		}
		return out[i].IP.Less(out[j].IP)
	})
	return out, nil
}

// Path is how packets reach a peer: the round trip, and whether they go
// straight there or bounce through the server's relay.
type Path struct {
	Ms     float64 `json:"ms"`
	Direct bool    `json:"direct"`
	Relay  string  `json:"relay"` // relay region, when not direct
}

func (n *Node) Ping(ctx context.Context, peer Peer) (Path, error) {
	r, err := n.lc.Ping(ctx, peer.IP, tailcfg.PingDisco)
	if err != nil {
		return Path{}, err
	}
	if r.Err != "" {
		return Path{}, errors.New(r.Err)
	}
	return Path{Ms: r.LatencySeconds * 1000, Direct: r.Endpoint != "", Relay: r.DERPRegionCode}, nil
}

// Self is this device's address on the mesh and its home relay.
func (n *Node) Self(ctx context.Context) (ip, relay string, err error) {
	st, err := n.lc.Status(ctx)
	if err != nil || st.Self == nil {
		return "", "", err
	}
	for _, a := range st.Self.TailscaleIPs {
		if a.Is4() {
			ip = a.String()
		}
	}
	return ip, st.Self.Relay, nil
}

// FindPeer looks a device up by mesh IP or name.
func (n *Node) FindPeer(ctx context.Context, name string) (Peer, error) {
	peers, err := n.Peers(ctx)
	if err != nil {
		return Peer{}, err
	}
	return pickPeer(peers, name)
}

// pickPeer matches an IP exactly. Names aren't unique (two PCs can both be
// "DESKTOP"), so it prefers the one that is on and refuses to guess between several.
func pickPeer(peers []Peer, name string) (Peer, error) {
	var named, online []Peer
	for _, p := range peers {
		if p.IP.String() == name {
			return p, nil
		}
		if strings.EqualFold(p.Name, name) {
			named = append(named, p)
			if p.Online {
				online = append(online, p)
			}
		}
	}
	switch {
	case len(named) == 0:
		return Peer{}, fmt.Errorf("no device called %q on this account", name)
	case len(online) == 1:
		return online[0], nil
	case len(named) == 1:
		return named[0], nil
	}
	return Peer{}, fmt.Errorf("%d devices are called %q, use the IP address instead", len(named), name)
}

// --- host side ---

// Host exposes the local Sunshine (on 127.0.0.1) to the mesh and serves the
// pairing endpoint. It returns once everything is listening, and stops when ctx ends.
func (n *Node) Host(ctx context.Context, sun *Sunshine) (err error) {
	var closers []io.Closer
	defer func() {
		if err != nil {
			for _, c := range closers {
				c.Close()
			}
			return
		}
		go func() {
			<-ctx.Done()
			for _, c := range closers {
				c.Close()
			}
		}()
	}()
	ip4, _ := n.ts.TailscaleIPs()
	tcpPorts, udpPorts := ports(sun.Port)
	for _, p := range tcpPorts {
		ln, err := n.ts.Listen("tcp", fmt.Sprintf(":%d", p))
		if err != nil {
			return err
		}
		closers = append(closers, ln)
		target := fmt.Sprintf("127.0.0.1:%d", p)
		go relayTCP(ln, func() (net.Conn, error) { return net.Dial("tcp", target) })
	}
	for _, p := range udpPorts {
		pc, err := n.ts.ListenPacket("udp", netip.AddrPortFrom(ip4, p).String())
		if err != nil {
			return err
		}
		closers = append(closers, pc)
		target := fmt.Sprintf("127.0.0.1:%d", p)
		go relayUDP(pc, func() (net.Conn, error) { return net.Dial("udp", target) })
	}

	st, err := n.lc.Status(ctx)
	if err != nil {
		return err
	}
	self := st.Self.UserID
	ln, err := n.ts.Listen("tcp", fmt.Sprintf(":%d", pairPort))
	if err != nil {
		return err
	}
	closers = append(closers, ln)
	mux := http.NewServeMux()
	// the ACL already limits peers to our own devices; check anyway
	mine := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		who, err := n.lc.WhoIs(r.Context(), r.RemoteAddr)
		if err != nil || who.Node == nil || who.Node.User != self {
			http.Error(w, "not your device", http.StatusForbidden)
			return "", false
		}
		return who.Node.ComputedName, true
	}
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := mine(w, r); !ok {
			return
		}
		json.NewEncoder(w).Encode(HostInfo{Port: sun.Port, Displays: sun.Displays(), Display: sun.Active().Display, Apps: sun.Apps()})
	})
	mux.HandleFunc("POST /display", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := mine(w, r); !ok {
			return
		}
		var req struct{ ID string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		valid := req.ID == ""
		for _, d := range sun.Displays() {
			valid = valid || d.ID == req.ID
		}
		if !valid {
			http.Error(w, "no such display", http.StatusBadRequest)
			return
		}
		if p := sun.Prefs(); p.Display != req.ID {
			p.Display = req.ID
			if err := sun.Restart(p); err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			if n.OnDisplay != nil {
				n.OnDisplay(req.ID)
			}
		}
	})
	mux.HandleFunc("POST /pair", func(w http.ResponseWriter, r *http.Request) {
		name, ok := mine(w, r)
		if !ok {
			return
		}
		var req struct{ Pin, Name string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		switch err := sun.Pin(req.Pin, req.Name); {
		case errors.Is(err, ErrNoPendingPair):
			http.Error(w, err.Error(), http.StatusConflict)
		case err != nil:
			http.Error(w, err.Error(), http.StatusBadGateway)
		default:
			log.Printf("paired %s (%s)", req.Name, name)
		}
	})
	go (&http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}).Serve(ln)
	return nil
}

// --- client side ---

// Loopback maps a mesh IP 100.x.y.z to 127.x.y.z, so every peer gets a stable
// address Moonlight can remember, without clashing with a Sunshine running here.
func Loopback(ip netip.Addr) netip.Addr {
	b := ip.As4()
	b[0] = 127
	return netip.AddrFrom4(b)
}

// HostInfo is what a host agent says about itself.
type HostInfo struct {
	Port     uint16    `json:"port"` // Sunshine base port
	Displays []Display `json:"displays,omitempty"`
	Display  string    `json:"display,omitempty"` // the one being streamed; "" = Sunshine's default
	Apps     []string  `json:"apps,omitempty"`
}

// agent is an HTTP client for a peer's host agent, inside the mesh.
func (n *Node) agent(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{DialContext: n.ts.Dial, DisableKeepAlives: true}}
}

// Info asks a peer's host agent about its Sunshine. It fails if the peer isn't hosting.
func (n *Node) Info(ctx context.Context, peer Peer) (HostInfo, error) {
	hc := n.agent(5 * time.Second)
	req, _ := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://%s:%d/info", peer.IP, pairPort), nil)
	resp, err := hc.Do(req)
	if err != nil {
		return HostInfo{}, fmt.Errorf("%s isn't hosting", peer.Name)
	}
	defer resp.Body.Close()
	var info HostInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil || info.Port == 0 {
		return HostInfo{}, fmt.Errorf("%s: bad host info", peer.Name)
	}
	return info, nil
}

// HostPort asks a peer's host agent which base port its Sunshine uses.
func (n *Node) HostPort(ctx context.Context, peer Peer) (uint16, error) {
	info, err := n.Info(ctx, peer)
	return info.Port, err
}

// SetDisplay asks a host to stream another monitor (it restarts its Sunshine).
func (n *Node) SetDisplay(ctx context.Context, peer Peer, id string) error {
	hc := n.agent(40 * time.Second)
	b, _ := json.Marshal(map[string]string{"id": id})
	req, _ := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("http://%s:%d/display", peer.IP, pairPort), bytes.NewReader(b))
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("switching display: %s", strings.TrimSpace(string(msg)))
	}
	return nil
}

// Forward makes peer's Sunshine (on base port) reachable on Loopback(peer.IP)
// until ctx ends. It returns the loopback IP.
func (n *Node) Forward(ctx context.Context, peer Peer, base uint16) (string, error) {
	lo := Loopback(peer.IP)
	tcpPorts, udpPorts := ports(base)
	var closers []io.Closer
	fail := func(err error) (string, error) {
		for _, c := range closers {
			c.Close()
		}
		return "", err
	}
	for _, p := range tcpPorts {
		ln, err := net.Listen("tcp", netip.AddrPortFrom(lo, p).String())
		if err != nil {
			return fail(err)
		}
		closers = append(closers, ln)
		dst := netip.AddrPortFrom(peer.IP, p).String()
		go relayTCP(ln, func() (net.Conn, error) { return n.ts.Dial(ctx, "tcp", dst) })
	}
	for _, p := range udpPorts {
		pc, err := net.ListenPacket("udp", netip.AddrPortFrom(lo, p).String())
		if err != nil {
			return fail(err)
		}
		closers = append(closers, pc)
		dst := netip.AddrPortFrom(peer.IP, p).String()
		go relayUDP(pc, func() (net.Conn, error) { return n.ts.Dial(ctx, "udp", dst) })
	}
	context.AfterFunc(ctx, func() {
		for _, c := range closers {
			c.Close()
		}
	})
	return lo.String(), nil
}

// RequestPin asks the peer's host agent to enter pin into its Sunshine.
// It returns ErrNoPendingPair until Moonlight's pair request has reached Sunshine.
func (n *Node) RequestPin(ctx context.Context, peer Peer, pin, name string) error {
	hc := n.agent(20 * time.Second) // longer than the host waits for its Sunshine
	b, _ := json.Marshal(map[string]string{"pin": pin, "name": name})
	req, _ := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("http://%s:%d/pair", peer.IP, pairPort), bytes.NewReader(b))
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s isn't hosting: %w", peer.Name, err)
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(resp.Body)
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusConflict:
		return ErrNoPendingPair
	default:
		return fmt.Errorf("%s: %s", peer.Name, strings.TrimSpace(string(msg)))
	}
}

// --- relays ---

func relayTCP(ln net.Listener, dial func() (net.Conn, error)) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			d, err := dial()
			if err != nil {
				log.Printf("relay %s: %v", ln.Addr(), err)
				return
			}
			defer d.Close()
			// tear both sides down as soon as either ends, so neither end waits on a half-open socket
			// ponytail: no TCP half-close; Moonlight/Sunshine never rely on it
			done := make(chan struct{}, 2)
			go func() { io.Copy(d, c); done <- struct{}{} }()
			go func() { io.Copy(c, d); done <- struct{}{} }()
			<-done
		}()
	}
}

// growBuffer makes room for a whole keyframe, which Sunshine sends as one
// burst; the OS default (~200 KB) overflows and drops part of it. The OS may
// cap it lower. Mesh-side sockets don't support it and are left alone.
func growBuffer(c any) {
	if b, ok := c.(interface{ SetReadBuffer(int) error }); ok {
		b.SetReadBuffer(4 << 20)
	}
}

// relayUDP gives every source address its own upstream socket, so replies
// find their way back to the right sender.
// ponytail: one goroutine + socket per flow and a 60s idle timeout; a stream has a handful of flows.
func relayUDP(pc net.PacketConn, dial func() (net.Conn, error)) {
	growBuffer(pc)
	var mu sync.Mutex
	flows := map[string]net.Conn{}
	buf := make([]byte, 65535)
	for {
		nr, src, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		key := src.String()
		mu.Lock()
		up := flows[key]
		if up == nil {
			if up, err = dial(); err != nil {
				mu.Unlock()
				continue
			}
			growBuffer(up)
			flows[key] = up
			go func() {
				b := make([]byte, 65535)
				for {
					up.SetReadDeadline(time.Now().Add(60 * time.Second))
					n, err := up.Read(b)
					if err != nil {
						break
					}
					pc.WriteTo(b[:n], src)
				}
				mu.Lock()
				delete(flows, key)
				mu.Unlock()
				up.Close()
			}()
		}
		mu.Unlock()
		up.Write(buf[:nr])
	}
}
