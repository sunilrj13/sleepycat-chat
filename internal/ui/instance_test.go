package ui

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestAcquireSingleInstance(t *testing.T) {
	dir := t.TempDir()

	var mu sync.Mutex
	wakes := 0
	release, already, err := AcquireSingleInstance(dir, func() {
		mu.Lock()
		wakes++
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if already {
		t.Fatal("first acquire reported already running")
	}
	if _, err := os.Stat(filepath.Join(dir, instanceFile)); err != nil {
		t.Fatalf("port file missing: %v", err)
	}

	// A second launch on the same data directory must not become primary
	// and must wake the first one.
	_, already, err = AcquireSingleInstance(dir, func() { t.Error("second instance should not be woken") })
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	if !already {
		t.Fatal("second acquire should report already running")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := wakes
		mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("first instance woke %d times, want 1", n)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// After the primary releases, the next launch becomes primary again.
	release()
	if _, err := os.Stat(filepath.Join(dir, instanceFile)); !os.IsNotExist(err) {
		t.Fatalf("port file should be removed on release, stat err=%v", err)
	}
	release2, already, err := AcquireSingleInstance(dir, func() {})
	if err != nil || already {
		t.Fatalf("acquire after release: already=%v err=%v", already, err)
	}
	release2()
}

func TestAcquireSingleInstanceStalePortFile(t *testing.T) {
	dir := t.TempDir()
	// Port 1 on loopback is practically never a PingBox listener.
	if err := os.WriteFile(filepath.Join(dir, instanceFile), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	release, already, err := AcquireSingleInstance(dir, nil)
	if err != nil {
		t.Fatalf("acquire with stale file: %v", err)
	}
	if already {
		t.Fatal("stale port file must not count as a running instance")
	}
	defer release()
	if got := readPort(filepath.Join(dir, instanceFile)); got <= 1 {
		t.Fatalf("port file not rewritten, port=%d", got)
	}
	// Garbage files are ignored too.
	release()
	if err := os.WriteFile(filepath.Join(dir, instanceFile), []byte("not-a-port"), 0o644); err != nil {
		t.Fatal(err)
	}
	r3, already, err := AcquireSingleInstance(dir, nil)
	if err != nil || already {
		t.Fatalf("garbage port file: already=%v err=%v", already, err)
	}
	r3()
}
