package core

import (
	"slices"
	"testing"
)

func TestStreamArgs(t *testing.T) {
	p := StreamPrefs{Resolution: "1920x1080", FPS: 120, Bitrate: 50000, Codec: "HEVC", DisplayMode: "--evil",
		Toggles: map[string]bool{"hdr": true, "vsync": false, "--x": true}}
	got := p.Args()
	want := []string{"--packet-size", "1024", "--resolution", "1920x1080", "--fps", "120", "--bitrate", "50000", "--video-codec", "HEVC", "--no-vsync", "--hdr"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if a := (StreamPrefs{Resolution: "1920x1080;rm"}).Args(); len(a) != 2 {
		t.Fatalf("bad resolution passed: %v", a)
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
