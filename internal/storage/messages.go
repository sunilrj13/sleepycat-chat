package storage

import "database/sql"

// Message represents a persisted chat message (1-on-1 or group).
type Message struct {
	ID           string `json:"id"`
	ChatID       string `json:"chat_id"`
	ChatType     string `json:"chat_type"` // "dm" or "group"
	SenderID     string `json:"sender_id"`
	Body         string `json:"body"`
	ReplyToID    string `json:"reply_to_id"`
	ReplyPreview string `json:"reply_preview"`
	Status       string `json:"status"` // "queued", "sent", "delivered", "read"
	TransferID   string `json:"transfer_id"`
	IsOutgoing   bool   `json:"is_outgoing"`
	IsRead       bool   `json:"is_read"`
	IsDeleted    bool   `json:"is_deleted"`
	IsEdited     bool   `json:"is_edited"`
	CreatedAt    int64  `json:"created_at"`
}

// Reaction represents one peer's emoji reaction on a message.
type Reaction struct {
	MessageID string `json:"message_id"`
	PeerID    string `json:"peer_id"`
	Emoji     string `json:"emoji"`
}

// OutboxItem represents a queued message or staged file awaiting an offline peer.
type OutboxItem struct {
	ID           int64  `json:"id"`
	TargetPeerID string `json:"target_peer_id"`
	GroupID      string `json:"group_id"`
	MsgType      string `json:"msg_type"`
	PayloadJSON  string `json:"payload_json"`
	StagedPath   string `json:"staged_path"`
	TransferID   string `json:"transfer_id"`
	CreatedAt    int64  `json:"created_at"`
	Attempts     int    `json:"attempts"`
}

// TransferRecord persists metadata for sent or auto-downloaded files/folders.
type TransferRecord struct {
	TransferID  string `json:"transfer_id"`
	ChatID      string `json:"chat_id"`
	FileName    string `json:"file_name"`
	Size        int64  `json:"size"`
	IsFolder    bool   `json:"is_folder"`
	MimeType    string `json:"mime_type"`
	SHA256      string `json:"sha256"`
	LocalPath   string `json:"local_path"`
	Status      string `json:"status"`
	IsOutgoing  bool   `json:"is_outgoing"`
	WarningExec bool   `json:"warning_exec"`
	CreatedAt   int64  `json:"created_at"`
}

// SaveMessage inserts or updates a message record.
func (d *DB) SaveMessage(m Message) error {
	_, err := d.sql.Exec(`
		INSERT INTO messages (id, chat_id, chat_type, sender_id, body, reply_to_id, reply_preview, status, transfer_id, is_outgoing, is_read, is_deleted, is_edited, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			status = excluded.status,
			body = CASE WHEN excluded.body != '' THEN excluded.body ELSE messages.body END
	`, m.ID, m.ChatID, m.ChatType, m.SenderID, m.Body, m.ReplyToID, m.ReplyPreview, m.Status, m.TransferID, boolToInt(m.IsOutgoing), boolToInt(m.IsRead), boolToInt(m.IsDeleted), boolToInt(m.IsEdited), m.CreatedAt)
	return err
}

// GetMessage retrieves a single message by ID.
func (d *DB) GetMessage(id string) (Message, error) {
	var m Message
	var isOut, isRead, isDel, isEdited int
	err := d.sql.QueryRow(`
		SELECT id, chat_id, chat_type, sender_id, body, reply_to_id, reply_preview, status, transfer_id, is_outgoing, is_read, is_deleted, is_edited, created_at
		FROM messages WHERE id = ?
	`, id).Scan(&m.ID, &m.ChatID, &m.ChatType, &m.SenderID, &m.Body, &m.ReplyToID, &m.ReplyPreview, &m.Status, &m.TransferID, &isOut, &isRead, &isDel, &isEdited, &m.CreatedAt)
	if err != nil {
		return Message{}, err
	}
	m.IsOutgoing = isOut == 1
	m.IsRead = isRead == 1
	m.IsDeleted = isDel == 1
	m.IsEdited = isEdited == 1
	return m, nil
}

