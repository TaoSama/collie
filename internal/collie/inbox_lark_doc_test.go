package collie

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

const fixtureDocNotice = "7000000000000000012"
const fixtureDocOtherNotice = "7000000000000000013"

func fixtureLarkDoc(at time.Time) extproto.Message {
	src := extproto.LarkDocSource{Account: "feishu:1001", FeedID: "1002", Token: "doc_example", Type: 8}
	return extproto.Message{
		ID: "doc:" + fixtureDocNotice, ChatID: larkDocChat(src), ChatKind: "doc", Chat: "示例发布文档",
		Text: "核对回滚阈值", SenderName: "示例作者", At: at.Format(time.RFC3339), AtMe: true,
		Doc: &extproto.LarkDocEvent{Source: src, Notice: extproto.LarkDocNotice{
			ID: fixtureDocNotice, Kind: "comment", FeedID: src.FeedID, CommentID: "example_comment", Unread: true,
		}},
	}
}

func TestLarkDocNoticePersistence(t *testing.T) {
	_, h, _ := newExtTestHub(t)
	st := h.store
	now := time.Now().Truncate(time.Second)
	m := fixtureLarkDoc(now)
	legacy := m
	legacy.ChatID, legacy.Doc, legacy.At = "doc:"+m.Doc.Source.FeedID, nil, now.Add(-time.Minute).Format(time.RFC3339)
	for _, in := range []extproto.Message{legacy, m, m} {
		if err := st.receiveLarkDoc(in); err != nil {
			t.Fatal(err)
		}
	}
	id := convID(larkxID, m.ChatID)
	if c, _ := st.conv(convID(larkxID, legacy.ChatID)); c.ID != id || c.Unread != 1 || !c.AtMe {
		t.Fatalf("legacy alias or notification deduplication failed: %+v", c)
	}
	if err := st.markLarkDoc(id, fixtureDocNotice, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.receiveLarkDoc(m); err != nil {
		t.Fatal(err)
	}
	newer := fixtureLarkDoc(now.Add(time.Minute))
	newer.ID, newer.Doc.Notice.ID = "doc:"+fixtureDocOtherNotice, fixtureDocOtherNotice
	if err := st.receiveLarkDoc(newer); err != nil {
		t.Fatal(err)
	}
	c, _ := st.conv(id)
	if c.Unread != 1 || c.AppUnread != 2 {
		t.Fatalf("deduplication or local read regressed: %+v", c)
	}
	if rows := st.msgs(id, time.Time{}); len(rows) != 2 || rows[0].DocNotice == nil || !rows[0].DocNotice.Seen || rows[1].DocNotice.Seen {
		t.Fatalf("invalid persisted document messages: %+v", rows)
	}
	if err := st.updateLarkDocRead(id, fixtureDocNotice, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := st.receiveLarkDoc(m); err != nil {
		t.Fatal(err)
	}
	c, _ = st.conv(id)
	if c.Unread != 1 || c.AppUnread != 1 {
		t.Fatalf("read replay changed a newer notice: %+v", c)
	}
	matches, err := st.searchMessages(t.Context(), "示例作者")
	if err != nil || !slices.Contains(matches, id) {
		t.Fatalf("document author search = %v, %v", matches, err)
	}
}

func TestLarkDocActionBoundToStoredSourceAndConfirmation(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	m := fixtureLarkDoc(time.Now())
	if err := h.store.receiveLarkDoc(m); err != nil {
		t.Fatal(err)
	}
	hubConn, connectorConn := net.Pipe()
	defer hubConn.Close()
	defer connectorConn.Close()
	received := make(chan extproto.LarkDocRequest, 8)
	local := extproto.NewPeer(hubConn, hubConn, "hub", nil, nil)
	remote := extproto.NewPeer(connectorConn, connectorConn, "doc-test", func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		var req extproto.LarkDocRequest
		if err := json.Unmarshal(raw, &req); err != nil || method != extproto.MInboxLarkDoc {
			t.Errorf("unexpected connector call %s: %v", method, err)
		}
		received <- req
		switch req.Action {
		case "list":
			return extproto.LarkDocResult{CanReply: true, Comments: []extproto.LarkDocComment{
				{ID: "example_comment", Quote: "示例引用", Replies: []extproto.LarkDocReply{{ID: "r1", Text: "测试正文", At: time.Now().Unix()}}},
			}}, nil
		case "prepare_reply":
			return extproto.LarkDocResult{Account: "示例账号"}, nil
		case "reply":
			return extproto.LarkDocResult{Reply: &extproto.LarkDocReply{ID: "r2", Text: req.Text, At: time.Now().Unix()}}, nil
		case "read":
			return extproto.LarkDocResult{Status: "read"}, nil
		}
		return nil, extproto.Errorf("unexpected", "unexpected action")
	}, nil)
	go local.Serve(t.Context())
	go remote.Serve(t.Context())
	manifest := fakeManifest(larkxID, "receive")
	manifest.Contributes.Connector.Capabilities = append(manifest.Contributes.Connector.Capabilities, capLarkDoc)
	run := &extRun{h: h, man: manifest, peer: local, proc: extProcState{State: extRunning},
		status: extproto.Status{State: extproto.StateOK, AccountID: m.Doc.Source.Account}}
	h.mu.Lock()
	h.cat[larkxID], h.runs[larkxID] = manifest, run
	h.mu.Unlock()
	cid := convID(larkxID, m.ChatID)
	get := httptest.NewRecorder()
	sp.s.inboxConv(get, httptest.NewRequest("GET", "/api/inbox/conv?id="+url.QueryEscape(cid), nil))
	if get.Code != 200 || !strings.Contains(get.Body.String(), "示例引用") || strings.Contains(get.Body.String(), "doc_example") {
		t.Fatalf("document detail response %d: %s", get.Code, get.Body)
	}
	take := func(action string) extproto.LarkDocRequest {
		t.Helper()
		select {
		case got := <-received:
			if got.Action != action || got.Source != m.Doc.Source {
				t.Fatalf("request = %+v, expected %s for persisted source", got, action)
			}
			return got
		default:
			t.Fatalf("missing %s connector call", action)
			return extproto.LarkDocRequest{}
		}
	}
	take("list")
	post := func(body map[string]any, code int) map[string]string {
		t.Helper()
		body["id"] = cid
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		sp.s.inboxLarkDoc(w, httptest.NewRequest(http.MethodPost, "/api/inbox/lark-doc", strings.NewReader(string(data))))
		if w.Code != code {
			t.Fatalf("status %d want %d: %s", w.Code, code, w.Body)
		}
		result := map[string]string{}
		if body["action"] == "prepare_reply" {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	post(map[string]any{"action": "read", "notice": fixtureDocNotice}, http.StatusConflict)
	post(map[string]any{"action": "read", "notice": fixtureDocOtherNotice}, http.StatusNotFound)
	prepared := post(map[string]any{"action": "prepare_reply", "comment": "example_comment", "text": "回复正文"}, http.StatusOK)
	take("prepare_reply")
	request := map[string]any{"action": "reply", "comment": "example_comment", "text": "修改过的正文",
		"ref": prepared["ref"], "proof": prepared["proof"], "source": map[string]string{"token": "untrusted"}}
	post(request, http.StatusBadRequest)
	request["text"] = "回复正文"
	post(request, http.StatusOK)
	take("reply")
	h.mu.Lock()
	h.sets[larkxID] = ExtSetting{ID: larkxID, Config: map[string]any{"doc_read_back": true}}
	h.mu.Unlock()
	post(map[string]any{"action": "read", "notice": fixtureDocNotice}, http.StatusOK)
	if req := take("read"); req.Notice != fixtureDocNotice {
		t.Fatalf("unexpected document read scope: %+v", req)
	}
	run.mu.Lock()
	run.status.AccountID = "feishu:1009"
	run.mu.Unlock()
	post(map[string]any{"action": "list"}, http.StatusNotFound)
}
