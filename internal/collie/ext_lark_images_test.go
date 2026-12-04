package collie

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

func TestLarkxImageSendFromInboxAndReply(t *testing.T) {
	sp, h, dir := newExtTestHub(t)
	m := fakeManifest(larkxID, "receive")
	m.Contributes.Connector.Capabilities = append(m.Contributes.Connector.Capabilities, capSendImages, capLarkInbox)
	left, right := net.Pipe()
	t.Cleanup(func() { left.Close(); right.Close() })
	requests := make(chan extproto.Send, 4)
	host := extproto.NewPeer(left, left, "h", nil, nil)
	adapter := extproto.NewPeer(right, right, "p", func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		switch method {
		case extproto.MChannelSend:
			var send extproto.Send
			if err := json.Unmarshal(raw, &send); err != nil {
				return nil, err
			}
			requests <- send
			return extproto.SendResult{MessageID: "954"}, nil
		default:
			return nil, extproto.Errorf(extproto.ErrUnknownMethod, "%s", method)
		}
	}, nil)
	go host.Serve(t.Context())
	go adapter.Serve(t.Context())
	h.mu.Lock()
	h.cat[larkxID] = m
	h.runs[larkxID] = &extRun{h: h, man: m, peer: host, proc: extProcState{State: extRunning}}
	h.mu.Unlock()
	const chat = "139"
	c, _, err := h.fileIncoming(m, incomingMsg{Chat: chat, ID: "92", At: time.Now(), Live: true,
		Text: "测试消息", SenderName: "示例"})
	if err != nil {
		t.Fatal(err)
	}
	if _, media, _ := h.convSendCaps(c); media != "images" {
		t.Fatalf("media = %q", media)
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 12, 8))); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "uploads"), 0o700); err != nil {
		t.Fatal(err)
	}
	imagePath := filepath.Join(dir, "uploads", "test.png")
	otherPath := filepath.Join(dir, "uploads", "test.pdf")
	for path, content := range map[string][]byte{imagePath: picture.Bytes(), otherPath: []byte("%PDF-1.4\n")} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	postInbox := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		payload, err := json.Marshal(map[string]any{
			"id": c.ID, "files": []inboxReplyFile{{Path: path, Name: filepath.Base(path), Mime: "application/octet-stream"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		sp.s.inboxReply(rec, httptest.NewRequest(http.MethodPost, "/api/inbox/reply", bytes.NewReader(payload)))
		return rec
	}
	if rec := postInbox(otherPath); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), errLarkOtherFiles.Error()) {
		t.Fatalf("non-image: %d %s", rec.Code, rec.Body)
	}
	if rec := postInbox(imagePath); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"sent"`) {
		t.Fatalf("inbox reply: %d %s", rec.Code, rec.Body)
	}
	received := func() extproto.Send {
		t.Helper()
		select {
		case send := <-requests:
			want := base64.StdEncoding.EncodeToString(picture.Bytes())
			if len(send.Files) != 0 || len(send.Images) != 1 || send.Images[0].Mime != "image/png" || send.Images[0].Data != want {
				t.Fatalf("unexpected attachment routing: %+v", send)
			}
			return send
		case <-time.After(5 * time.Second):
			t.Fatal("no channel.send")
			return extproto.Send{}
		}
	}
	if send := received(); send.Text != "" || send.Footer != "" {
		t.Fatalf("expected image only: %+v", send)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/super/reply", sp.s.superReply)
	mux.HandleFunc("POST /api/super/reply-files", sp.s.stageReplyFile)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	for name, content := range map[string]string{"addr": server.URL, "token": "test-token"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, text := range []string{"附图供参考", ""} {
		if err := cliReply([]string{"--thread", c.thread(), "--file", imagePath, text}); err != nil {
			t.Fatal(err)
		}
		send := received()
		if send.Footer == "" || (text != "" && send.Text != text+"\n\n"+send.Footer) || (text == "" && send.Text != send.Footer) {
			t.Fatalf("cli reply with caption %q: %+v", text, send)
		}
	}
	if err := cliReply([]string{"--progress", "--thread", c.thread(), "--file", imagePath, ""}); err != nil {
		t.Fatal(err)
	}
	if send := received(); send.Text != "" || send.Footer != "" {
		t.Fatalf("image progress got a footer: %+v", send)
	}
	if err := cliReply([]string{"--thread", c.thread(), "--file", otherPath, "附件"}); err == nil || !strings.Contains(err.Error(), errLarkOtherFiles.Error()) {
		t.Fatalf("non-image cli error = %v", err)
	}
}

func TestLarkxImageSendWait(t *testing.T) {
	image := extproto.Send{Images: []extproto.Blob{{Mime: "image/png"}}}
	if wait := extSendWait(larkxID, image); wait != 2*time.Minute {
		t.Fatalf("larkx image wait = %s", wait)
	}
	if extSendWait(larkxID, extproto.Send{}) != extCallWait || extSendWait("wechat", image) != extCallWait {
		t.Fatal("image wait changed another send path")
	}
}
