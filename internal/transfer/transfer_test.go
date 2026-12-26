package transfer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lanmsg/internal/protocol"
)

func TestSafeDestPathBlocksTraversalAndAutoSuffixes(t *testing.T) {
	base := t.TempDir()

	if _, err := SafeDestPath(base, "Alice", "../../startup.bat"); err == nil {
		t.Fatalf("expected traversal path to be rejected")
	}
	if _, err := SafeDestPath(base, "Alice", `C:\Windows\System32\evil.exe`); err == nil {
		t.Fatalf("expected absolute/drive path to be rejected")
	}

	p1, err := SafeDestPath(base, "Alice", "report.pdf")
	if err != nil {
		t.Fatalf("SafeDestPath 1 failed: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p1), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p1, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}

	p2, err := SafeDestPath(base, "Alice", "report.pdf")
	if err != nil {
		t.Fatalf("SafeDestPath 2 failed: %v", err)
	}
	if p2 == p1 || !strings.HasSuffix(p2, "report (1).pdf") {
		t.Fatalf("expected auto-suffixed path, got %q", p2)
	}
}

func TestIsExecutableExt(t *testing.T) {
	for _, f := range []string{"setup.exe", "run.BAT", "script.sh", "install.dmg", "macro.ps1"} {
		if !IsExecutableExt(f) {
			t.Fatalf("expected %s to be flagged executable", f)
		}
	}
	for _, f := range []string{"photo.png", "doc.pdf", "notes.txt"} {
		if IsExecutableExt(f) {
			t.Fatalf("expected %s not to be flagged executable", f)
		}
	}
}

func TestStageAndAutoDownloadFolderRoundTrip(t *testing.T) {
	srcRoot := t.TempDir()
	folder := filepath.Join(srcRoot, "assets")
	if err := os.MkdirAll(filepath.Join(folder, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "readme.txt"), []byte("hello folder"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "sub", "data.bin"), []byte("123456"), 0o644); err != nil {
		t.Fatal(err)
	}

	outboxDir := filepath.Join(t.TempDir(), "outbox")
	stagedPath, isFolder, size, shaHex, err := StagePayload(outboxDir, "tr-folder", folder)
	if err != nil {
		t.Fatalf("StagePayload failed: %v", err)
	}
	if !isFolder || size <= 0 || shaHex == "" {
		t.Fatalf("unexpected StagePayload result: isFolder=%v size=%d sha=%q", isFolder, size, shaHex)
	}
	// Delete original source to verify offline staging resilience.
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}

	dlDir := filepath.Join(t.TempDir(), "downloads")
	var progressCount int
	var lastRecvChatID string
	senderMgr := NewManager(dlDir, outboxDir, 500, func(ProgressEvent) {})
	recvMgr := NewManager(dlDir, outboxDir, 500, func(ev ProgressEvent) {
		progressCount++
		lastRecvChatID = ev.ChatID
	})

	var sess *IncomingSession
	var savedPath string
	send := func(env protocol.Envelope) error {
		switch env.Type {
		case protocol.TypeFileOffer:
			var offer protocol.FileOfferPayload
			_ = json.Unmarshal(env.Payload, &offer)
			var err error
			sess, err = recvMgr.PrepareIncoming(offer, "peer-a", "Alice")
			return err
		case protocol.TypeFileChunk:
			var ch protocol.FileChunkPayload
			_ = json.Unmarshal(env.Payload, &ch)
			return sess.WriteChunk(ch.Seq, ch.Data)
		case protocol.TypeFileDone:
			var err error
			savedPath, err = sess.Finalize()
			return err
		}
		return nil
	}

	offer := protocol.FileOfferPayload{
		TransferID: "tr-folder",
		FileName:   "assets",
		RelPath:    "assets",
		Size:       size,
		IsFolder:   true,
		MimeType:   "application/x-tar",
		SHA256:     shaHex,
	}
	if err := senderMgr.StreamStaged(context.Background(), "chat-1", stagedPath, offer, send, "peer-a", "peer-b"); err != nil {
		t.Fatalf("StreamStaged failed: %v", err)
	}
	if progressCount == 0 || savedPath == "" || lastRecvChatID != "peer-a" {
		t.Fatalf("expected progress with chatID=peer-a and savedPath, got count=%d chat=%q path=%q", progressCount, lastRecvChatID, savedPath)
	}
	gotBytes, err := os.ReadFile(filepath.Join(savedPath, "sub", "data.bin"))
	if err != nil || string(gotBytes) != "123456" {
		t.Fatalf("extracted folder mismatch: %v %q", err, string(gotBytes))
	}
	if err := CleanupStaged(stagedPath); err != nil {
		t.Fatalf("CleanupStaged failed: %v", err)
	}
	if _, err := os.Stat(stagedPath); !os.IsNotExist(err) {
		t.Fatalf("expected staged payload removed")
	}
}

func TestMaxAutoDownloadSizeRejectsOversize(t *testing.T) {
	mgr := NewManager(t.TempDir(), t.TempDir(), 1, nil) // 1 MB limit
	_, err := mgr.PrepareIncoming(protocol.FileOfferPayload{
		TransferID: "tr-big",
		FileName:   "huge.iso",
		RelPath:    "huge.iso",
		Size:       5 * 1024 * 1024,
	}, "peer-a", "Alice")
	if err == nil {
		t.Fatalf("expected oversize auto-download to be rejected")
	}
}
