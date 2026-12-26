package storage

import (
	"path/filepath"
	"testing"
)

func TestListPeersKeepsOfflineAndSortsPinnedThenAlphabetical(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "lanmsg.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	peers := []Peer{
		{PeerID: "p-zara", DisplayName: "Zara", IP: "192.168.1.10", Port: 24261, Online: true, LastSeen: 100},
		{PeerID: "p-alice", DisplayName: "alice", IP: "192.168.1.11", Port: 24261, Online: false, LastSeen: 90},
		{PeerID: "p-bob", DisplayName: "Bob", IP: "192.168.1.12", Port: 24261, Online: true, LastSeen: 110},
	}
	for _, p := range peers {
		if err := db.UpsertPeer(p); err != nil {
			t.Fatalf("UpsertPeer %s failed: %v", p.PeerID, err)
		}
	}
	if err := db.SetPeerPinned("p-zara", true); err != nil {
		t.Fatalf("SetPeerPinned failed: %v", err)
	}
	if err := db.SetPeerOnline("p-alice", false, 95); err != nil {
		t.Fatalf("SetPeerOnline failed: %v", err)
	}

	got, err := db.ListPeers()
	if err != nil {
		t.Fatalf("ListPeers failed: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 peers (including offline), got %d", len(got))
	}
	if got[0].PeerID != "p-zara" || !got[0].Pinned || !got[0].Online {
		t.Fatalf("expected Zara first (pinned), got %+v", got[0])
	}
	if got[1].PeerID != "p-alice" || got[1].Online {
		t.Fatalf("expected alice second (offline alphabetical), got %+v", got[1])
	}
	if got[2].PeerID != "p-bob" || !got[2].Online {
		t.Fatalf("expected Bob third, got %+v", got[2])
	}
}

func TestSetAndGetPeerFingerprint(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "lanmsg.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	if err := db.UpsertPeer(Peer{PeerID: "p1", DisplayName: "Dev", IP: "10.0.0.5", Port: 24261, Online: true}); err != nil {
		t.Fatalf("UpsertPeer failed: %v", err)
	}
	if err := db.SetPeerFingerprint("p1", "deadbeef"); err != nil {
		t.Fatalf("SetPeerFingerprint failed: %v", err)
	}
	p, err := db.GetPeer("p1")
	if err != nil {
		t.Fatalf("GetPeer failed: %v", err)
	}
	if p.CertFingerprint != "deadbeef" {
		t.Fatalf("fingerprint mismatch: %q", p.CertFingerprint)
	}
}

func TestPeerNicknameStatusAndMute(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "lanmsg.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := db.UpsertPeer(Peer{PeerID: "p1", DisplayName: "Rahul", StatusText: "Busy", Online: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetPeerNickname("p1", "Bhai"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetPeerMuted("p1", true); err != nil {
		t.Fatal(err)
	}
	peers, err := db.ListPeers()
	if err != nil || len(peers) != 1 {
		t.Fatalf("ListPeers failed: %v", err)
	}
	if peers[0].CustomName != "Bhai" || peers[0].StatusText != "Busy" || !peers[0].Muted {
		t.Fatalf("unexpected peer metadata: %+v", peers[0])
	}
}
