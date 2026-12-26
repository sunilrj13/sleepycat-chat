package protocol

import "encoding/json"

const (
	ProtoVersion  = 1
	MaxFrameBytes = 8 << 20 // 8 MiB
)

const (
	TypeHello      = "hello"
	TypeBye        = "bye"
	TypeHandshake  = "handshake"
	TypeText       = "text"
	TypeAck        = "ack"
	TypeRead       = "read"
	TypeTyping     = "typing"
	TypeGroupSync  = "group_sync"
	TypeFileOffer  = "file_offer"
	TypeFileChunk  = "file_chunk"
	TypeFileDone   = "file_done"
	TypeFileCancel = "file_cancel"
	TypeReaction   = "reaction"
	TypeDeleteMsg  = "delete_msg"
	TypeEditMsg    = "edit_msg"
)

// HelloPacket is broadcast on UDP discovery port 24260.
type HelloPacket struct {
	Version     int    `json:"v"`
	Type        string `json:"type"` // "hello" or "bye"
	PeerID      string `json:"peer_id"`
	DisplayName string `json:"display_name"`
	ListenPort  int    `json:"listen_port"`
	StatusText  string `json:"status_text,omitempty"`
}

// Envelope wraps every frame sent over TLS/TCP.
type Envelope struct {
	Version    int             `json:"v"`
	Type       string          `json:"type"`
	ID         string          `json:"id"`
	FromPeerID string          `json:"from_peer_id"`
	ToPeerID   string          `json:"to_peer_id,omitempty"`
	GroupID    string          `json:"group_id,omitempty"`
	Timestamp  int64           `json:"ts"`
	Payload    json.RawMessage `json:"payload,omitempty"`
}

// HandshakePayload exchanges identity info upon opening a TCP/TLS connection.
type HandshakePayload struct {
	PeerID      string `json:"peer_id"`
	DisplayName string `json:"display_name"`
	ListenPort  int    `json:"listen_port"`
}

// TextPayload represents a 1-on-1, group, or broadcast text message.
type TextPayload struct {
	Body         string `json:"body"`
	ReplyToID    string `json:"reply_to_id,omitempty"`
	ReplyPreview string `json:"reply_preview,omitempty"`
	Broadcast    bool   `json:"broadcast,omitempty"`
}

// AckPayload confirms message delivery.
type AckPayload struct {
	MessageID string `json:"message_id"`
	Status    string `json:"status"` // "sent", "delivered"
}

// ReadPayload marks messages as opened/read.
type ReadPayload struct {
	ChatID     string   `json:"chat_id"`
	MessageIDs []string `json:"message_ids"`
}

// TypingPayload broadcasts live typing status.
type TypingPayload struct {
	ChatID   string `json:"chat_id"`
	IsTyping bool   `json:"is_typing"`
}

// GroupSyncPayload creates or updates a LAN group across members.
type GroupSyncPayload struct {
	GroupID   string   `json:"group_id"`
	Name      string   `json:"name"`
	MemberIDs []string `json:"member_ids"`
	Version   int64    `json:"version"`
	UpdatedAt int64    `json:"updated_at"`
}

// FileOfferPayload announces an auto-downloading file or folder stream.
type FileOfferPayload struct {
	TransferID string `json:"transfer_id"`
	MessageID  string `json:"message_id,omitempty"`
	GroupID    string `json:"group_id,omitempty"`
	FileName   string `json:"file_name"`
	RelPath    string `json:"rel_path"`
	Size       int64  `json:"size"`
	IsFolder   bool   `json:"is_folder"`
	MimeType   string `json:"mime_type"`
	SHA256     string `json:"sha256"`
}

// FileChunkPayload carries a sequential chunk of a file or tarred folder.
type FileChunkPayload struct {
	TransferID string `json:"transfer_id"`
	Seq        uint64 `json:"seq"`
	Data       []byte `json:"data"`
}

// FileDonePayload signals completion or failure of a transfer.
type FileDonePayload struct {
	TransferID string `json:"transfer_id"`
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
}

// FileCancelPayload aborts an active transfer.
type FileCancelPayload struct {
	TransferID string `json:"transfer_id"`
}

// ReactionPayload toggles an emoji reaction on a message.
type ReactionPayload struct {
	ChatID    string `json:"chat_id"`
	MessageID string `json:"message_id"`
	Emoji     string `json:"emoji"`
	Remove    bool   `json:"remove,omitempty"`
}

// DeleteMsgPayload requests deleting a message for everyone.
type DeleteMsgPayload struct {
	ChatID    string `json:"chat_id"`
	MessageID string `json:"message_id"`
}

// EditMsgPayload updates the body of a previously sent message.
type EditMsgPayload struct {
	ChatID    string `json:"chat_id"`
	MessageID string `json:"message_id"`
	Body      string `json:"body"`
}
