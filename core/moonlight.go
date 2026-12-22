package core

import (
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

func moonlight() (string, error) {
	return findBin("DUSKSHINE_MOONLIGHT", "moonlight", `C:\Program Files\Moonlight Game Streaming\Moonlight.exe`)
}

// Connect forwards peer to loopback, pairs Moonlight with it if needed (the
// host agent types the PIN for us) and streams app until Moonlight exits.
func (n *Node) Connect(ctx context.Context, peer Peer, app string, prefs StreamPrefs) error {
	ml, err := moonlight()
	if err != nil {
		return fmt.Errorf("Moonlight not found: %w", err)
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
	if exec.CommandContext(ctx, ml, "list", addr).Run() != nil {
		if err := n.pair(ctx, ml, addr, peer); err != nil {
			return err
		}
	}
	if app == "" {
		out, err := exec.CommandContext(ctx, ml, "list", addr).Output()
		if err != nil {
			return fmt.Errorf("listing apps: %w", err)
		}
		app = pickApp(string(out))
	}
	cmd := exec.CommandContext(ctx, ml, append(append([]string{"stream"}, prefs.Args()...), addr, app)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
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
		if strings.EqualFold(l, DesktopApp) || strings.EqualFold(l, "Desktop") {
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

func (n *Node) pair(ctx context.Context, ml, addr string, peer Peer) error {
	pin := fmt.Sprintf("%04d", rand.IntN(10000))
	cmd := exec.CommandContext(ctx, ml, "pair", addr, "--pin", pin)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	name, _ := os.Hostname()
	var lastErr error
	for i := 0; i < 30; i++ {
		select {
		case err := <-done:
			if err != nil {
				return fmt.Errorf("pairing failed: %v (last host answer: %v)", err, lastErr)
			}
			return nil
		case <-time.After(time.Second):
		}
		if lastErr = n.RequestPin(ctx, peer, pin, name); lastErr == nil {
			return <-done
		} else if !errors.Is(lastErr, ErrNoPendingPair) {
			cmd.Process.Kill()
			return lastErr
		}
	}
	cmd.Process.Kill()
	return fmt.Errorf("pairing timed out: %v", lastErr)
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

// Args turns the prefs into moonlight flags, dropping anything not on the allowlists.
func (p StreamPrefs) Args() []string {
	// Moonlight sees a 127.x address and would pick LAN-sized packets, but the
	// host is across the internet inside a 1280-MTU tunnel: keep each video
	// packet in one tunnel packet, as Moonlight itself does for remote hosts.
	a := []string{"--packet-size", "1024"}
	if resRe.MatchString(p.Resolution) {
		a = append(a, "--resolution", p.Resolution)
	}
	if p.FPS >= 10 && p.FPS <= 500 {
		a = append(a, "--fps", strconv.Itoa(p.FPS))
	}
	if p.Bitrate >= 500 && p.Bitrate <= 500000 {
		a = append(a, "--bitrate", strconv.Itoa(p.Bitrate))
	}
	for flag, v := range map[string]string{"display-mode": p.DisplayMode, "video-codec": p.Codec,
		"video-decoder": p.Decoder, "audio-config": p.Audio, "capture-system-keys": p.SystemKeys} {
		if slices.Contains(streamChoices[flag], v) {
			a = append(a, "--"+flag, v)
		}
	}
	for _, t := range StreamToggles {
		if on, ok := p.Toggles[t]; ok {
			if on {
				a = append(a, "--"+t)
			} else {
				a = append(a, "--no-"+t)
			}
		}
	}
	return a
}

// OpenMoonlight starts Moonlight's own window (its full settings live there).
func OpenMoonlight() error {
	ml, err := moonlight()
	if err != nil {
		return fmt.Errorf("Moonlight not found: %w", err)
	}
	cmd := exec.Command(ml)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
