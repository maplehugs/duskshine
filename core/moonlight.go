package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrNoMoonlight means there is nothing here to connect with.
var ErrNoMoonlight = errors.New("Moonlight is missing from the duskshine folder. Extract the download again; an antivirus may have removed it.")

func moonlight() (string, error) {
	p, err := findBin("DUSKSHINE_MOONLIGHT", "moonlight", `C:\Program Files\Moonlight Game Streaming\Moonlight.exe`)
	if err != nil {
		return "", ErrNoMoonlight
	}
	return p, nil
}

// Stage is how far a connection has got.
type Stage string

const (
	StageConnecting Stage = "connecting"
	StagePairing    Stage = "pairing" // only the first time with each host
	StageStreaming  Stage = "streaming"
)

// Connect forwards peer to loopback, pairs Moonlight with it if needed (the
// host agent types the PIN for us) and streams app until Moonlight exits or
// ctx ends. stage, if not nil, is told about progress.
func (n *Node) Connect(ctx context.Context, peer Peer, app string, prefs StreamPrefs, stage func(Stage)) error {
	if stage == nil {
		stage = func(Stage) {}
	}
	stage(StageConnecting)
	ml, err := moonlight()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	base, err := n.HostPort(ctx, peer)
	if err != nil {
		return err
	}
	lo, err := n.Forward(ctx, peer, base)
	if err != nil {
		return err
	}
	addr := MoonlightAddr(lo, base)

	// `list` only works against a host we're paired with
	apps, err := quiet(exec.CommandContext(ctx, ml, "list", addr)).Output()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		stage(StagePairing)
		if apps, err = n.pair(ctx, ml, addr, peer); err != nil {
			return err
		}
	}
	if app == "" {
		app = pickApp(string(apps))
	}
	stage(StageStreaming)
	cmd := exec.CommandContext(ctx, ml, append(append([]string{"stream"}, prefs.Args()...), addr, app)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("Moonlight closed with an error: %w", err)
	}
	return ctx.Err()
}

// pickApp chooses from `moonlight list` output (CRLF on Windows): the plain
// desktop if the host has one, otherwise its first app.
func pickApp(list string) string {
	var first string
	for _, l := range strings.Split(list, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if strings.EqualFold(l, DesktopApp) || strings.EqualFold(l, "Escritorio") {
			return l
		}
		if first == "" {
			first = l
		}
	}
	return first
}

// MoonlightAddr is how Moonlight should be pointed at a forwarded host.
func MoonlightAddr(lo string, base uint16) string {
	if base == DefaultPort {
		return lo
	}
	return fmt.Sprintf("%s:%d", lo, base)
}

// pair pairs Moonlight with a host and returns the host's app list.
func (n *Node) pair(ctx context.Context, ml, addr string, peer Peer) ([]byte, error) {
	pin := fmt.Sprintf("%04d", rand.IntN(10000))
	name, _ := os.Hostname()
	return runPair(ctx, ml, addr, pin, func() error { return n.RequestPin(ctx, peer, pin, name) })
}

// runPair runs `moonlight pair` while enter gives the PIN to the host. When it
// is done Moonlight waits for someone to press OK in a dialog, so this checks
// with `moonlight list`, which works once the pairing is saved, and closes it.
func runPair(ctx context.Context, ml, addr, pin string, enter func() error) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, ml, "pair", addr, "--pin", pin)
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	defer func() { cancel(); <-done }()

	err := ErrNoPendingPair
	for i := 0; i < 30 && errors.Is(err, ErrNoPendingPair); i++ {
		select {
		case <-done:
			return nil, errors.New("Moonlight closed before pairing finished")
		case <-time.After(time.Second):
		}
		err = enter()
	}
	if err != nil {
		return nil, fmt.Errorf("pairing failed: %w", err)
	}
	var apps []byte
	for range 10 {
		if apps, err = quiet(exec.CommandContext(ctx, ml, "list", addr)).Output(); err == nil || ctx.Err() != nil {
			return apps, err
		}
		time.Sleep(500 * time.Millisecond)
	}
	var why []byte
	if ee := (*exec.ExitError)(nil); errors.As(err, &ee) {
		why = bytes.TrimSpace(ee.Stderr)
	}
	return nil, fmt.Errorf("listing apps: %w %s", err, why)
}

