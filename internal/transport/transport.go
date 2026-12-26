package transport

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"lanmsg/internal/protocol"
	"lanmsg/internal/storage"
)

// Handler receives inbound envelopes and verified peer handshakes.
type Handler interface {
	OnEnvelope(peerID, remoteIP string, env protocol.Envelope)
	OnPeerHandshake(peerID, displayName, ip string, port int, fp string)
}

type pooledConn struct {
	addr    string
	ip      string
	inbound bool
	conn    net.Conn
	mu      sync.Mutex
}

// Node manages direct TLS/TCP connections between LAN peers.
type Node struct {
	myPeerID   string
	listenPort int
	boundPort  int
	cert       tls.Certificate
	db         *storage.DB
	handler    Handler

	mu       sync.Mutex
	myName   string
	bindAddr string
	ln       net.Listener
	pool   map[string]*pooledConn
	active map[net.Conn]struct{} // accepted sockets, closed on service cancellation
}

// NewNode constructs a TLS/TCP transport node.
func NewNode(myPeerID, myName string, listenPort int, cert tls.Certificate, db *storage.DB, handler Handler) *Node {
	return &Node{
		myPeerID:   myPeerID,
		myName:     myName,
		listenPort: listenPort,
		cert:       cert,
		db:         db,
		handler:    handler,
		pool:       make(map[string]*pooledConn),
		active:     make(map[net.Conn]struct{}),
	}
}

// UpdateDisplayName updates the name sent during TCP handshakes.
func (n *Node) UpdateDisplayName(name string) {
	n.mu.Lock()
	n.myName = name
	n.mu.Unlock()
}

// SetListenPort updates the TCP port used by Start (0 selects an ephemeral port).
func (n *Node) SetListenPort(port int) {
	n.mu.Lock()
	n.listenPort = port
	n.mu.Unlock()
}

// SetBindAddr optionally restricts the TCP listener to a specific IP (empty = all interfaces).
func (n *Node) SetBindAddr(ip string) {
	n.mu.Lock()
	n.bindAddr = ip
	n.mu.Unlock()
}

// Start begins listening for incoming TLS peer connections and returns the bound TCP port.
func (n *Node) Start(ctx context.Context) (int, error) {
	n.mu.Lock()
	bindAddr := n.bindAddr
	listenPort := n.listenPort
	n.mu.Unlock()
	addr := fmt.Sprintf("%s:%d", bindAddr, listenPort)
	ln, err := tls.Listen("tcp", addr, protocol.ServerTLSConfig(n.cert))
	if err != nil {
		return 0, err
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return 0, errors.New("listener is not TCP")
	}
	n.mu.Lock()
	n.ln = ln
	n.boundPort = tcpAddr.Port
	n.mu.Unlock()

	go n.acceptLoop(ctx, ln)
	go func() {
		<-ctx.Done()
		_ = ln.Close()
		n.ClosePool()
		n.closeActive()
	}()
	return tcpAddr.Port, nil
}

// ClosePool closes all cached outbound peer connections.
func (n *Node) ClosePool() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for k, pc := range n.pool {
		_ = pc.conn.Close()
		delete(n.pool, k)
	}
}

func (n *Node) acceptLoop(ctx context.Context, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		n.mu.Lock()
		n.active[conn] = struct{}{}
		n.mu.Unlock()
		if ctx.Err() != nil {
			_ = conn.Close()
			n.untrackIncoming(conn)
			return
		}
		go n.handleIncoming(ctx, conn)
	}
}

func (n *Node) untrackIncoming(conn net.Conn) {
	n.mu.Lock()
	delete(n.active, conn)
	n.mu.Unlock()
}

func (n *Node) closeActive() {
	n.mu.Lock()
	for conn := range n.active {
		_ = conn.Close()
		delete(n.active, conn)
	}
	n.mu.Unlock()
}

