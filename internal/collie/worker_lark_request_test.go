package collie

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

func TestResumedWorkerReportsQuoteOriginalFeishuRequest(t *testing.T) {
	for _, tc := range []struct{ name, source, chat, kind, topic, mode string }{
		{name: "bot DM", source: larkBotSource, chat: botDM, kind: "dm"},
		{name: "account DM", source: larkSource, chat: "dm", kind: "dm", mode: "quote"},
		{name: "account group", source: larkSource, chat: "group", kind: chatGroup, mode: "quote"},
		{name: "account group topic", source: larkSource, chat: "group", kind: chatGroup, topic: "topic-a", mode: "quote"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBotTestFixture(t)
			sp := f.sp
			peer := f.bot
			yes, no := true, false
			msg := extproto.Message{ID: "original-message", ChatID: tc.chat, ChatKind: tc.kind, Thread: tc.topic, Sender: botOwner, Text: "/ai start work"}
			if tc.source == larkSource {
				peer = f.account
				msg.Owner, msg.OtherMention = &yes, &no
			}
			botReceive(t, peer, msg)
			requests := extTriggers(sp, tc.source)
			if len(requests) != 1 {
				t.Fatalf("incoming requests: %+v", requests)
			}
			original := requests[0]
			wrongThread := ""
			if tc.topic != "" {
				msg.ID, msg.Thread = "other-topic-message", "topic-b"
				botReceive(t, peer, msg)
				other := extTriggers(sp, tc.source)
				if len(other) != 2 || other[1].Thread == original.Thread {
					t.Fatalf("expected a second topic in the same group: %+v", other)
				}
				wrongThread = other[1].Thread
			}

			mux := http.NewServeMux()
			mux.HandleFunc("/api/super/spawn", sp.s.superSpawn)
			hub := httptest.NewServer(mux)
			t.Cleanup(hub.Close)
			for name, data := range map[string]string{"token": "test-token", "addr": hub.URL} {
				if err := os.WriteFile(filepath.Join(sp.dir, name), []byte(data+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("COLLIE_HOME", sp.dir)
			const worker = "feishu-worker"
			if wrongThread != "" {
				local := sp.Ingest("chat", mainThread, "you", "unrelated", "", "", "")
				if err := cliSpawn([]string{"--re", local.ID, "--name", worker, "invalid dispatch"}); err == nil || !strings.Contains(err.Error(), "not a Feishu request event") {
					t.Fatalf("expected invalid request error, got %v", err)
				}
			}
			if err := cliSpawn([]string{"--kind", "claude", "--name", worker, "--re", "#" + original.ID, "start work"}); err != nil {
				t.Fatal(err)
			}
			sp.mu.Lock()
			sp.st.Workers[worker].Session = "test-session"
			sp.mu.Unlock()
			if err := sp.s.stopWorker(t.Context(), worker); err != nil {
				t.Fatal(err)
			}
			sp.mu.Lock()
			err := sp.flushLocked()
			sp.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			reloaded, err := loadState(sp.db)
			if err != nil {
				t.Fatal(err)
			}
			if got := reloaded.Workers[worker]; got == nil || got.LarkRequestTrigger != original.ID || !got.Ended {
				t.Fatalf("saved worker: %+v", got)
			}
			sp.mu.Lock()
			sp.st = reloaded
			sp.mu.Unlock()

			const resumedWorker = "feishu-resumed"
			if err := cliSpawn([]string{"--resume", worker, "--name", resumedWorker, "carry on"}); err != nil {
				t.Fatal(err)
			}
			if err := sp.Report(resumedWorker, "finished the work"); err != nil {
				t.Fatal(err)
			}
			saved, err := loadState(sp.db)
			if err != nil {
				t.Fatal(err)
			}
			report := saved.Triggers[len(saved.Triggers)-1]
			if report.Source != "worker" || report.Ref != resumedWorker || report.Thread != mainThread || report.LarkRequestTrigger != original.ID {
				t.Fatalf("saved report: %+v", report)
			}
			if prompt := sp.deliveryPrompt(routerName, []*Trigger{report}, larkDelivery{}, false, 100); !strings.Contains(prompt, "Original Feishu request: #"+original.ID) {
				t.Fatalf("missing anchor in Router delivery: %s", prompt)
			}
			if shown, ok := sp.Show(original.ID, 0); !ok || !strings.Contains(shown, "thread: "+original.Thread) {
				t.Fatalf("missing reply thread in recall: %s", shown)
			}

			// A subsequent request or timer must not claim an earlier report.
			msg.ID, msg.Thread = "newer-message", tc.topic
			botReceive(t, peer, msg)
			sp.Ingest("timer", original.Thread, "timer", "unrelated timer", "", "", "timer-1")
			unanchored := sp.Ingest("worker", mainThread, "another-worker", "other report", "", "", "another-worker")
			reply := func(thread, ref string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				body := fmt.Sprintf(`{"text":"result","thread":%q,"re":%q}`, thread, "#"+ref)
				sp.s.superReply(rec, httptest.NewRequest(http.MethodPost, "/api/super/reply", strings.NewReader(body)))
				return rec
			}
			if rec := reply(mainThread, report.ID); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"entry"`) {
				t.Fatalf("local reply: %d %s", rec.Code, rec.Body)
			}
			if wrongThread != "" {
				if rec := reply(wrongThread, report.ID); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "outside this conversation") {
					t.Fatalf("cross-topic reply: %d %s", rec.Code, rec.Body)
				}
			}
			if rec := reply(original.Thread, unanchored.ID); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "outside this conversation") {
				t.Fatalf("unanchored report: %d %s", rec.Code, rec.Body)
			}
			if rec := reply(original.Thread, report.ID); rec.Code != http.StatusOK {
				t.Fatalf("Feishu reply: %d %s", rec.Code, rec.Body)
			}
			select {
			case sent := <-f.sends:
				if sent.Chat != tc.chat || sent.Kind != extproto.KindAnswer || sent.ReplyTo != original.Ref || sent.ReplyMode != tc.mode {
					t.Fatalf("sent message: %+v", sent)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("Feishu extension did not receive the reply")
			}
		})
	}
}