// UpdateMessageStatus updates delivery/read state on an outgoing message.
func (d *DB) UpdateMessageStatus(id, status string) error {
	_, err := d.sql.Exec(`UPDATE messages SET status = ? WHERE id = ?`, status, id)
	return err
}

// MarkChatRead marks incoming unread messages in chatID as read and returns their IDs.
func (d *DB) MarkChatRead(chatID string) ([]string, error) {
	rows, err := d.sql.Query(`
		SELECT id FROM messages
		WHERE chat_id = ? AND is_outgoing = 0 AND is_read = 0
		ORDER BY created_at ASC
	`, chatID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	if len(ids) == 0 {
		return nil, nil
	}
	if _, err := d.sql.Exec(`UPDATE messages SET is_read = 1 WHERE chat_id = ? AND is_outgoing = 0 AND is_read = 0`, chatID); err != nil {
		return nil, err
	}
	return ids, nil
}

// ListMessages returns messages for chatID ordered chronologically.
func (d *DB) ListMessages(chatID string, limit, offset int) ([]Message, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := d.sql.Query(`
		SELECT id, chat_id, chat_type, sender_id, body, reply_to_id, reply_preview, status, transfer_id, is_outgoing, is_read, is_deleted, is_edited, created_at
		FROM (
			SELECT id, chat_id, chat_type, sender_id, body, reply_to_id, reply_preview, status, transfer_id, is_outgoing, is_read, is_deleted, is_edited, created_at, rowid
			FROM messages
			WHERE chat_id = ?
			ORDER BY created_at DESC, rowid DESC
			LIMIT ? OFFSET ?
		) sub
		ORDER BY created_at ASC, rowid ASC
	`, chatID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Message
	for rows.Next() {
		var m Message
		var isOut, isRead, isDel, isEdited int
		if err := rows.Scan(&m.ID, &m.ChatID, &m.ChatType, &m.SenderID, &m.Body, &m.ReplyToID, &m.ReplyPreview, &m.Status, &m.TransferID, &isOut, &isRead, &isDel, &isEdited, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.IsOutgoing = isOut == 1
		m.IsRead = isRead == 1
		m.IsDeleted = isDel == 1
		m.IsEdited = isEdited == 1
		out = append(out, m)
	}
	return out, rows.Err()
}

// MarkMessageDeleted marks a message as deleted and clears its body text.
func (d *DB) MarkMessageDeleted(id string) error {
	_, err := d.sql.Exec(`UPDATE messages SET is_deleted = 1, body = '', reply_preview = '' WHERE id = ?`, id)
	return err
}

// EditMessageBody updates the text of an existing non-deleted message and marks it edited.
func (d *DB) EditMessageBody(id, body string) error {
	_, err := d.sql.Exec(`UPDATE messages SET body = ?, is_edited = 1 WHERE id = ? AND is_deleted = 0`, body, id)
	return err
}

// SetReaction toggles a reaction emoji for (messageID, peerID): removes if same emoji already set, else upserts.
func (d *DB) SetReaction(messageID, peerID, emoji string) error {
	var existing string
	err := d.sql.QueryRow(`SELECT emoji FROM reactions WHERE message_id = ? AND peer_id = ?`, messageID, peerID).Scan(&existing)
	if err == nil && existing == emoji {
		_, err = d.sql.Exec(`DELETE FROM reactions WHERE message_id = ? AND peer_id = ?`, messageID, peerID)
		return err
	}
	if emoji == "" {
		_, err = d.sql.Exec(`DELETE FROM reactions WHERE message_id = ? AND peer_id = ?`, messageID, peerID)
		return err
	}
	_, err = d.sql.Exec(`
		INSERT INTO reactions (message_id, peer_id, emoji) VALUES (?, ?, ?)
		ON CONFLICT(message_id, peer_id) DO UPDATE SET emoji = excluded.emoji
	`, messageID, peerID, emoji)
	return err
}

// SetReactionExplicit sets or deletes a reaction without toggling (used for incoming remote reaction sync).
func (d *DB) SetReactionExplicit(messageID, peerID, emoji string, remove bool) error {
	if remove || emoji == "" {
		_, err := d.sql.Exec(`DELETE FROM reactions WHERE message_id = ? AND peer_id = ?`, messageID, peerID)
		return err
	}
	_, err := d.sql.Exec(`
		INSERT INTO reactions (message_id, peer_id, emoji) VALUES (?, ?, ?)
		ON CONFLICT(message_id, peer_id) DO UPDATE SET emoji = excluded.emoji
	`, messageID, peerID, emoji)
	return err
}

// ListReactionsForChat returns reactions grouped by message_id for chatID.
func (d *DB) ListReactionsForChat(chatID string) (map[string][]Reaction, error) {
	rows, err := d.sql.Query(`
		SELECT r.message_id, r.peer_id, r.emoji
		FROM reactions r
		INNER JOIN messages m ON m.id = r.message_id
		WHERE m.chat_id = ?
	`, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]Reaction)
	for rows.Next() {
		var r Reaction
		if err := rows.Scan(&r.MessageID, &r.PeerID, &r.Emoji); err != nil {
			return nil, err
		}
		out[r.MessageID] = append(out[r.MessageID], r)
	}
	return out, rows.Err()
}

// SearchMessages searches message text across all chats (if chatID == "") or within chatID.
func (d *DB) SearchMessages(query, chatID string) ([]Message, error) {
	pattern := "%" + query + "%"
	var rows *sql.Rows
	var err error
	if chatID != "" {
		rows, err = d.sql.Query(`
			SELECT id, chat_id, chat_type, sender_id, body, reply_to_id, reply_preview, status, transfer_id, is_outgoing, is_read, is_deleted, is_edited, created_at
			FROM messages
			WHERE chat_id = ? AND is_deleted = 0 AND body LIKE ?
			ORDER BY created_at DESC LIMIT 100
		`, chatID, pattern)
	} else {
		rows, err = d.sql.Query(`
			SELECT id, chat_id, chat_type, sender_id, body, reply_to_id, reply_preview, status, transfer_id, is_outgoing, is_read, is_deleted, is_edited, created_at
			FROM messages
			WHERE is_deleted = 0 AND body LIKE ?
			ORDER BY created_at DESC LIMIT 100
		`, pattern)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var isOut, isRead, isDel, isEdited int
		if err := rows.Scan(&m.ID, &m.ChatID, &m.ChatType, &m.SenderID, &m.Body, &m.ReplyToID, &m.ReplyPreview, &m.Status, &m.TransferID, &isOut, &isRead, &isDel, &isEdited, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.IsOutgoing = isOut == 1
		m.IsRead = isRead == 1
		m.IsDeleted = isDel == 1
		m.IsEdited = isEdited == 1
		out = append(out, m)
	}
	return out, rows.Err()
}

// ClearChat deletes all messages and transfer records for chatID.
func (d *DB) ClearChat(chatID string) error {
	if _, err := d.sql.Exec(`DELETE FROM reactions WHERE message_id IN (SELECT id FROM messages WHERE chat_id = ?)`, chatID); err != nil {
		return err
	}
	if _, err := d.sql.Exec(`DELETE FROM messages WHERE chat_id = ?`, chatID); err != nil {
		return err
	}
	_, err := d.sql.Exec(`DELETE FROM transfers WHERE chat_id = ?`, chatID)
	return err
}

// EnqueueOutbox stores a message or transfer offer for an offline peer.
func (d *DB) EnqueueOutbox(item OutboxItem) error {
	_, err := d.sql.Exec(`
		INSERT INTO outbox (target_peer_id, group_id, msg_type, payload_json, staged_path, transfer_id, created_at, attempts)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, item.TargetPeerID, item.GroupID, item.MsgType, item.PayloadJSON, item.StagedPath, item.TransferID, item.CreatedAt, item.Attempts)
	return err
}

// ListOutboxForPeer returns queued outbox items for targetPeerID in FIFO order.
func (d *DB) ListOutboxForPeer(peerID string) ([]OutboxItem, error) {
	rows, err := d.sql.Query(`
		SELECT id, target_peer_id, group_id, msg_type, payload_json, staged_path, transfer_id, created_at, attempts
		FROM outbox WHERE target_peer_id = ? ORDER BY id ASC
	`, peerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []OutboxItem
	for rows.Next() {
		var it OutboxItem
		if err := rows.Scan(&it.ID, &it.TargetPeerID, &it.GroupID, &it.MsgType, &it.PayloadJSON, &it.StagedPath, &it.TransferID, &it.CreatedAt, &it.Attempts); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// DeleteOutbox removes a delivered or canceled outbox item by ID.
func (d *DB) DeleteOutbox(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM outbox WHERE id = ?`, id)
	return err
}

// DeleteOutboxByTransfer removes any queued outbox entries referencing transferID.
func (d *DB) DeleteOutboxByTransfer(transferID string) error {
	_, err := d.sql.Exec(`DELETE FROM outbox WHERE transfer_id = ?`, transferID)
	return err
}

// CountOutboxByStagedPath counts remaining outbox entries referencing stagedPath.
func (d *DB) CountOutboxByStagedPath(stagedPath string) (int, error) {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM outbox WHERE staged_path = ?`, stagedPath).Scan(&n)
	return n, err
}

// SaveTransferRecord inserts or updates a file transfer metadata record.
func (d *DB) SaveTransferRecord(t TransferRecord) error {
	_, err := d.sql.Exec(`
		INSERT INTO transfers (transfer_id, chat_id, file_name, size, is_folder, mime_type, sha256, local_path, status, is_outgoing, warning_exec, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(transfer_id) DO UPDATE SET
			local_path = CASE WHEN excluded.local_path != '' THEN excluded.local_path ELSE transfers.local_path END,
			status = excluded.status,
			sha256 = CASE WHEN excluded.sha256 != '' THEN excluded.sha256 ELSE transfers.sha256 END,
			warning_exec = excluded.warning_exec
	`, t.TransferID, t.ChatID, t.FileName, t.Size, boolToInt(t.IsFolder), t.MimeType, t.SHA256, t.LocalPath, t.Status, boolToInt(t.IsOutgoing), boolToInt(t.WarningExec), t.CreatedAt)
	return err
}

// GetTransferRecord fetches a transfer record by ID.
func (d *DB) GetTransferRecord(id string) (TransferRecord, error) {
	var t TransferRecord
	var isFolder, isOut, warn int
	err := d.sql.QueryRow(`
		SELECT transfer_id, chat_id, file_name, size, is_folder, mime_type, sha256, local_path, status, is_outgoing, warning_exec, created_at
		FROM transfers WHERE transfer_id = ?
	`, id).Scan(&t.TransferID, &t.ChatID, &t.FileName, &t.Size, &isFolder, &t.MimeType, &t.SHA256, &t.LocalPath, &t.Status, &isOut, &warn, &t.CreatedAt)
	if err != nil {
		return TransferRecord{}, err
	}
	t.IsFolder = isFolder == 1
	t.IsOutgoing = isOut == 1
	t.WarningExec = warn == 1
	return t, nil
}

// ListTransfersForChat returns transfer records for chatID keyed by transfer_id.
func (d *DB) ListTransfersForChat(chatID string) (map[string]TransferRecord, error) {
	rows, err := d.sql.Query(`
		SELECT transfer_id, chat_id, file_name, size, is_folder, mime_type, sha256, local_path, status, is_outgoing, warning_exec, created_at
		FROM transfers WHERE chat_id = ?
	`, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]TransferRecord)
	for rows.Next() {
		var t TransferRecord
		var isFolder, isOut, warn int
		if err := rows.Scan(&t.TransferID, &t.ChatID, &t.FileName, &t.Size, &isFolder, &t.MimeType, &t.SHA256, &t.LocalPath, &t.Status, &isOut, &warn, &t.CreatedAt); err != nil {
			return nil, err
		}
		t.IsFolder = isFolder == 1
		t.IsOutgoing = isOut == 1
		t.WarningExec = warn == 1
		out[t.TransferID] = t
	}
	if err := rows.Err(); err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	return out, nil
}
