package storage

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// DB wraps the local SQLite database connection.
type DB struct {
	sql *sql.DB
}

const schemaSQL = `
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;
PRAGMA cache_size = -4096;
PRAGMA mmap_size = 0;

CREATE TABLE IF NOT EXISTS peers (
	peer_id TEXT PRIMARY KEY,
	display_name TEXT NOT NULL,
	ip TEXT NOT NULL DEFAULT '',
	port INTEGER NOT NULL DEFAULT 24261,
	online INTEGER NOT NULL DEFAULT 0,
	pinned INTEGER NOT NULL DEFAULT 0,
	last_seen INTEGER NOT NULL DEFAULT 0,
	cert_fingerprint TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS groups (
	group_id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	pinned INTEGER NOT NULL DEFAULT 0,
	version INTEGER NOT NULL DEFAULT 1,
	updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS group_members (
	group_id TEXT NOT NULL,
	peer_id TEXT NOT NULL,
	PRIMARY KEY (group_id, peer_id),
	FOREIGN KEY (group_id) REFERENCES groups(group_id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS messages (
	id TEXT PRIMARY KEY,
	chat_id TEXT NOT NULL,
	chat_type TEXT NOT NULL,
	sender_id TEXT NOT NULL,
	body TEXT NOT NULL DEFAULT '',
	reply_to_id TEXT NOT NULL DEFAULT '',
	reply_preview TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'sent',
	transfer_id TEXT NOT NULL DEFAULT '',
	is_outgoing INTEGER NOT NULL DEFAULT 0,
	is_read INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_messages_chat_time ON messages(chat_id, created_at);
CREATE INDEX IF NOT EXISTS idx_messages_unread ON messages(chat_id, chat_type, is_outgoing, is_read);

CREATE TABLE IF NOT EXISTS transfers (
	transfer_id TEXT PRIMARY KEY,
	chat_id TEXT NOT NULL,
	file_name TEXT NOT NULL,
	size INTEGER NOT NULL DEFAULT 0,
	is_folder INTEGER NOT NULL DEFAULT 0,
	mime_type TEXT NOT NULL DEFAULT '',
	sha256 TEXT NOT NULL DEFAULT '',
	local_path TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'queued',
	is_outgoing INTEGER NOT NULL DEFAULT 0,
	warning_exec INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_transfers_chat ON transfers(chat_id);

CREATE TABLE IF NOT EXISTS outbox (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	target_peer_id TEXT NOT NULL,
	group_id TEXT NOT NULL DEFAULT '',
	msg_type TEXT NOT NULL,
	payload_json TEXT NOT NULL,
	staged_path TEXT NOT NULL DEFAULT '',
	transfer_id TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	attempts INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_outbox_peer ON outbox(target_peer_id, id);

CREATE TABLE IF NOT EXISTS reactions (
	message_id TEXT NOT NULL,
	peer_id TEXT NOT NULL,
	emoji TEXT NOT NULL,
	PRIMARY KEY (message_id, peer_id)
);
`

var migrations = []string{
	`ALTER TABLE peers ADD COLUMN custom_name TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE peers ADD COLUMN status_text TEXT NOT NULL DEFAULT 'Available'`,
	`ALTER TABLE peers ADD COLUMN muted INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE groups ADD COLUMN muted INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE messages ADD COLUMN is_deleted INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE messages ADD COLUMN is_edited INTEGER NOT NULL DEFAULT 0`,
	`CREATE INDEX IF NOT EXISTS idx_messages_unread ON messages(chat_id, chat_type, is_outgoing, is_read)`,
	`CREATE INDEX IF NOT EXISTS idx_transfers_chat ON transfers(chat_id)`,
}

// Open opens or initializes the SQLite database at dbPath.
func Open(dbPath string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, err
	}
	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1) // SQLite single writer avoids SQLITE_BUSY under concurrent goroutines.
	if _, err := conn.Exec(schemaSQL); err != nil {
		_ = conn.Close()
		return nil, err
	}
	for _, stmt := range migrations {
		if _, err := conn.Exec(stmt); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			_ = conn.Close()
			return nil, err
		}
	}
	return &DB{sql: conn}, nil
}

// ShrinkMemory checkpoints the WAL passively and asks SQLite to release unused cache memory.
func (d *DB) ShrinkMemory() {
	if d == nil || d.sql == nil {
		return
	}
	_, _ = d.sql.Exec(`PRAGMA wal_checkpoint(PASSIVE);`)
	_, _ = d.sql.Exec(`PRAGMA shrink_memory;`)
}

// Close closes the underlying SQLite connection.
func (d *DB) Close() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.sql.Close()
}
