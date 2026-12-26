package transfer

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"lanmsg/internal/protocol"
)

const (
	chunkSize            = 64 * 1024
	progressEmitInterval = 100 * time.Millisecond
)

// ProgressEvent reports live file/folder transfer progress to the UI.
type ProgressEvent struct {
	TransferID  string `json:"transfer_id"`
	ChatID      string `json:"chat_id"`
	FileName    string `json:"file_name"`
	BytesDone   int64  `json:"bytes_done"`
	TotalBytes  int64  `json:"total_bytes"`
	Status      string `json:"status"` // "queued", "sending", "receiving", "done", "failed", "canceled"
	SavedPath   string `json:"saved_path"`
	WarningExec bool   `json:"warning_exec"`
}

// Manager coordinates incoming auto-downloads and outgoing chunked transfers.
type Manager struct {
	mu          sync.Mutex
	downloadDir string
	outboxDir   string
	maxAutoMB   int
	onProgress  func(ProgressEvent)
	cancels     map[string]context.CancelFunc
	incoming    map[string]*IncomingSession
}

// NewManager creates a transfer manager.
func NewManager(downloadDir, outboxDir string, maxAutoMB int, onProgress func(ProgressEvent)) *Manager {
	return &Manager{
		downloadDir: downloadDir,
		outboxDir:   outboxDir,
		maxAutoMB:   maxAutoMB,
		onProgress:  onProgress,
		cancels:     make(map[string]context.CancelFunc),
		incoming:    make(map[string]*IncomingSession),
	}
}

// UpdateConfig updates download directory and max auto-download cap dynamically.
func (m *Manager) UpdateConfig(downloadDir string, maxAutoMB int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(downloadDir) != "" {
		m.downloadDir = downloadDir
	}
	m.maxAutoMB = maxAutoMB
}

func (m *Manager) emit(ev ProgressEvent) {
	if m.onProgress != nil {
		m.onProgress(ev)
	}
}

// IncomingSession tracks an active auto-downloading incoming transfer.
type IncomingSession struct {
	mgr        *Manager
	offer      protocol.FileOfferPayload
	senderName string
	chatID     string
	tempPath   string
	file       *os.File
	hash       hash.Hash
	written    int64
	lastEmit   time.Time
	mu         sync.Mutex
	closed     bool
}

// PrepareIncoming validates offer size and path safety and opens a staging temp file for auto-download.
func (m *Manager) PrepareIncoming(offer protocol.FileOfferPayload, senderPeerID, senderName string) (*IncomingSession, error) {
	m.mu.Lock()
	dlDir := m.downloadDir
	maxMB := m.maxAutoMB
	m.mu.Unlock()

	if maxMB > 0 && offer.Size > int64(maxMB)*1024*1024 {
		return nil, fmt.Errorf("file size %d exceeds max auto-download limit (%d MB)", offer.Size, maxMB)
	}
	if _, err := SanitizeRelPath(offer.FileName); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return nil, err
	}
	tmpPath := filepath.Join(dlDir, ".lanmsg_part_"+offer.TransferID)
	f, err := os.Create(tmpPath)
	if err != nil {
		return nil, err
	}
	chatID := offer.GroupID
	if chatID == "" {
		chatID = senderPeerID
	}
	sess := &IncomingSession{
		mgr:        m,
		offer:      offer,
		senderName: senderName,
		chatID:     chatID,
		tempPath:   tmpPath,
		file:       f,
		hash:       sha256.New(),
	}
	m.mu.Lock()
	m.incoming[offer.TransferID] = sess
	m.mu.Unlock()

	m.emit(ProgressEvent{
		TransferID:  offer.TransferID,
		ChatID:      chatID,
		FileName:    offer.FileName,
		BytesDone:   0,
		TotalBytes:  offer.Size,
		Status:      "receiving",
		WarningExec: IsExecutableExt(offer.FileName),
	})
	return sess, nil
}