func (n *Node) handleIncoming(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	defer n.untrackIncoming(conn)
	// Bound TLS + first-handshake time so idle or partial clients cannot pin
	// goroutines indefinitely before authentication completes.
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	remoteIP, _, _ := net.SplitHostPort(conn.RemoteAddr().String())

	firstEnv, err := protocol.ReadFrame(conn)
	if err != nil {
		return
	}
	if firstEnv.Type != protocol.TypeHandshake {
		return
	}
	var clientHS protocol.HandshakePayload
	if err := json.Unmarshal(firstEnv.Payload, &clientHS); err != nil || clientHS.PeerID == "" {
		return
	}

	n.mu.Lock()
	name := n.myName
	port := n.boundPort
	n.mu.Unlock()

	hsBytes, _ := json.Marshal(protocol.HandshakePayload{
		PeerID:      n.myPeerID,
		DisplayName: name,
		ListenPort:  port,
	})
	if err := protocol.WriteFrame(conn, protocol.Envelope{
		Type:       protocol.TypeHandshake,
		ID:         "hs-ack",
		FromPeerID: n.myPeerID,
		ToPeerID:   clientHS.PeerID,
		Timestamp:  time.Now().Unix(),
		Payload:    hsBytes,
	}); err != nil {
		return
	}
	// Authenticated connections are long-lived; remove the handshake deadline.
	_ = conn.SetDeadline(time.Time{})

	// Register this inbound connection in the pool so replies can reuse it
	// even if the peer's listening port is unreachable (firewall or same-PC test).
	inAddr := net.JoinHostPort(remoteIP, fmt.Sprintf("%d", clientHS.ListenPort))
	inPC := &pooledConn{addr: inAddr, ip: remoteIP, inbound: true, conn: conn}
	n.mu.Lock()
	if n.pool[clientHS.PeerID] == nil {
		n.pool[clientHS.PeerID] = inPC
	}
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		if n.pool[clientHS.PeerID] == inPC {
			delete(n.pool, clientHS.PeerID)
		}
		n.mu.Unlock()
	}()

	if n.handler != nil {
		n.handler.OnPeerHandshake(clientHS.PeerID, clientHS.DisplayName, remoteIP, clientHS.ListenPort, "")
	}

	n.readLoop(ctx, clientHS.PeerID, remoteIP, conn)
}

func (n *Node) readLoop(ctx context.Context, peerID, remoteIP string, conn net.Conn) {
	for {
		if ctx.Err() != nil {
			return
		}
		env, err := protocol.ReadFrame(conn)
		if err != nil {
			return
		}
		if env.FromPeerID == "" {
			env.FromPeerID = peerID
		}
		if n.handler != nil {
			n.handler.OnEnvelope(peerID, remoteIP, env)
		}
	}
}

// DialManualIP connects directly to ip:port, performs TLS+handshake, verifies/learns TOFU fingerprint, and upserts the peer.
func (n *Node) DialManualIP(ctx context.Context, ip string, port int) (storage.Peer, error) {
	if port <= 0 {
		port = 24261
	}
	addr := net.JoinHostPort(ip, fmt.Sprintf("%d", port))
	var learnedFP string
	tlsCfg := protocol.ClientTLSConfig("", func(fp string) error {
		learnedFP = fp
		return nil
	})
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return storage.Peer{}, err
	}
	tlsConn := tls.Client(rawConn, tlsCfg)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = tlsConn.Close()
		return storage.Peer{}, err
	}
	defer tlsConn.Close()

	srvHS, err := n.exchangeClientHandshake(tlsConn)
	if err != nil {
		return storage.Peer{}, err
	}

	if existing, err := n.db.GetPeer(srvHS.PeerID); err == nil && existing.CertFingerprint != "" && existing.CertFingerprint != learnedFP {
		return storage.Peer{}, fmt.Errorf("TOFU fingerprint mismatch for peer %s", srvHS.PeerID)
	}

	listenPort := srvHS.ListenPort
	if listenPort <= 0 {
		listenPort = port
	}
	peer := storage.Peer{
		PeerID:          srvHS.PeerID,
		DisplayName:     srvHS.DisplayName,
		IP:              ip,
		Port:            listenPort,
		Online:          true,
		LastSeen:        time.Now().Unix(),
		CertFingerprint: learnedFP,
	}
	if err := n.db.UpsertPeer(peer); err != nil {
		return storage.Peer{}, err
	}
	return n.db.GetPeer(srvHS.PeerID)
}

