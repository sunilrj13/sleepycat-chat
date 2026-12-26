package discovery

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"
)

func TestHelloAndByeOverUDP(t *testing.T) {
	// Pick a free UDP port for isolated loopback test.
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := pc.LocalAddr().(*net.UDPAddr).Port
	_ = pc.Close()

	var mu sync.Mutex
	var gotPeer DiscoveredPeer
	var gotBye string

	recv := New("peer-b", "Bob", 25002, port,
		func(p DiscoveredPeer) {
			mu.Lock()
			gotPeer = p
			mu.Unlock()
		},
		func(peerID string) {
			mu.Lock()
			gotBye = peerID
			mu.Unlock()
		},
		nil,
	)
	recv.BindAddr = "127.0.0.1"
	recv.TargetAddrs = []net.IP{net.ParseIP("127.0.0.1")}
	recv.HelloInterval = 80 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := recv.Start(ctx); err != nil {
		t.Fatalf("recv.Start failed: %v", err)
	}

	// Send a HELLO packet directly from sender helper using same target.
	sender := New("peer-a", "Alice", 25001, port, nil, nil, nil)
	sender.TargetAddrs = []net.IP{net.ParseIP("127.0.0.1")}
	if err := sender.SendHello(); err != nil {
		t.Fatalf("SendHello failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		id := gotPeer.PeerID
		mu.Unlock()
		if id == "peer-a" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	if gotPeer.PeerID != "peer-a" || gotPeer.DisplayName != "Alice" || gotPeer.Port != 25001 {
		mu.Unlock()
		t.Fatalf("unexpected discovered peer: %+v", gotPeer)
	}
	mu.Unlock()

	if err := sender.SendBye(); err != nil {
		t.Fatalf("SendBye failed: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		b := gotBye
		mu.Unlock()
		if b == "peer-a" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotBye != "peer-a" {
		t.Fatalf("expected bye from peer-a, got %q", gotBye)
	}
}

func TestPeerTimeoutReaper(t *testing.T) {
	var mu sync.Mutex
	var timedOut string
	svc := New("me", "Me", 25001, 0, nil, nil, func(peerID string) {
		mu.Lock()
		timedOut = peerID
		mu.Unlock()
	})
	svc.PeerTimeout = 80 * time.Millisecond
	svc.ReapInterval = 30 * time.Millisecond

	svc.RecordSeen("peer-old", time.Now().Add(-200*time.Millisecond))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.runReaper(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		id := timedOut
		mu.Unlock()
		if id == "peer-old" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("expected peer-old to time out")
}