// GetIncoming returns an active incoming session by transfer ID.
func (m *Manager) GetIncoming(transferID string) *IncomingSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.incoming[transferID]
}

// WriteChunk appends chunk data to the incoming temp file and updates progress.
func (s *IncomingSession) WriteChunk(_ uint64, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("incoming transfer closed")
	}
	if _, err := s.file.Write(data); err != nil {
		return err
	}
	_, _ = s.hash.Write(data)
	s.written += int64(len(data))
	now := time.Now()
	if s.written >= s.offer.Size || now.Sub(s.lastEmit) >= progressEmitInterval {
		s.lastEmit = now
		s.mgr.emit(ProgressEvent{
			TransferID:  s.offer.TransferID,
			ChatID:      s.chatID,
			FileName:    s.offer.FileName,
			BytesDone:   s.written,
			TotalBytes:  s.offer.Size,
			Status:      "receiving",
			WarningExec: IsExecutableExt(s.offer.FileName),
		})
	}
	return nil
}

// Finalize verifies checksum and moves or extracts the downloaded payload to its safe destination.
func (s *IncomingSession) Finalize() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", errors.New("incoming transfer already closed")
	}
	s.closed = true
	_ = s.file.Close()

	s.mgr.mu.Lock()
	delete(s.mgr.incoming, s.offer.TransferID)
	dlDir := s.mgr.downloadDir
	m := s.mgr
	m.mu.Unlock()

	defer func() { _ = os.Remove(s.tempPath) }()

	gotSHA := hex.EncodeToString(s.hash.Sum(nil))
	if s.offer.SHA256 != "" && !strings.EqualFold(gotSHA, s.offer.SHA256) {
		m.emit(ProgressEvent{TransferID: s.offer.TransferID, ChatID: s.chatID, FileName: s.offer.FileName, Status: "failed"})
		return "", fmt.Errorf("sha256 mismatch: got %s want %s", gotSHA, s.offer.SHA256)
	}

	destPath, err := SafeDestPath(dlDir, s.senderName, s.offer.FileName)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "", err
	}

	if !s.offer.IsFolder {
		if err := os.Rename(s.tempPath, destPath); err != nil {
			if cErr := copyFile(s.tempPath, destPath); cErr != nil {
				return "", cErr
			}
		}
	} else {
		if err := extractTarSafe(s.tempPath, destPath); err != nil {
			return "", err
		}
	}

	m.emit(ProgressEvent{
		TransferID:  s.offer.TransferID,
		ChatID:      s.chatID,
		FileName:    s.offer.FileName,
		BytesDone:   s.written,
		TotalBytes:  s.offer.Size,
		Status:      "done",
		SavedPath:   destPath,
		WarningExec: IsExecutableExt(s.offer.FileName),
	})
	return destPath, nil
}

// Abort cancels and cleans up an incoming session.
func (s *IncomingSession) Abort() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	_ = s.file.Close()
	_ = os.Remove(s.tempPath)
	s.mgr.mu.Lock()
	delete(s.mgr.incoming, s.offer.TransferID)
	s.mgr.mu.Unlock()
	s.mgr.emit(ProgressEvent{TransferID: s.offer.TransferID, ChatID: s.chatID, FileName: s.offer.FileName, Status: "canceled"})
}

// Cancel aborts an active incoming or outgoing transfer.
func (m *Manager) Cancel(transferID string) {
	m.mu.Lock()
	cancel, hasOut := m.cancels[transferID]
	in := m.incoming[transferID]
	m.mu.Unlock()
	if hasOut {
		cancel()
	}
	if in != nil {
		in.Abort()
	}
}

