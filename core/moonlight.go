package core

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"strings"
	"time"
)

func moonlight() (string, error) {
	return findBin("DUSKSHINE_MOONLIGHT", "moonlight", `C:\Program Files\Moonlight Game Streaming\Moonlight.exe`)
}

// Connect forwards peer to loopback, pairs Moonlight with it if needed (the
// host agent types the PIN for us) and streams app until Moonlight exits.
func (n *Node) Connect(ctx context.Context, peer Peer, app string) error {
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
	if app == "" { // the host's first app
		out, err := exec.CommandContext(ctx, ml, "list", addr).Output()
		if err != nil {
			return fmt.Errorf("listing apps: %w", err)
		}
		app, _, _ = strings.Cut(strings.TrimSpace(string(out)), "\n")
	}
	cmd := exec.CommandContext(ctx, ml, "stream", addr, app)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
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
