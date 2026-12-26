package config

import "testing"

func TestLoadOrInitCreatesPersistentPeerID(t *testing.T) {
	dir := t.TempDir()
	s1, err := LoadOrInit(dir)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if s1.PeerID == "" || s1.DiscoveryPort != 24260 || s1.MaxAutoDownloadMB != 500 {
		t.Fatalf("unexpected defaults: %+v", s1)
	}
	if s1.DisplayName == "" || s1.ListenPort != 24261 || s1.Theme != "light" || !s1.ReadReceipts || !s1.NotifySound || s1.NotifyOnRead {
		t.Fatalf("unexpected settings defaults: %+v", s1)
	}

	s2, err := LoadOrInit(dir)
	if err != nil {
		t.Fatalf("unexpected err on reload: %v", err)
	}
	if s1.PeerID != s2.PeerID {
		t.Fatalf("peer_id changed across loads: %s != %s", s1.PeerID, s2.PeerID)
	}
}

func TestSaveAndReloadSettings(t *testing.T) {
	dir := t.TempDir()
	s, err := LoadOrInit(dir)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	s.DisplayName = "Aman"
	s.Theme = "dark"
	s.NotifyOnRead = true
	if err := Save(dir, s); err != nil {
		t.Fatalf("save failed: %v", err)
	}
	reloaded, err := LoadOrInit(dir)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if reloaded.DisplayName != "Aman" || reloaded.Theme != "dark" || !reloaded.NotifyOnRead {
		t.Fatalf("reloaded mismatch: %+v", reloaded)
	}
}