// StreamStaged streams a staged file or tar archive as offer -> chunks -> done frames.
func (m *Manager) StreamStaged(ctx context.Context, chatID, stagedPath string, offer protocol.FileOfferPayload, send func(protocol.Envelope) error, myPeerID, toPeerID string) error {
	ctx, cancel := context.WithCancel(ctx)
	m.mu.Lock()
	m.cancels[offer.TransferID] = cancel
	m.mu.Unlock()
	defer func() {
		cancel()
		m.mu.Lock()
		delete(m.cancels, offer.TransferID)
		m.mu.Unlock()
	}()

	offerBytes, _ := json.Marshal(offer)
	if err := send(protocol.Envelope{
		Type:       protocol.TypeFileOffer,
		ID:         offer.TransferID + "-offer",
		FromPeerID: myPeerID,
		ToPeerID:   toPeerID,
		GroupID:    offer.GroupID,
		Payload:    offerBytes,
	}); err != nil {
		return err
	}

	f, err := os.Open(stagedPath)
	if err != nil {
		return err
	}
	defer f.Close()

	buf := make([]byte, chunkSize)
	var seq uint64
	var sent int64
	var lastEmit time.Time
	for {
		if ctx.Err() != nil {
			cb, _ := json.Marshal(protocol.FileCancelPayload{TransferID: offer.TransferID})
			_ = send(protocol.Envelope{Type: protocol.TypeFileCancel, ID: offer.TransferID + "-cancel", FromPeerID: myPeerID, ToPeerID: toPeerID, Payload: cb})
			m.emit(ProgressEvent{TransferID: offer.TransferID, ChatID: chatID, FileName: offer.FileName, Status: "canceled"})
			return ctx.Err()
		}
		n, rErr := f.Read(buf)
		if n > 0 {
			cb, _ := json.Marshal(protocol.FileChunkPayload{TransferID: offer.TransferID, Seq: seq, Data: buf[:n]})
			if err := send(protocol.Envelope{
				Type:       protocol.TypeFileChunk,
				ID:         fmt.Sprintf("%s-c-%d", offer.TransferID, seq),
				FromPeerID: myPeerID,
				ToPeerID:   toPeerID,
				GroupID:    offer.GroupID,
				Payload:    cb,
			}); err != nil {
				return err
			}
			seq++
			sent += int64(n)
			now := time.Now()
			if sent >= offer.Size || now.Sub(lastEmit) >= progressEmitInterval {
				lastEmit = now
				m.emit(ProgressEvent{
					TransferID: offer.TransferID,
					ChatID:     chatID,
					FileName:   offer.FileName,
					BytesDone:  sent,
					TotalBytes: offer.Size,
					Status:     "sending",
				})
			}
		}
		if errors.Is(rErr, io.EOF) {
			break
		}
		if rErr != nil {
			return rErr
		}
	}

	db, _ := json.Marshal(protocol.FileDonePayload{TransferID: offer.TransferID, OK: true})
	if err := send(protocol.Envelope{
		Type:       protocol.TypeFileDone,
		ID:         offer.TransferID + "-done",
		FromPeerID: myPeerID,
		ToPeerID:   toPeerID,
		GroupID:    offer.GroupID,
		Payload:    db,
	}); err != nil {
		return err
	}
	m.emit(ProgressEvent{
		TransferID: offer.TransferID,
		ChatID:     chatID,
		FileName:   offer.FileName,
		BytesDone:  sent,
		TotalBytes: offer.Size,
		Status:     "done",
	})
	return nil
}

func extractTarSafe(tarPath, destDir string) error {
	f, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	absRoot, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := SanitizeRelPath(hdr.Name)
		if err != nil {
			return err
		}
		target := filepath.Join(absRoot, filepath.FromSlash(rel))
		absTarget, err := filepath.Abs(target)
		if err != nil {
			return err
		}
		relCheck, err := filepath.Rel(absRoot, absTarget)
		if err != nil || strings.HasPrefix(relCheck, "..") {
			return fmt.Errorf("tar entry escapes root: %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(absTarget, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(absTarget), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(absTarget, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				_ = out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		}
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
