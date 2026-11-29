package collie

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

func TestInboxReadThroughIsMonotonicAndAccountScoped(t *testing.T) {
	sp, host, _ := newExtTestHub(t)
	conv, _, err := host.fileIncoming(fakeManifest(larkxID, "receive"), incomingMsg{
		Chat: "123", ID: "1", Text: "示例消息", At: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	current := sp.s.observeInboxRead(conv, &extproto.InboxReadBoundary{
		Stream: "m", Account: "fixture-account", Position: 30, Badge: 12, LastBadge: 20,
	})
	makePosition := func(badge int64) InboxMsg {
		m := InboxMsg{ID: "fixture-message", LarkMessage: extproto.LarkMessage{InboxPosition: &extproto.InboxPosition{
			Stream: "m", Position: badge + 20, Badge: badge, Badged: true,
		}}}
		sp.s.signInboxRead(current, &m)
		return m
	}
	write := func(row InboxMsg) int {
		t.Helper()
		payload, err := json.Marshal(map[string]any{"id": conv.ID, "message_id": row.ID, "position": row.InboxPosition})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		sp.s.inboxReadThrough(rec, httptest.NewRequest("POST", "/api/inbox/read-through", bytes.NewReader(payload)))
		return rec.Code
	}
	older, newer := makePosition(14), makePosition(17)
	if write(older) != http.StatusOK || write(newer) != http.StatusOK || write(older) != http.StatusOK {
		t.Fatal("valid acknowledgements should be idempotent")
	}
	saved, _ := host.store.conv(conv.ID)
	if saved.ReadThrough.Badge != 17 || saved.Unread != 3 || saved.ReadBase != 5 || saved.ReadThrough.Proof != "" {
		t.Fatalf("read-through was not merged monotonically: %+v", saved)
	}
	edited := makePosition(15)
	edited.InboxPosition.Badge = 20
	if write(edited) != http.StatusConflict {
		t.Fatal("edited badge was accepted")
	}
	commentSource := &extproto.InboxReadBoundary{Stream: "r:120", Account: "fixture-account", Position: 3, Badge: 7, LastBadge: 10}
	comment := InboxMsg{ID: "fixture-comment", LarkMessage: extproto.LarkMessage{InboxPosition: &extproto.InboxPosition{
		Stream: commentSource.Stream, Position: 6, Badge: 10, Badged: true,
	}}}
	sp.s.signInboxPosition(current, &comment, commentSource)
	if write(comment) != http.StatusOK {
		t.Fatal("valid comment acknowledgement rejected")
	}
	saved, _ = host.store.conv(conv.ID)
	if saved.ReadTopics[commentSource.Stream].Badge != 10 || saved.Unread != 3 || saved.ReadThrough.Badge != 17 {
		t.Fatalf("comment position affected the conversation badge: %+v", saved)
	}
	host.store.appRead(larkxID, map[string]extproto.ChatRead{"123": {
		Unread: 7, Boundary: &extproto.InboxReadBoundary{Stream: "m", Account: "fixture-account", Position: 36, Badge: 18, LastBadge: 25},
	}})
	saved, _ = host.store.conv(conv.ID)
	if saved.Unread != 7 || saved.ReadThrough.Badge != 17 {
		t.Fatalf("native read moved backwards or consumed unseen messages: %+v", saved)
	}
	host.store.appRead(larkxID, map[string]extproto.ChatRead{"123": {
		Unread: 25, Boundary: &extproto.InboxReadBoundary{Stream: "m", Account: "other-fixture-account", Position: -1, LastBadge: 25},
	}})
	if write(newer) != http.StatusConflict {
		t.Fatal("a proof from another account was accepted")
	}
}

func TestInboxMarkAllCoversKnownBadgeWithoutConsumingNewMessages(t *testing.T) {
	c := InboxConv{Ext: larkxID}
	c.observeInboxRead(&extproto.InboxReadBoundary{Stream: "t", Position: 10, Badge: 15, LastBadge: 25})
	c.AppUnread++ // a push arrived before the source refresh
	c.markRead()
	if c.Unread != 0 || c.ReadThrough.Badge != 25 {
		t.Fatalf("mark all persisted an unverified position: %+v", c)
	}
	c.observeInboxRead(&extproto.InboxReadBoundary{Stream: "t", Position: 10, Badge: 15, LastBadge: 29})
	if c.Unread != 4 {
		t.Fatalf("mark all consumed newer unread: %+v", c)
	}
}
