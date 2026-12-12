package collie

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

func localTranscriptReadErrorFixture(t *testing.T) (*Super, *extHost, *Worker, string) {
	t.Helper()
	s, f, pane := chatServer(t, 0, "codex")
	s.home = t.TempDir()
	t.Setenv("CODEX_HOME", s.home)
	sp, h, _ := newExtTestHubOn(t, s)
	sp.transcripts = map[string]*transcript{}

	conv := larkxID + ":c_read_error"
	thread := "ext:" + conv
	h.store.mu.Lock()
	h.store.convs[conv] = &InboxConv{ID: conv, Ext: larkxID, Chat: "c_read_error", Name: "读错示例"}
	h.store.mu.Unlock()
	w := &Worker{Name: "larkx-read-error", Kind: "codex", Thread: thread, PaneID: pane,
		Session: "read-error-turn", Conv: conv, Status: "done"}
	request := sp.Ingest(larkSource, thread, "owner", "request", "", w.Name, "ask")
	request.LarkRequest = &larkRequest{Actor: larkOwner}
	w.ConvTrigger = request.ID
	name := "sessions/2026/12/12/rollout-fixture-read-error-turn.jsonl"
	writeFiles(t, s.home, map[string]string{
		name: strings.Replace(emptyTurnRollout, "#t2", "#"+request.ID, 1),
	})
	sp.st.Workers[w.Name] = w
	f.panes[pane].screen = "Worked for 3s\n❯"
	return sp, h, w, filepath.Join(s.home, name)
}

func TestLocalTranscriptReadErrorOverridesCachedEmptyTurn(t *testing.T) {
	oldRetries, oldWait := convReplyRetries, convReplyWait
	convReplyRetries, convReplyWait = 1, time.Millisecond
	t.Cleanup(func() { convReplyRetries, convReplyWait = oldRetries, oldWait })
	sp, h, w, logPath := localTranscriptReadErrorFixture(t)

	// Populate the cached request turn before the underlying file disappears.
	sp.lastReply(t.Context(), w, 0, false, w.ConvTrigger)
	if len(sp.transcripts) != 1 {
		t.Fatalf("cached transcripts = %d, want 1", len(sp.transcripts))
	}
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	_, readErr := os.ReadFile(logPath)
	if readErr == nil {
		t.Fatal("removed transcript is still readable")
	}

	sp.workerSettled(t.Context(), w, false)
	if outs := h.store.outs("conv = ?", w.Conv); len(outs) != 0 {
		t.Fatalf("read failure leaked %d message(s): %+v", len(outs), outs)
	}
	sp.mu.Lock()
	entries := append([]*Entry(nil), sp.st.Entries...)
	sp.mu.Unlock()
	if len(entries) != 1 {
		t.Fatalf("entries = %+v, want one read error", entries)
	}
	text := entries[0].Text
	if !strings.Contains(text, "读取会话记录失败") || !strings.Contains(text, readErr.Error()) ||
		strings.Contains(text, "本轮没有答复") || strings.Contains(text, "找不到会话记录") {
		t.Fatalf("cached read failure notice = %q, want diagnostic %q", text, readErr)
	}
}

func TestLastMessageReturnsTranscriptReadError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read files without permission bits")
	}
	s, _, pane := chatServer(t, 0, "codex")
	s.home = t.TempDir()
	t.Setenv("CODEX_HOME", s.home)
	name := "sessions/2026/12/12/rollout-fixture-read-error-turn.jsonl"
	writeFiles(t, s.home, map[string]string{name: emptyTurnRollout})
	logPath := filepath.Join(s.home, name)
	if err := os.Chmod(logPath, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(logPath, 0o600); err != nil {
			t.Errorf("restore transcript permissions: %v", err)
		}
	})

	req := httptest.NewRequest(http.MethodGet,
		"/api/panes/"+pane+"/last?screen=0&session=read-error-turn&trigger=t2", nil)
	req.SetPathValue("id", pane)
	rec := httptest.NewRecorder()
	s.lastMessage(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("transcript read error status = %d %s, want 502", rec.Code, rec.Body.String())
	}
	var out struct {
		Error   string `json:"error"`
		Detail  string `json:"detail"`
		NoReply bool   `json:"no_reply"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Error != "transcript_read_failed" || out.Detail == "" || out.NoReply {
		t.Fatalf("transcript read error response = %+v", out)
	}
}

func TestRemotePlainNotFoundRemainsMissingTranscript(t *testing.T) {
	hub, machine := remoteNode(t, newFakeHerdr(t), http.HandlerFunc(http.NotFound), true)
	sp := &Super{s: &Server{herdr: hub}}
	w := &Worker{Name: "missing", PaneID: join("pane", machine.ID)}
	details := sp.lastReplyDetails(t.Context(), w, 0, false, "t2", time.Time{})
	if details.text != "" || details.noReply || details.readErr != "" {
		t.Fatalf("plain 404 reply = %+v, want missing transcript", details)
	}
}

func TestRemoteReplyReadErrorsReachSettlement(t *testing.T) {
	oldRetries, oldWait := convReplyRetries, convReplyWait
	convReplyRetries, convReplyWait = 1, time.Millisecond
	t.Cleanup(func() { convReplyRetries, convReplyWait = oldRetries, oldWait })

	for _, tc := range []struct {
		name, mode, want string
	}{
		{name: "node HTTP error", mode: "http", want: "permission denied"},
		{name: "node JSON error", mode: "decode", want: "decode"},
		{name: "node request error", mode: "network", want: "node unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBotTestFixture(t)
			node := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch tc.mode {
				case "http":
					writeJSON(w, http.StatusBadGateway, map[string]string{
						"error": "transcript_read_failed", "detail": "permission denied",
					})
				case "decode":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte("{"))
				default:
					http.NotFound(w, r)
				}
			})
			hub, machine := remoteNode(t, f.terminal, node, true)
			if tc.mode == "network" {
				machine.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
					return nil, errors.New("node unavailable")
				})
			}
			f.sp.s.herdr = hub
			botReceive(t, f.bot, extproto.Message{ChatID: botDM, ChatKind: "dm", ID: "ask", Sender: botOwner, Text: "hello"})
			request := f.sp.st.Triggers[0]
			w := &Worker{Name: "bot-read-error", Thread: request.Thread, PaneID: "pane@mac",
				Conv: convID(larkBotID, botDM), ConvTrigger: request.ID, Status: "done"}
			f.sp.st.Workers[w.Name] = w

			f.sp.workerSettled(t.Context(), w, false)
			if outs := f.h.store.outs("conv = ?", w.Conv); len(outs) != 0 {
				t.Fatalf("read failure leaked %d message(s): %+v", len(outs), outs)
			}
			f.sp.mu.Lock()
			entries := append([]*Entry(nil), f.sp.st.Entries...)
			f.sp.mu.Unlock()
			if len(entries) == 0 {
				t.Fatal("read failure produced no error notice")
			}
			text := entries[len(entries)-1].Text
			if !strings.Contains(text, "读取会话记录失败") || !strings.Contains(text, tc.want) ||
				strings.Contains(text, "本轮没有答复") || strings.Contains(text, "找不到会话记录") {
				t.Fatalf("remote read failure notice = %q, want diagnostic containing %q", text, tc.want)
			}
		})
	}
}
