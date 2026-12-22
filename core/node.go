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
	Name   string `json:"name"` // this device's name on the account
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
	return os.WriteFile(filepath.Join(dir, "config.json"), b, 0o600)
}

// Enroll trades email/password for a one-shot mesh auth key.
// Accounts are created on the server's web page.
func Enroll(ctx context.Context, server, email, password string) (string, error) {
	b, _ := json.Marshal(map[string]any{"email": email, "password": password})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(server, "/")+"/ds/enroll", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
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
	ts *tsnet.Server
	lc *local.Client
}

// NewNode prepares the mesh node; authKey is only needed the first time.
func NewNode(dir, server, hostname, authKey string) *Node {
	logf := func(string, ...any) {} // tsnet is chatty; errors still surface via Up/Dial
	if os.Getenv("DUSKSHINE_DEBUG") != "" {
		logf = log.Printf
	}
	return &Node{ts: &tsnet.Server{
		Dir:        filepath.Join(dir, "mesh"),
		Hostname:   hostname,
		ControlURL: server,
		AuthKey:    authKey,
		Logf:       logf,
		UserLogf:   logf, // its messages are about browser logins we never use
	}}
}

func (n *Node) Up(ctx context.Context) error {
	if _, err := n.ts.Up(ctx); err != nil {
		return err
	}
	lc, err := n.ts.LocalClient()
	n.lc = lc
	return err
}

func (n *Node) Close() error { return n.ts.Close() }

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
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (n *Node) FindPeer(ctx context.Context, name string) (Peer, error) {
	peers, err := n.Peers(ctx)
	if err != nil {
		return Peer{}, err
	}
	for _, p := range peers {
		if strings.EqualFold(p.Name, name) || p.IP.String() == name {
			return p, nil
		}
	}
	return Peer{}, fmt.Errorf("no device called %q on this account", name)
}

// --- host side ---

// Host exposes the local Sunshine (on 127.0.0.1) to the mesh and serves the
// pairing endpoint. It returns once everything is listening.
func (n *Node) Host(ctx context.Context, sun *Sunshine) error {
	ip4, _ := n.ts.TailscaleIPs()
	tcpPorts, udpPorts := ports(sun.Port)
	for _, p := range tcpPorts {
		ln, err := n.ts.Listen("tcp", fmt.Sprintf(":%d", p))
		if err != nil {
			return err
		}
		target := fmt.Sprintf("127.0.0.1:%d", p)
		go relayTCP(ln, func() (net.Conn, error) { return net.Dial("tcp", target) })
	}
	for _, p := range udpPorts {
		pc, err := n.ts.ListenPacket("udp", netip.AddrPortFrom(ip4, p).String())
		if err != nil {
			return err
		}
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
	mux := http.NewServeMux()
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"port": sun.Port})
	})
	mux.HandleFunc("POST /pair", func(w http.ResponseWriter, r *http.Request) {
		// the ACL already limits peers to our own devices; check anyway
		who, err := n.lc.WhoIs(r.Context(), r.RemoteAddr)
		if err != nil || who.Node == nil || who.Node.User != self {
			http.Error(w, "not your device", http.StatusForbidden)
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
			log.Printf("paired %s (%s)", req.Name, who.Node.ComputedName)
		}
	})
	go http.Serve(ln, mux)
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

// HostPort asks a peer's host agent which base port its Sunshine uses.
// It fails if the peer isn't hosting.
func (n *Node) HostPort(ctx context.Context, peer Peer) (uint16, error) {
	hc := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: n.ts.Dial}}
	req, _ := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://%s:%d/info", peer.IP, pairPort), nil)
	resp, err := hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%s isn't hosting", peer.Name)
	}
	defer resp.Body.Close()
	var info struct{ Port uint16 }
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil || info.Port == 0 {
		return 0, fmt.Errorf("%s: bad host info", peer.Name)
	}
	return info.Port, nil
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
	go func() {
		<-ctx.Done()
		for _, c := range closers {
			c.Close()
		}
	}()
	return lo.String(), nil
}

// RequestPin asks the peer's host agent to enter pin into its Sunshine.
// It returns ErrNoPendingPair until Moonlight's pair request has reached Sunshine.
func (n *Node) RequestPin(ctx context.Context, peer Peer, pin, name string) error {
	hc := &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{DialContext: n.ts.Dial},
	}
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

// relayUDP gives every source address its own upstream socket, so replies
// find their way back to the right sender.
// ponytail: one goroutine + socket per flow and a 60s idle timeout; a stream has a handful of flows.
func relayUDP(pc net.PacketConn, dial func() (net.Conn, error)) {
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
