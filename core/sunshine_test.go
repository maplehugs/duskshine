package core

import (
	"os"
	"path/filepath"
	"testing"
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