func (n *Node) exchangeClientHandshake(conn net.Conn) (protocol.HandshakePayload, error) {
	n.mu.Lock()
	name := n.myName
	port := n.boundPort
	n.mu.Unlock()

	hsBytes, _ := json.Marshal(protocol.HandshakePayload{
		PeerID:      n.myPeerID,
		DisplayName: name,
		ListenPort:  port,
	})
	if err := protocol.WriteFrame(conn, protocol.Envelope{
		Type:       protocol.TypeHandshake,
		ID:         "hs",
		FromPeerID: n.myPeerID,
		Timestamp:  time.Now().Unix(),
		Payload:    hsBytes,
	}); err != nil {
		return protocol.HandshakePayload{}, err
	}
	ack, err := protocol.ReadFrame(conn)
	if err != nil {
		return protocol.HandshakePayload{}, err
	}
	if ack.Type != protocol.TypeHandshake {
		return protocol.HandshakePayload{}, fmt.Errorf("expected handshake ack, got %q", ack.Type)
	}
	var srvHS protocol.HandshakePayload
	if err := json.Unmarshal(ack.Payload, &srvHS); err != nil {
		return protocol.HandshakePayload{}, err
	}
	return srvHS, nil
}

func (n *Node) dialVerified(ctx context.Context, targetIP string, targetPort int, targetPeerID string) (*pooledConn, error) {
	addr := net.JoinHostPort(targetIP, fmt.Sprintf("%d", targetPort))
	var expectedFP string
	if p, err := n.db.GetPeer(targetPeerID); err == nil {
		expectedFP = p.CertFingerprint
	}

	var learnedFP string
	tlsCfg := protocol.ClientTLSConfig(expectedFP, func(fp string) error {
		learnedFP = fp
		return nil
	})
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	tlsConn := tls.Client(rawConn, tlsCfg)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = tlsConn.Close()
		return nil, err
	}

	srvHS, err := n.exchangeClientHandshake(tlsConn)
	if err != nil {
		_ = tlsConn.Close()
		return nil, err
	}
	if targetPeerID != "" && srvHS.PeerID != targetPeerID {
		_ = tlsConn.Close()
		return nil, fmt.Errorf("peer_id mismatch at %s: got %s want %s", addr, srvHS.PeerID, targetPeerID)
	}
	if expectedFP == "" && learnedFP != "" {
		_ = n.db.SetPeerFingerprint(targetPeerID, learnedFP)
	}
	return &pooledConn{addr: addr, ip: targetIP, conn: tlsConn}, nil
}

// Send transmits an Envelope to targetPeerID over a pooled TOFU-verified TLS connection.
func (n *Node) Send(ctx context.Context, targetIP string, targetPort int, targetPeerID string, env protocol.Envelope) error {
	addr := net.JoinHostPort(targetIP, fmt.Sprintf("%d", targetPort))

	n.mu.Lock()
	pc := n.pool[targetPeerID]
	if pc != nil && pc.addr != addr && !(pc.inbound && pc.ip == targetIP) {
		_ = pc.conn.Close()
		delete(n.pool, targetPeerID)
		pc = nil
	}
	n.mu.Unlock()

	if pc != nil {
		pc.mu.Lock()
		err := protocol.WriteFrame(pc.conn, env)
		pc.mu.Unlock()
		if err == nil {
			return nil
		}
		n.mu.Lock()
		if n.pool[targetPeerID] == pc {
			_ = pc.conn.Close()
			delete(n.pool, targetPeerID)
		}
		n.mu.Unlock()
	}

	newPC, err := n.dialVerified(ctx, targetIP, targetPort, targetPeerID)
	if err != nil {
		return err
	}
	newPC.mu.Lock()
	err = protocol.WriteFrame(newPC.conn, env)
	newPC.mu.Unlock()
	if err != nil {
		_ = newPC.conn.Close()
		return err
	}

	n.mu.Lock()
	if old := n.pool[targetPeerID]; old != nil {
		_ = old.conn.Close()
	}
	n.pool[targetPeerID] = newPC
	n.mu.Unlock()

	// Read replies written back by the peer over this outbound connection.
	go func() {
		n.readLoop(context.Background(), targetPeerID, targetIP, newPC.conn)
		n.mu.Lock()
		if n.pool[targetPeerID] == newPC {
			_ = newPC.conn.Close()
			delete(n.pool, targetPeerID)
		}
		n.mu.Unlock()
	}()
	return nil
}
