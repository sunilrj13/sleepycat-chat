package app

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type eventRecorder struct {
	mu     sync.Mutex
	toasts []ToastEvent
	events []string
}

func (r *eventRecorder) emit(ev string, data any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
	if t, ok := data.(ToastEvent); ok && ev == "notify:toast" {
		r.toasts = append(r.toasts, t)
	}
}

func (r *eventRecorder) hasToast(kind string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.toasts {
		if t.Kind == kind {
			return true
		}
	}
	return false
}

func newTestService(t *testing.T, name string, rec *eventRecorder) (*Service, string) {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	dlDir := filepath.Join(t.TempDir(), "dl")
	svc, err := NewService(dataDir, rec.emit)
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	s := svc.GetSettings()
	s.DisplayName = name
	s.DiscoveryPort = 0
	s.DownloadDir = dlDir
	s.NotifySound = false
	s.NotifyOnRead = true
	if err := svc.UpdateSettings(s); err != nil {
		t.Fatalf("UpdateSettings failed: %v", err)
	}
	svc.SetListenPort(0)
	svc.DisableOSNotifications = true
	t.Cleanup(svc.Shutdown)
	return svc, dlDir
}

func TestOfflineMessageAndFileAutoFlush(t *testing.T) {
	recA := &eventRecorder{}
	svcA, _ := newTestService(t, "Alice", recA)
	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	if err := svcA.Start(ctxA); err != nil {
		t.Fatal(err)
	}
	defer svcA.Shutdown()

	recB := &eventRecorder{}
	svcB, dlB := newTestService(t, "Bob", recB)

	// Teach svcA about Bob while Bob is offline.
	bobID := svcB.GetSelf().PeerID
	if err := svcA.RegisterOfflinePeerForTest(bobID, "Bob", "127.0.0.1", 0); err != nil {
		t.Fatal(err)
	}

	// Send text and file while Bob is offline -> must queue locally.
	srcFile := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(srcFile, []byte("offline payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	msg, err := svcA.SendMessage(bobID, "hello offline bob", "")
	if err != nil || msg.Status != "queued" {
		t.Fatalf("expected queued message, got msg=%+v err=%v", msg, err)
	}
	if _, err := svcA.SendFiles(bobID, []string{srcFile}); err != nil {
		t.Fatalf("SendFiles while offline failed: %v", err)
	}
	// Remove original file to verify staging resilience.
	_ = os.Remove(srcFile)

	if !recA.hasToast("queued") {
		t.Fatalf("expected queued toast notification")
	}

	// Start Bob and connect via manual IP handshake (which triggers peer online + outbox flush).
	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelB()
	if err := svcB.Start(ctxB); err != nil {
		t.Fatal(err)
	}
	defer svcB.Shutdown()

	bobPort := svcB.BoundPort()
	if _, err := svcA.AddPeerByIP("127.0.0.1", bobPort); err != nil {
		t.Fatalf("AddPeerByIP failed: %v", err)
	}

	// Wait for Bob to receive both text and auto-downloaded file.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		msgsB, _ := svcB.GetMessages(bobID) // Wait: from Bob's view chatID is Alice's PeerID
		_ = msgsB
		aliceMsgs, _ := svcB.GetMessages(svcA.GetSelf().PeerID)
		savedFile := filepath.Join(dlB, "Alice", "notes.txt")
		if len(aliceMsgs) >= 2 {
			if data, err := os.ReadFile(savedFile); err == nil && string(data) == "offline payload" {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}

	savedFile := filepath.Join(dlB, "Alice", "notes.txt")
	data, err := os.ReadFile(savedFile)
	if err != nil || string(data) != "offline payload" {
		t.Fatalf("expected auto-downloaded file at %s, got err=%v data=%q", savedFile, err, string(data))
	}

	// Bob marks chat as read -> Alice sees read status and read toast.
	if err := svcB.MarkAsRead(svcA.GetSelf().PeerID); err != nil {
		t.Fatalf("MarkAsRead failed: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		msgsA, _ := svcA.GetMessages(bobID)
		if len(msgsA) > 0 && msgsA[0].Status == "read" && recA.hasToast("read") {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("expected message status 'read' and read toast on svcA")
}

func TestGroupAndBroadcastFanout(t *testing.T) {
	recA := &eventRecorder{}
	svcA, _ := newTestService(t, "Alice", recA)
	recB := &eventRecorder{}
	svcB, _ := newTestService(t, "Bob", recB)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svcA.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer svcA.Shutdown()
	if err := svcB.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer svcB.Shutdown()

	if _, err := svcA.AddPeerByIP("127.0.0.1", svcB.BoundPort()); err != nil {
		t.Fatal(err)
	}
	bobID := svcB.GetSelf().PeerID
	aliceID := svcA.GetSelf().PeerID

	grp, err := svcA.CreateGroup("Engineering", []string{bobID})
	if err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if _, err := svcA.SendMessage(grp.GroupID, "standup at 10", ""); err != nil {
		t.Fatalf("SendMessage to group failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		msgsB, _ := svcB.GetMessages(grp.GroupID)
		if len(msgsB) == 1 && msgsB[0].Body == "standup at 10" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	msgsB, _ := svcB.GetMessages(grp.GroupID)
	if len(msgsB) != 1 {
		t.Fatalf("expected group message on Bob, got %+v", msgsB)
	}

	if err := svcA.SendBroadcast([]string{bobID}, "all hands!", nil); err != nil {
		t.Fatalf("SendBroadcast failed: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		dmB, _ := svcB.GetMessages(aliceID)
		if len(dmB) == 1 && dmB[0].Body == "all hands!" {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("expected broadcast DM message on Bob")
}

func TestSelfShownInSidebarAndSelfChatWorks(t *testing.T) {
	rec := &eventRecorder{}
	svc, _ := newTestService(t, "Lal chand", rec)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svc.Start(ctx); err != nil {
		t.Fatal(err)
	}

	items, err := svc.GetSidebarItems()
	if err != nil {
		t.Fatal(err)
	}
	selfID := svc.GetSelf().PeerID
	var found bool
	for _, it := range items {
		if it.ID == selfID {
			found = true
			if !it.Online || !it.IsSelf || it.Name != "Lal chand" {
				t.Fatalf("unexpected self sidebar item: %+v", it)
			}
		}
	}
	if !found {
		t.Fatalf("expected self peer %s to appear in sidebar items, got %+v", selfID, items)
	}

	msg, err := svc.SendMessage(selfID, "note to self", "")
	if err != nil {
		t.Fatalf("SendMessage to self failed: %v", err)
	}
	if msg.Status != "read" {
		t.Fatalf("expected self message status 'read', got %q", msg.Status)
	}
	msgs, err := svc.GetMessages(selfID)
	if err != nil || len(msgs) != 1 || msgs[0].Body != "note to self" {
		t.Fatalf("expected 1 saved self message, got %+v err=%v", msgs, err)
	}
}

func TestReactionsDeleteForwardSearchExportAndPaste(t *testing.T) {
	recA := &eventRecorder{}
	svcA, _ := newTestService(t, "Alice", recA)
	recB := &eventRecorder{}
	svcB, dlB := newTestService(t, "Bob", recB)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := svcA.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svcB.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := svcA.AddPeerByIP("127.0.0.1", svcB.BoundPort()); err != nil {
		t.Fatal(err)
	}
	bobID := svcB.GetSelf().PeerID
	aliceID := svcA.GetSelf().PeerID

	// Send text and paste PNG screenshot bytes
	m1, err := svcA.SendMessage(bobID, "check deployment log", "")
	if err != nil {
		t.Fatal(err)
	}
	pngStub := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfake-image"))
	if _, err := svcA.SendBytesAsFile(bobID, "screenshot.png", pngStub); err != nil {
		t.Fatalf("SendBytesAsFile failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		msgsB, _ := svcB.GetMessages(aliceID)
		if len(msgsB) >= 2 {
			if _, err := os.Stat(filepath.Join(dlB, "Alice", "screenshot.png")); err == nil {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(dlB, "Alice", "screenshot.png")); err != nil {
		t.Fatalf("expected pasted screenshot auto-downloaded on Bob: %v", err)
	}

	// React on Bob -> syncs to Alice
	if err := svcB.ReactToMessage(aliceID, m1.ID, "👍"); err != nil {
		t.Fatalf("ReactToMessage failed: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		msgsA, _ := svcA.GetMessages(bobID)
		if len(msgsA) > 0 && len(msgsA[0].Reactions) == 1 && msgsA[0].Reactions[0].Emoji == "👍" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Search & Export
	hits, err := svcA.SearchMessages("deployment", "")
	if err != nil || len(hits) != 1 || hits[0].ID != m1.ID {
		t.Fatalf("SearchMessages failed: %v %+v", err, hits)
	}
	expPath, err := svcA.ExportChat(bobID)
	if err != nil {
		t.Fatalf("ExportChat failed: %v", err)
	}
	expData, err := os.ReadFile(expPath)
	if err != nil || !strings.Contains(string(expData), "check deployment log") {
		t.Fatalf("ExportChat content mismatch: %v %q", err, string(expData))
	}

	// Forward m1 to self
	if err := svcA.ForwardMessage(m1.ID, []string{aliceID}); err != nil {
		t.Fatalf("ForwardMessage failed: %v", err)
	}
	selfMsgs, _ := svcA.GetMessages(aliceID)
	if len(selfMsgs) != 1 || selfMsgs[0].Body != "check deployment log" {
		t.Fatalf("expected forwarded message in self chat, got %+v", selfMsgs)
	}

	// Delete for everyone on Alice -> deletes on Bob too
	if err := svcA.DeleteMessage(bobID, m1.ID, true); err != nil {
		t.Fatalf("DeleteMessage failed: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		msgsB, _ := svcB.GetMessages(aliceID)
		if len(msgsB) > 0 && msgsB[0].IsDeleted {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	msgsB, _ := svcB.GetMessages(aliceID)
	if len(msgsB) == 0 || !msgsB[0].IsDeleted {
		t.Fatalf("expected m1 deleted on Bob, got %+v", msgsB)
	}

	// Mute, Nickname & Self Status
	if err := svcA.SetPeerNickname(bobID, "Bobby"); err != nil {
		t.Fatal(err)
	}
	if err := svcA.ToggleMute(bobID, "dm"); err != nil {
		t.Fatal(err)
	}
	if err := svcA.SetSelfStatus("In Meeting"); err != nil {
		t.Fatal(err)
	}
	items, _ := svcA.GetSidebarItems()
	var sawBob, sawSelf bool
	for _, it := range items {
		if it.ID == bobID {
			sawBob = true
			if it.Name != "Bobby" || !it.Muted {
				t.Fatalf("unexpected bob sidebar item: %+v", it)
			}
		}
		if it.IsSelf {
			sawSelf = true
			if it.StatusText != "In Meeting" {
				t.Fatalf("unexpected self status: %+v", it)
			}
		}
	}
	if !sawBob || !sawSelf {
		t.Fatalf("missing sidebar items: bob=%v self=%v", sawBob, sawSelf)
	}

	// Clear chat
	if err := svcA.ClearChat(bobID); err != nil {
		t.Fatal(err)
	}
	afterClear, _ := svcA.GetMessages(bobID)
	if len(afterClear) != 0 {
		t.Fatalf("expected cleared chat, got %d messages", len(afterClear))
	}
}
