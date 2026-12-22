package core

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDisplays(t *testing.T) {
	dir := t.TempDir()
	log := `Info: [wlgrab] Monitor 0 is DP-1: Acer Technologies - KG241Y S - DP-1
Info: [wlgrab] Monitor 1 is HDMI-A-1: Sceptre Tech Inc - Sceptre F22 - HDMI-A-1
Info: [wlgrab] Monitor 0 is DP-1: Acer Technologies - KG241Y S - DP-1
Info: Detected display: DUMMY0 (id: 0)DUMMY0 connected: true
Info: Detected display: DUMMY1 (id: 1)DUMMY1 connected: false
Info: Output Name       : \\.\DISPLAY2
`
	os.WriteFile(filepath.Join(dir, "sunshine.log"), []byte(log), 0o600)
	got := (&Sunshine{dir: dir}).Displays()
	want := []Display{{"0", "Acer Technologies - KG241Y S - DP-1"}, {"1", "Sceptre Tech Inc - Sceptre F22 - HDMI-A-1"}, {`\\.\DISPLAY2`, "DISPLAY2"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestActive(t *testing.T) {
	s := &Sunshine{dir: t.TempDir()}
	log := `Info: [wlgrab] Monitor 0 is DP-1: Acer - DP-1
Info: [wlgrab] Monitor 1 is HDMI-A-1: Sceptre - HDMI-A-1
Info: [wlgrab] Selected monitor [Acer - DP-1] for streaming
Info: Found H.264 encoder: h264_nvenc [nvenc]
Info: Screencasting with Wayland's protocol
Info: [wlgrab] Selected monitor [Sceptre - HDMI-A-1] for streaming
`
	os.WriteFile(filepath.Join(s.dir, "sunshine.log"), []byte(log), 0o600)
	if got, want := s.Active(), (Active{"1", "nvenc", "Wayland"}); got != want {
		t.Errorf("got %+v want %+v", got, want)
	}
	s.prefs.Display = "0" // set by hand
	if got := s.Active().Display; got != "0" {
		t.Errorf("display %q, want the configured one", got)
	}
}

// Sunshine holds the answer to a PIN until pairing ends, which is slow over a relay.
func TestPinSlowPairing(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			io.WriteString(w, `{"pairings":[{"id":"0123456789abcdef0123456789abcdef"}]}`)
			return
		}
		time.Sleep(6 * time.Second)
		io.WriteString(w, `{"status":true}`)
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	if err := (&Sunshine{Port: uint16(port - 1)}).Pin("1234", "laptop"); err != nil {
		t.Fatal(err)
	}
}
