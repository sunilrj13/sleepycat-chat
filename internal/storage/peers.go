package storage

import "database/sql"

// Peer represents a discovered or manually added LAN peer.
type Peer struct {
	PeerID          string `json:"peer_id"`
	DisplayName     string `json:"display_name"`
	CustomName      string `json:"custom_name"`
	StatusText      string `json:"status_text"`
	IP              string `json:"ip"`
	Port            int    `json:"port"`
	Online          bool   `json:"online"`
	Pinned          bool   `json:"pinned"`
	Muted           bool   `json:"muted"`
	LastSeen        int64  `json:"last_seen"`
	CertFingerprint string `json:"cert_fingerprint"`
	UnreadCount     int    `json:"unread_count"`
	LastMessage     string `json:"last_message"`
	LastMessageAt   int64  `json:"last_message_at"`
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// UpsertPeer inserts or updates a peer while preserving pinned status, custom nickname, mute, and fingerprint.
func (d *DB) UpsertPeer(p Peer) error {
	status := p.StatusText
	if status == "" {
		status = "Available"
	}
	_, err := d.sql.Exec(`
		INSERT INTO peers (peer_id, display_name, custom_name, status_text, ip, port, online, pinned, muted, last_seen, cert_fingerprint)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(peer_id) DO UPDATE SET
			display_name = excluded.display_name,
			status_text = CASE WHEN excluded.status_text != '' THEN excluded.status_text ELSE peers.status_text END,
			ip = CASE WHEN excluded.ip != '' THEN excluded.ip ELSE peers.ip END,
			port = CASE WHEN excluded.port > 0 THEN excluded.port ELSE peers.port END,
			online = excluded.online,
			last_seen = CASE WHEN excluded.last_seen > peers.last_seen THEN excluded.last_seen ELSE peers.last_seen END,
			cert_fingerprint = CASE WHEN excluded.cert_fingerprint != '' THEN excluded.cert_fingerprint ELSE peers.cert_fingerprint END
	`, p.PeerID, p.DisplayName, p.CustomName, status, p.IP, p.Port, boolToInt(p.Online), boolToInt(p.Pinned), boolToInt(p.Muted), p.LastSeen, p.CertFingerprint)
	return err
}

// SetPeerOnline updates a peer's online status and last_seen timestamp.
func (d *DB) SetPeerOnline(peerID string, online bool, lastSeen int64) error {
	_, err := d.sql.Exec(`
		UPDATE peers SET online = ?, last_seen = CASE WHEN ? > last_seen THEN ? ELSE last_seen END
		WHERE peer_id = ?
	`, boolToInt(online), lastSeen, lastSeen, peerID)
	return err
}

// MarkAllPeersOffline resets online flags on startup before fresh LAN discovery runs.
func (d *DB) MarkAllPeersOffline() error {
	_, err := d.sql.Exec(`UPDATE peers SET online = 0`)
	return err
}

// SetPeerPinned toggles whether a peer is pinned to the top of the sidebar.
func (d *DB) SetPeerPinned(peerID string, pinned bool) error {
	_, err := d.sql.Exec(`UPDATE peers SET pinned = ? WHERE peer_id = ?`, boolToInt(pinned), peerID)
	return err
}

// SetPeerNickname sets or clears a local custom display nickname for peerID.
func (d *DB) SetPeerNickname(peerID, nickname string) error {
	_, err := d.sql.Exec(`UPDATE peers SET custom_name = ? WHERE peer_id = ?`, nickname, peerID)
	return err
}

// SetPeerMuted toggles mute notifications for peerID.
func (d *DB) SetPeerMuted(peerID string, muted bool) error {
	_, err := d.sql.Exec(`UPDATE peers SET muted = ? WHERE peer_id = ?`, boolToInt(muted), peerID)
	return err
}

// SetPeerFingerprint stores a peer's TOFU TLS certificate fingerprint.
func (d *DB) SetPeerFingerprint(peerID, fp string) error {
	_, err := d.sql.Exec(`UPDATE peers SET cert_fingerprint = ? WHERE peer_id = ?`, fp, peerID)
	return err
}

// DeletePeer removes a peer and its DM conversation history from local storage.
func (d *DB) DeletePeer(peerID string) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`DELETE FROM reactions WHERE message_id IN (SELECT id FROM messages WHERE chat_id = ? AND chat_type = 'dm')`,
		`DELETE FROM messages WHERE chat_id = ? AND chat_type = 'dm'`,
		`DELETE FROM transfers WHERE chat_id = ?`,
		`DELETE FROM outbox WHERE target_peer_id = ? AND group_id = ''`,
		`DELETE FROM group_members WHERE peer_id = ?`,
		`DELETE FROM peers WHERE peer_id = ?`,
	} {
		if _, err := tx.Exec(q, peerID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetPeer retrieves a single peer by peerID.
func (d *DB) GetPeer(peerID string) (Peer, error) {
	var p Peer
	var online, pinned, muted int
	err := d.sql.QueryRow(`
		SELECT peer_id, display_name, custom_name, status_text, ip, port, online, pinned, muted, last_seen, cert_fingerprint
		FROM peers WHERE peer_id = ?
	`, peerID).Scan(&p.PeerID, &p.DisplayName, &p.CustomName, &p.StatusText, &p.IP, &p.Port, &online, &pinned, &muted, &p.LastSeen, &p.CertFingerprint)
	if err != nil {
		return Peer{}, err
	}
	p.Online = online == 1
	p.Pinned = pinned == 1
	p.Muted = muted == 1
	return p, nil
}

// ListPeers returns all known peers (online and offline), pinned first then alphabetical by effective name.
func (d *DB) ListPeers() ([]Peer, error) {
	rows, err := d.sql.Query(`
		SELECT
			p.peer_id, p.display_name, p.custom_name, p.status_text, p.ip, p.port, p.online, p.pinned, p.muted, p.last_seen, p.cert_fingerprint,
			COALESCE((SELECT COUNT(*) FROM messages m WHERE m.chat_id = p.peer_id AND m.chat_type = 'dm' AND m.is_outgoing = 0 AND m.is_read = 0), 0) AS unread_count,
			COALESCE((SELECT CASE WHEN m.is_deleted = 1 THEN 'Message deleted' ELSE m.body END FROM messages m WHERE m.chat_id = p.peer_id AND m.chat_type = 'dm' ORDER BY m.created_at DESC, m.rowid DESC LIMIT 1), '') AS last_message,
			COALESCE((SELECT m.created_at FROM messages m WHERE m.chat_id = p.peer_id AND m.chat_type = 'dm' ORDER BY m.created_at DESC, m.rowid DESC LIMIT 1), 0) AS last_message_at
		FROM peers p
		ORDER BY p.pinned DESC, LOWER(CASE WHEN p.custom_name != '' THEN p.custom_name ELSE p.display_name END) ASC, p.peer_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Peer
	for rows.Next() {
		var p Peer
		var online, pinned, muted int
		var lastMsg sql.NullString
		if err := rows.Scan(
			&p.PeerID, &p.DisplayName, &p.CustomName, &p.StatusText, &p.IP, &p.Port, &online, &pinned, &muted, &p.LastSeen, &p.CertFingerprint,
			&p.UnreadCount, &lastMsg, &p.LastMessageAt,
		); err != nil {
			return nil, err
		}
		p.Online = online == 1
		p.Pinned = pinned == 1
		p.Muted = muted == 1
		p.LastMessage = lastMsg.String
		out = append(out, p)
	}
	return out, rows.Err()
}
