package core

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tailscale.com/net/netns"
	"tailscale.com/tailcfg"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

// testMesh starts a throwaway control server and returns a function that joins nodes to it.
func testMesh(t *testing.T) func(name string) *Node {
	t.Helper()
	netns.SetEnabled(false)
	t.Cleanup(func() { netns.SetEnabled(true) })
	control := &testcontrol.Server{
		DERPMap:          integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"),
		DNSConfig:        &tailcfg.DNSConfig{Proxied: true},
		MagicDNSDomain:   "mesh.test",
		AllNodesSameUser: true,
		Logf:             logger.Discard,
	}
	control.HTTPTestServer = httptest.NewServer(control)
	t.Cleanup(control.HTTPTestServer.Close)
	return func(name string) *Node {
		n := NewNode(t.TempDir(), control.HTTPTestServer.URL, name, "")
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := n.Up(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { n.Close() })
		return n
	}
}

func waitPeer(t *testing.T, n *Node, name string) Peer {
	t.Helper()
	for range 100 {
		if p, err := n.FindPeer(context.Background(), name); err == nil { // testcontrol never sets Online
			return p
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s never showed up", name)
	return Peer{}
}

const testPort = 41989 // base port of the fake Sunshine

// TestStreamThroughMesh runs a fake Sunshine behind Host and reaches it through
// Forward, the way Moonlight does: TCP, then video-sized UDP bursts.
func TestStreamThroughMesh(t *testing.T) {
	join := testMesh(t)
	host, client := join("host"), join("client")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ln, err := net.Listen("tcp", "127.0.0.1:41989")
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "sunshine") }))

	// the video port: answers each hello with frames of back-to-back packets
	video, err := net.ListenPacket("udp", "127.0.0.1:41998")
	if err != nil {
		t.Skip(err)
	}
	defer video.Close()
	// 60 fps at ~50 Mbps, with a keyframe of ~1 MB twice a second
	const frames, perFrame, keyframe, size = 90, 100, 1000, 1040
	total := frames*perFrame + frames/30*(keyframe-perFrame)
	go func() {
		b := make([]byte, 64)
		_, src, err := video.ReadFrom(b)
		if err != nil {
			return
		}
		pkt := make([]byte, size)
		seq := uint32(0)
		for f := range frames {
			n := perFrame
			if f%30 == 0 {
				n = keyframe
			}
			for range n {
				binary.BigEndian.PutUint32(pkt, seq)
				video.WriteTo(pkt, src)
				seq++
			}
			time.Sleep(time.Second / 60)
		}
	}()

	if err := host.Host(ctx, &Sunshine{Port: testPort}); err != nil {
		t.Fatal(err)
	}
	peer := waitPeer(t, client, "host")
	info, err := client.Info(ctx, peer)
	if err != nil || info.Port != testPort {
		t.Fatalf("info = %+v, %v", info, err)
	}
	for range 50 { // streams start on the direct path in practice
		if p, err := client.Ping(ctx, peer); err == nil && p.Direct {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	lo, err := client.Forward(ctx, peer, info.Port)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := http.Get("http://" + net.JoinHostPort(lo, "41989"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "sunshine" {
		t.Fatalf("tcp relay returned %q", body)
	}

	c, err := net.Dial("udp", net.JoinHostPort(lo, "41998"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.(*net.UDPConn).SetReadBuffer(4 << 20) // Moonlight does the same
	c.Write([]byte("hello"))
	got, late, last := 0, 0, uint32(0)
	b := make([]byte, 2048)
	for {
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := c.Read(b)
		if err != nil {
			break
		}
		if n != size {
			t.Fatalf("packet of %d bytes, want %d", n, size)
		}
		if seq := binary.BigEndian.Uint32(b); seq < last {
			late++
		} else {
			last = seq
		}
		got++
	}
	loss := 100 * float64(total-got) / float64(total)
	t.Logf("%d/%d packets, %.2f%% lost, %d out of order", got, total, loss, late)
	if loss > 10 { // loopback runs far faster than any real link; this only catches a broken relay
		t.Errorf("lost %.2f%% of the video", loss)
	}
}
