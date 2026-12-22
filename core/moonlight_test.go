package core

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestStreamArgs(t *testing.T) {
	p := StreamPrefs{Resolution: "2560x1440", FPS: 120, Codec: "HEVC", DisplayMode: "--evil",
		Toggles: map[string]bool{"hdr": true, "vsync": false, "--x": true}}
	got := " " + strings.Join(p.Args(), " ") + " "
	for _, want := range []string{"--packet-size 1024", "--resolution 2560x1440", "--fps 120", "--video-codec HEVC", "--hdr", "--no-vsync",
		"--bitrate 20000", "--display-mode borderless", "--keep-awake", "--no-absolute-mouse"} { // the second line is defaults
		if !strings.Contains(got, " "+want+" ") {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "evil") || strings.Contains(got, "--x") {
		t.Errorf("passed something off the allowlists: %s", got)
	}
	if a := (StreamPrefs{Resolution: "1920x1080;rm"}).Args(); slices.Contains(a, "1920x1080;rm") {
		t.Errorf("bad resolution passed: %v", a)
	}
}

func TestPickApp(t *testing.T) {
	for in, want := range map[string]string{
		"1. Izquierda (HDMI)\r\n2. Derecha (DP)\r\n":                 "1. Izquierda (HDMI)",
		"1. Izquierda (HDMI)\r\nEscritorio\r\nSteam Big Picture\r\n": "Escritorio",
		"Steam Big Picture\nDesktop\n":                               "Desktop",
		"":                                                           "",
	} {
		if got := pickApp(in); got != want {
			t.Errorf("pickApp(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPickPeer(t *testing.T) {
	p := func(name, ip string, on bool) Peer { return Peer{Name: name, IP: netip.MustParseAddr(ip), Online: on} }
	peers := []Peer{p("DESKTOP", "100.64.0.1", false), p("DESKTOP", "100.64.0.2", true), p("nas", "100.64.0.3", false),
		p("twin", "100.64.0.4", true), p("twin", "100.64.0.5", true)}
	for in, want := range map[string]string{
		"desktop": "100.64.0.2", "100.64.0.1": "100.64.0.1", "nas": "100.64.0.3", "twin": "", "nope": "",
	} {
		got, err := pickPeer(peers, in)
		if want == "" && err == nil || want != "" && got.IP.String() != want {
			t.Errorf("pickPeer(%q) = %v, %v; want %q", in, got, err, want)
		}
	}
}

func TestLock(t *testing.T) {
	dir := t.TempDir()
	release, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir); err != ErrInUse {
		t.Fatalf("second lock: %v, want ErrInUse", err)
	}
	release()
	if release, err = Lock(dir); err != nil {
		t.Fatalf("after release: %v", err)
	}
	release()
}
