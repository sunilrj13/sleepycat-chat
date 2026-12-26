package protocol

import (
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"net"
	"testing"
)

func TestFrameRoundTripAndMaxLimit(t *testing.T) {
	var buf bytes.Buffer
	payload, _ := json.Marshal(TextPayload{Body: "hello lan"})
	in := Envelope{
		Type:       TypeText,
		ID:         "msg-1",
		FromPeerID: "peer-a",
		ToPeerID:   "peer-b",
		Timestamp:  1700000000,
		Payload:    payload,
	}
	if err := WriteFrame(&buf, in); err != nil {
		t.Fatalf("WriteFrame failed: %v", err)
	}
	out, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("ReadFrame failed: %v", err)
	}
	if out.Type != in.Type || out.ID != in.ID || out.FromPeerID != in.FromPeerID {
		t.Fatalf("envelope mismatch: got %+v want %+v", out, in)
	}

	var badBuf bytes.Buffer
	_ = binary.Write(&badBuf, binary.BigEndian, uint32(MaxFrameBytes+1))
	if _, err := ReadFrame(&badBuf); err == nil {
		t.Fatalf("expected error for oversized frame")
	}
}

func TestTOFUAllowsFirstUseAndRejectsMismatch(t *testing.T) {
	dirA := t.TempDir()
	certA, fpA, err := EnsureIdentityCert(dirA, "peer-a")
	if err != nil || fpA == "" {
		t.Fatalf("EnsureIdentityCert A failed: %v fp=%q", err, fpA)
	}
	certA2, fpA2, err := EnsureIdentityCert(dirA, "peer-a")
	if err != nil || fpA2 != fpA || len(certA2.Certificate) == 0 {
		t.Fatalf("EnsureIdentityCert reload mismatch: %v fp=%q vs %q", err, fpA2, fpA)
	}

	dirB := t.TempDir()
	certB, fpB, err := EnsureIdentityCert(dirB, "peer-b")
	if err != nil || fpB == fpA {
		t.Fatalf("EnsureIdentityCert B failed or collided: %v", err)
	}

	dial := func(serverCert tls.Certificate, expectedFP string, onFirst func(string) error) error {
		ln, err := tls.Listen("tcp", "127.0.0.1:0", ServerTLSConfig(serverCert))
		if err != nil {
			return err
		}
		defer ln.Close()
		done := make(chan error, 1)
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				done <- err
				return
			}
			defer conn.Close()
			_, err = ReadFrame(conn)
			done <- err
		}()
		c, err := tls.Dial("tcp", ln.Addr().String(), ClientTLSConfig(expectedFP, onFirst))
		if err != nil {
			return err
		}
		defer c.Close()
		_ = WriteFrame(c, Envelope{Type: TypeHandshake, ID: "h1"})
		return <-done
	}

	var learnedFP string
	if err := dial(certA, "", func(fp string) error {
		learnedFP = fp
		return nil
	}); err != nil {
		t.Fatalf("first-use TOFU dial failed: %v", err)
	}
	if learnedFP != fpA {
		t.Fatalf("learned fingerprint mismatch: %s != %s", learnedFP, fpA)
	}

	if err := dial(certA, learnedFP, nil); err != nil {
		t.Fatalf("matching TOFU dial failed: %v", err)
	}

	// Spoofed certB claiming to be peer-a with expectedFP=fpA must be rejected
	if err := dial(certB, learnedFP, nil); err == nil {
		t.Fatalf("expected TOFU rejection for mismatched cert fingerprint")
	}
	_ = net.ErrClosed
}
