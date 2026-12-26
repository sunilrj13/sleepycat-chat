package transport

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"lanmsg/internal/protocol"
	"lanmsg/internal/storage"
)

type testHandler struct {
	mu      sync.Mutex
	envs    []protocol.Envelope
	hsPeers []string
	gotCh   chan protocol.Envelope
}

func (h *testHandler) OnEnvelope(_ string, _ string, env protocol.Envelope) {
	h.mu.Lock()
	h.envs = append(h.envs, env)
	h.mu.Unlock()
	if h.gotCh != nil {
		h.gotCh <- env
	}
}

func (h *testHandler) OnPeerHandshake(peerID, _, _ string, _ int, _ string) {
	h.mu.Lock()
	h.hsPeers = append(h.hsPeers, peerID)
	h.mu.Unlock()
}

func TestDirectHandshakeAndMessageExchange(t *testing.T) {
	dbA, err := storage.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dbA.Close()
	dbB, err := storage.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dbB.Close()

	certA, _, err := protocol.EnsureIdentityCert(t.TempDir(), "peer-a")
	if err != nil {
		t.Fatal(err)
	}
	certB, fpB, err := protocol.EnsureIdentityCert(t.TempDir(), "peer-b")
	if err != nil {
		t.Fatal(err)
	}

	hA := &testHandler{gotCh: make(chan protocol.Envelope, 4)}
	hB := &testHandler{gotCh: make(chan protocol.Envelope, 4)}

	nodeA := NewNode("peer-a", "Alice", 0, certA, dbA, hA)
	nodeB := NewNode("peer-b", "Bob", 0, certB, dbB, hB)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := nodeA.Start(ctx); err != nil {
		t.Fatal(err)
	}
	portB, err := nodeB.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}

	peerB, err := nodeA.DialManualIP(ctx, "127.0.0.1", portB)
	if err != nil {
		t.Fatalf("DialManualIP failed: %v", err)
	}
	if peerB.PeerID != "peer-b" || peerB.DisplayName != "Bob" || peerB.CertFingerprint != fpB {
		t.Fatalf("unexpected peerB: %+v", peerB)
	}

	payload, _ := json.Marshal(protocol.TextPayload{Body: "namaste"})
	err = nodeA.Send(ctx, "127.0.0.1", portB, "peer-b", protocol.Envelope{
		Type:       protocol.TypeText,
		ID:         "m1",
		FromPeerID: "peer-a",
		ToPeerID:   "peer-b",
		Timestamp:  time.Now().Unix(),
		Payload:    payload,
	})
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	select {
	case got := <-hB.gotCh:
		if got.ID != "m1" || got.FromPeerID != "peer-a" {
			t.Fatalf("unexpected envelope received: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for message at nodeB")
	}

	// Spoofed cert for peer-b must be rejected by TOFU.
	spoofCert, _, err := protocol.EnsureIdentityCert(t.TempDir(), "peer-b")
	if err != nil {
		t.Fatal(err)
	}
	nodeSpoof := NewNode("peer-b", "BobSpoof", 0, spoofCert, dbB, hB)
	portSpoof, err := nodeSpoof.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := nodeA.Send(ctx, "127.0.0.1", portSpoof, "peer-b", protocol.Envelope{
		Type: protocol.TypeText, ID: "m2", FromPeerID: "peer-a", ToPeerID: "peer-b",
	}); err == nil {
		t.Fatalf("expected TOFU rejection for spoofed peer-b cert")
	}
}