// StreamPrefs are Moonlight's stream options. Empty/absent fields keep
// whatever Moonlight itself is set to.
type StreamPrefs struct {
	Resolution  string          `json:"resolution,omitempty"` // WxH
	FPS         int             `json:"fps,omitempty"`
	Bitrate     int             `json:"bitrate,omitempty"` // Kbps
	DisplayMode string          `json:"display_mode,omitempty"`
	Codec       string          `json:"codec,omitempty"`
	Decoder     string          `json:"decoder,omitempty"`
	Audio       string          `json:"audio,omitempty"`
	SystemKeys  string          `json:"system_keys,omitempty"`
	Toggles     map[string]bool `json:"toggles,omitempty"` // flag -> on/off
}

var (
	streamChoices = map[string][]string{
		"display-mode":        {"borderless", "fullscreen", "windowed"},
		"video-codec":         {"auto", "H.264", "HEVC", "AV1"},
		"video-decoder":       {"auto", "hardware", "software"},
		"audio-config":        {"stereo", "5.1-surround", "7.1-surround"},
		"capture-system-keys": {"never", "fullscreen", "always"},
	}
	// StreamToggles are Moonlight's on/off options (--x / --no-x).
	StreamToggles = []string{"vsync", "frame-pacing", "hdr", "yuv444", "performance-overlay", "game-optimization",
		"audio-on-host", "mute-on-focus-loss", "absolute-mouse", "multi-controller", "keep-awake", "quit-after",
		"mouse-buttons-swap", "reverse-scroll-direction", "swap-gamepad-buttons", "background-gamepad"}
	resRe = regexp.MustCompile(`^\d{3,5}x\d{3,5}$`)
)

// DefaultStream is what a fresh install streams with: Moonlight's own defaults.
var DefaultStream = StreamPrefs{Resolution: "1920x1080", FPS: 60, Bitrate: 20000, DisplayMode: "borderless",
	Codec: "auto", Decoder: "auto", Audio: "stereo", SystemKeys: "never",
	Toggles: map[string]bool{"vsync": true, "game-optimization": true, "multi-controller": true, "keep-awake": true}}

// Filled returns p with every option set, using the default where p has nothing
// or something Moonlight wouldn't take.
func (p StreamPrefs) Filled() StreamPrefs {
	d := DefaultStream
	if !resRe.MatchString(p.Resolution) {
		p.Resolution = d.Resolution
	}
	if p.FPS < 10 || p.FPS > 500 {
		p.FPS = d.FPS
	}
	if p.Bitrate < 500 || p.Bitrate > 500000 {
		p.Bitrate = d.Bitrate
	}
	for _, c := range []struct {
		flag string
		v    *string
		def  string
	}{{"display-mode", &p.DisplayMode, d.DisplayMode}, {"video-codec", &p.Codec, d.Codec}, {"video-decoder", &p.Decoder, d.Decoder},
		{"audio-config", &p.Audio, d.Audio}, {"capture-system-keys", &p.SystemKeys, d.SystemKeys}} {
		if !slices.Contains(streamChoices[c.flag], *c.v) {
			*c.v = c.def
		}
	}
	all := map[string]bool{}
	for _, t := range StreamToggles {
		on, ok := p.Toggles[t]
		all[t] = ok && on || !ok && d.Toggles[t]
	}
	p.Toggles = all
	return p
}

// Args turns the prefs into moonlight flags. Every option is passed, so what
// duskshine shows is what you get, whatever Moonlight itself is set to.
func (p StreamPrefs) Args() []string {
	p = p.Filled()
	a := []string{
		// Moonlight sees a 127.x address and would pick LAN-sized packets, but the
		// host is across the internet inside a 1280-MTU tunnel: keep each video
		// packet in one tunnel packet, as Moonlight itself does for remote hosts.
		"--packet-size", "1024",
		"--resolution", p.Resolution, "--fps", strconv.Itoa(p.FPS), "--bitrate", strconv.Itoa(p.Bitrate),
		"--display-mode", p.DisplayMode, "--video-codec", p.Codec, "--video-decoder", p.Decoder,
		"--audio-config", p.Audio, "--capture-system-keys", p.SystemKeys,
	}
	for _, t := range StreamToggles {
		if p.Toggles[t] {
			a = append(a, "--"+t)
		} else {
			a = append(a, "--no-"+t)
		}
	}
	return a
}

// OpenMoonlight starts Moonlight's own window (its full settings live there).
func OpenMoonlight() error {
	ml, err := moonlight()
	if err != nil {
		return err
	}
	cmd := exec.Command(ml)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
