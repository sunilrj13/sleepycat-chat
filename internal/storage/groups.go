package storage

import "database/sql"

// Group represents a persistent LAN group chat.
type Group struct {
	GroupID       string   `json:"group_id"`
	Name          string   `json:"name"`
	Pinned        bool     `json:"pinned"`
	Muted         bool     `json:"muted"`
	Version       int64    `json:"version"`
	MemberIDs     []string `json:"member_ids"`
	UpdatedAt     int64    `json:"updated_at"`
	UnreadCount   int      `json:"unread_count"`
	LastMessage   string   `json:"last_message"`
	LastMessageAt int64    `json:"last_message_at"`
}

// UpsertGroup creates or updates a LAN group and its membership list if version >= existing.
func (d *DB) UpsertGroup(g Group) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var existingVer int64
	err = tx.QueryRow(`SELECT version FROM groups WHERE group_id = ?`, g.GroupID).Scan(&existingVer)
	if err == nil && g.Version < existingVer {
		return tx.Commit()
	}

	if _, err := tx.Exec(`
		INSERT INTO groups (group_id, name, pinned, version, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(group_id) DO UPDATE SET
			name = excluded.name,
			version = excluded.version,
			updated_at = excluded.updated_at
	`, g.GroupID, g.Name, boolToInt(g.Pinned), g.Version, g.UpdatedAt); err != nil {
		return err
	}

	if _, err := tx.Exec(`DELETE FROM group_members WHERE group_id = ?`, g.GroupID); err != nil {
		return err
	}
	for _, m := range g.MemberIDs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO group_members (group_id, peer_id) VALUES (?, ?)`, g.GroupID, m); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetGroupPinned toggles whether a group is pinned to the top of the sidebar.
func (d *DB) SetGroupPinned(groupID string, pinned bool) error {
	_, err := d.sql.Exec(`UPDATE groups SET pinned = ? WHERE group_id = ?`, boolToInt(pinned), groupID)
	return err
}

// SetGroupMuted toggles mute notifications for a group.
func (d *DB) SetGroupMuted(groupID string, muted bool) error {
	_, err := d.sql.Exec(`UPDATE groups SET muted = ? WHERE group_id = ?`, boolToInt(muted), groupID)
	return err
}

// DeleteGroup removes a group and its local chat history.
func (d *DB) DeleteGroup(groupID string) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`DELETE FROM reactions WHERE message_id IN (SELECT id FROM messages WHERE chat_id = ? AND chat_type = 'group')`,
		`DELETE FROM messages WHERE chat_id = ? AND chat_type = 'group'`,
		`DELETE FROM transfers WHERE chat_id = ?`,
		`DELETE FROM outbox WHERE group_id = ?`,
		`DELETE FROM groups WHERE group_id = ?`,
	} {
		if _, err := tx.Exec(q, groupID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) loadGroupMembers(groupID string) ([]string, error) {
	rows, err := d.sql.Query(`SELECT peer_id FROM group_members WHERE group_id = ? ORDER BY peer_id ASC`, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var members []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		members = append(members, id)
	}
	return members, rows.Err()
}

// GetGroup retrieves a single group by groupID.
func (d *DB) GetGroup(groupID string) (Group, error) {
	var g Group
	var pinned, muted int
	err := d.sql.QueryRow(`
		SELECT group_id, name, pinned, muted, version, updated_at
		FROM groups WHERE group_id = ?
	`, groupID).Scan(&g.GroupID, &g.Name, &pinned, &muted, &g.Version, &g.UpdatedAt)
	if err != nil {
		return Group{}, err
	}
	g.Pinned = pinned == 1
	g.Muted = muted == 1
	members, err := d.loadGroupMembers(g.GroupID)
	if err != nil {
		return Group{}, err
	}
	g.MemberIDs = members
	return g, nil
}

// ListGroups returns all groups, pinned first then alphabetical by name.
func (d *DB) ListGroups() ([]Group, error) {
	rows, err := d.sql.Query(`
		SELECT
			g.group_id, g.name, g.pinned, g.muted, g.version, g.updated_at,
			COALESCE((SELECT COUNT(*) FROM messages m WHERE m.chat_id = g.group_id AND m.chat_type = 'group' AND m.is_outgoing = 0 AND m.is_read = 0), 0) AS unread_count,
			COALESCE((SELECT CASE WHEN m.is_deleted = 1 THEN 'Message deleted' ELSE m.body END FROM messages m WHERE m.chat_id = g.group_id AND m.chat_type = 'group' ORDER BY m.created_at DESC, m.rowid DESC LIMIT 1), '') AS last_message,
			COALESCE((SELECT m.created_at FROM messages m WHERE m.chat_id = g.group_id AND m.chat_type = 'group' ORDER BY m.created_at DESC, m.rowid DESC LIMIT 1), 0) AS last_message_at
		FROM groups g
		ORDER BY g.pinned DESC, LOWER(g.name) ASC, g.group_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Group
	for rows.Next() {
		var g Group
		var pinned, muted int
		var lastMsg sql.NullString
		if err := rows.Scan(&g.GroupID, &g.Name, &pinned, &muted, &g.Version, &g.UpdatedAt, &g.UnreadCount, &lastMsg, &g.LastMessageAt); err != nil {
			return nil, err
		}
		g.Pinned = pinned == 1
		g.Muted = muted == 1
		g.LastMessage = lastMsg.String
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	memRows, err := d.sql.Query(`SELECT group_id, peer_id FROM group_members ORDER BY group_id ASC, peer_id ASC`)
	if err != nil {
		return nil, err
	}
	defer memRows.Close()
	byGroup := make(map[string][]string, len(out))
	for memRows.Next() {
		var gid, pid string
		if err := memRows.Scan(&gid, &pid); err != nil {
			return nil, err
		}
		byGroup[gid] = append(byGroup[gid], pid)
	}
	if err := memRows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].MemberIDs = byGroup[out[i].GroupID]
	}
	return out, nil
}
