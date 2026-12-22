//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// `moonlight pair` never exits by itself: it waits for a click on its OK button.
func TestPairClosesMoonlight(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ml := filepath.Join(dir, "moonlight")
	os.WriteFile(ml, []byte(`#!/bin/sh
cd "$(dirname "$0")"
case $1 in
pair) exec sleep 60 ;;
list) [ -f saved ] && echo Desktop || exit 255 ;;
esac
`), 0o755)
	tries := 0
	start := time.Now()
	apps, err := runPair(t.Context(), ml, "127.0.0.2", "1234", func() error {
		if tries++; tries < 2 {
			return ErrNoPendingPair
		}
		time.AfterFunc(time.Second, func() { os.WriteFile(filepath.Join(dir, "saved"), nil, 0o600) })
		return nil
	})
	if err != nil || string(apps) != "Desktop\n" {
		t.Fatalf("got %q, %v", apps, err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Fatalf("took %v", d)
	}
}
