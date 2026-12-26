package storage

import (
	"path/filepath"
	"testing"
)

func TestMessageLifecycleAndReadMarking(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "lanmsg.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	in1 := Message{
		ID: "m1", ChatID: "p1", ChatType: "dm", SenderID: "p1",
		Body: "hi", Status: "delivered", IsOutgoing: false, CreatedAt: 100,
	}
	out1 := Message{
		ID: "m2", ChatID: "p1", ChatType: "dm", SenderID: "me",
		Body: "hello", Status: "queued", IsOutgoing: true, CreatedAt: 101,
	}
	if err := db.SaveMessage(in1); err != nil {
		t.Fatalf("SaveMessage in1: %v", err)
	}
	if err := db.SaveMessage(out1); err != nil {
		t.Fatalf("SaveMessage out1: %v", err)
	}

	if err := db.UpdateMessageStatus("m2", "sent"); err != nil {
		t.Fatalf("UpdateMessageStatus: %v", err)
	}
	if err := db.UpdateMessageStatus("m2", "read"); err != nil {
		t.Fatalf("UpdateMessageStatus read: %v", err)
	}

	readIDs, err := db.MarkChatRead("p1")
	if err != nil {
		t.Fatalf("MarkChatRead: %v", err)
	}
	if len(readIDs) != 1 || readIDs[0] != "m1" {
		t.Fatalf("expected [m1] marked read, got %v", readIDs)
	}

	msgs, err := db.ListMessages("p1", 50, 0)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != 2 || msgs[1].Status != "read" {
		t.Fatalf("unexpected messages: %+v", msgs)
	}
}

func TestOutboxQueueAndGroupPersistence(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "lanmsg.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	if err := db.EnqueueOutbox(OutboxItem{
		TargetPeerID: "p2", MsgType: "text", PayloadJSON: `{"body":"later"}`, CreatedAt: 10,
	}); err != nil {
		t.Fatalf("EnqueueOutbox 1: %v", err)
	}
	if err := db.EnqueueOutbox(OutboxItem{
		TargetPeerID: "p2", MsgType: "file_offer", PayloadJSON: `{}`, StagedPath: "/tmp/a.bin", TransferID: "tr1", CreatedAt: 11,
	}); err != nil {
		t.Fatalf("EnqueueOutbox 2: %v", err)
	}

	items, err := db.ListOutboxForPeer("p2")
	if err != nil || len(items) != 2 {
		t.Fatalf("ListOutboxForPeer failed: %v len=%d", err, len(items))
	}
	if err := db.DeleteOutbox(items[0].ID); err != nil {
		t.Fatalf("DeleteOutbox: %v", err)
	}
	itemsAfter, _ := db.ListOutboxForPeer("p2")
	if len(itemsAfter) != 1 || itemsAfter[0].TransferID != "tr1" {
		t.Fatalf("unexpected remaining outbox: %+v", itemsAfter)
	}

	if err := db.UpsertGroup(Group{
		GroupID: "g-z", Name: "Zeta", MemberIDs: []string{"me", "p1"}, Version: 1, UpdatedAt: 20,
	}); err != nil {
		t.Fatalf("UpsertGroup g-z: %v", err)
	}
	if err := db.UpsertGroup(Group{
		GroupID: "g-a", Name: "Alpha", MemberIDs: []string{"me", "p2"}, Version: 1, UpdatedAt: 21,
	}); err != nil {
		t.Fatalf("UpsertGroup g-a: %v", err)
	}
	if err := db.SetGroupPinned("g-z", true); err != nil {
		t.Fatalf("SetGroupPinned: %v", err)
	}
	groups, err := db.ListGroups()
	if err != nil || len(groups) != 2 || groups[0].GroupID != "g-z" || groups[1].GroupID != "g-a" {
		t.Fatalf("unexpected group order: %v %+v", err, groups)
	}
	if len(groups[0].MemberIDs) != 2 {
		t.Fatalf("expected 2 members in g-z, got %v", groups[0].MemberIDs)
	}
}

func TestReactionsDeleteSearchClearAndExport(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "lanmsg.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	_ = db.SaveMessage(Message{ID: "m1", ChatID: "p1", ChatType: "dm", SenderID: "p1", Body: "deploy server logs", CreatedAt: 10})
	_ = db.SaveMessage(Message{ID: "m2", ChatID: "p2", ChatType: "dm", SenderID: "me", Body: "lunch at 1", CreatedAt: 11, IsOutgoing: true})

	if err := db.SetReaction("m1", "me", "👍"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetReaction("m1", "p1", "❤️"); err != nil {
		t.Fatal(err)
	}
	// Toggling same emoji removes it
	if err := db.SetReaction("m1", "me", "👍"); err != nil {
		t.Fatal(err)
	}
	rx, err := db.ListReactionsForChat("p1")
	if err != nil || len(rx["m1"]) != 1 || rx["m1"][0].Emoji != "❤️" {
		t.Fatalf("unexpected reactions: %v %+v", err, rx)
	}

	hits, err := db.SearchMessages("server", "")
	if err != nil || len(hits) != 1 || hits[0].ID != "m1" {
		t.Fatalf("SearchMessages failed: %v %+v", err, hits)
	}

	if err := db.MarkMessageDeleted("m1"); err != nil {
		t.Fatal(err)
	}
	msgs, _ := db.ListMessages("p1", 50, 0)
	if !msgs[0].IsDeleted || msgs[0].Body != "" {
		t.Fatalf("expected deleted message cleared, got %+v", msgs[0])
	}

	if err := db.ClearChat("p2"); err != nil {
		t.Fatal(err)
	}
	p2Msgs, _ := db.ListMessages("p2", 50, 0)
	if len(p2Msgs) != 0 {
		t.Fatalf("expected p2 cleared, got %d", len(p2Msgs))
	}
}
