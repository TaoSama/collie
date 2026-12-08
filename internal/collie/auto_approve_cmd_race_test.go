package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func wrapHerdrDial(sp *Super, f *fakeHerdr, intercept func(method string, params map[string]any) (dropAfterHandle bool)) {
	sp.s.herdr.local.conn.dial = func(context.Context) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			var req struct {
				ID     string         `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if err := json.NewDecoder(server).Decode(&req); err != nil {
				return
			}
			drop := intercept(req.Method, req.Params)
			resp := map[string]any{"id": req.ID}
			out, err := f.handle(req.Method, req.Params)
			if err == errHangUp || drop {
				return
			}
			if err != nil {
				resp["error"] = err
			} else {
				resp["result"] = out
			}
			json.NewEncoder(server).Encode(resp)
		}()
		return client, nil
	}
}

// TestAutoApproveCommandStopsWhenPausedDuringSecondRead verifies P1 #2:
// saving Paused=true (or AutoApproveCommand=false) via superSaveSettings while
// submitDialog's re-read is in flight must abort before chooseDialog sends keys.
func TestAutoApproveCommandStopsWhenPausedDuringSecondRead(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Settings)
	}{
		{"paused during read", func(s *Settings) { s.Paused = true }},
		{"disabled during read", func(s *Settings) { s.AutoApproveCommand = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			pane := f.add("w1", "cmd", "worker-cmd", "agy", "/")
			f.panes[pane].screen, f.panes[pane].status = agyCommandDialog, "blocked"
			w := &Worker{Name: "worker-cmd", Kind: "agy", Thread: mainThread, PaneID: pane, Status: "blocked"}
			sp.st.Workers[w.Name] = w
			sp.st.Settings.AutoApproveCommand = true

			inSecondRead := make(chan struct{})
			releaseRead := make(chan struct{})
			var reads atomic.Int32
			wrapHerdrDial(sp, f, func(method string, params map[string]any) bool {
				if method == "pane.read" && params["pane_id"] == pane && reads.Add(1) == 2 {
					close(inSecondRead)
					<-releaseRead
				}
				return false
			})

			done := make(chan struct{})
			go func() {
				defer close(done)
				sp.workerDialog(context.Background(), w)
			}()

			<-inSecondRead
			cur := sp.settings()
			tc.mutate(&cur)
			body, _ := json.Marshal(map[string]any{"settings": cur})
			rec := httptest.NewRecorder()
			sp.s.superSaveSettings(rec, httptest.NewRequest(http.MethodPost, "/api/super/settings", bytes.NewReader(body)))
			if rec.Code != http.StatusOK {
				t.Fatalf("save settings status %d: %s", rec.Code, rec.Body.String())
			}
			close(releaseRead)
			<-done

			f.mu.Lock()
			keys := slices.Clone(f.panes[pane].sentKeys)
			f.mu.Unlock()
			if len(keys) != 0 {
				t.Fatalf("expected zero keys sent after %s, got %v", tc.name, keys)
			}
		})
	}
}

// TestAutoApproveCommandLostReceiptDoesNotDoubleSubmit verifies P1 #3:
// if keys are written and herdr closes the socket (EOF) before the receipt arrives,
// expiring dialogRedraw must not send option 2 a second time and leaves it to the human.
func TestAutoApproveCommandLostReceiptDoesNotDoubleSubmit(t *testing.T) {
	sp, f, w, _ := decisionTestSuper(t)
	f.panes[w.PaneID].screen = agyCommandDialog
	sp.st.Settings.AutoApproveCommand = true

	var sentCount atomic.Int32
	wrapHerdrDial(sp, f, func(method string, params map[string]any) bool {
		if method == "pane.send_keys" && params["pane_id"] == w.PaneID {
			sentCount.Add(1)
			return true // close connection after keys are recorded (EOF lost receipt)
		}
		return false
	})

	ctx := context.Background()
	sp.workerDialog(ctx, w)

	// Simulate dialogRedraw expiring while the same screen is still visible.
	sp.mu.Lock()
	w.Status = "blocked"
	delete(sp.lastAnswer, w.PaneID)
	sp.mu.Unlock()
	sp.s.dialogs.mu.Lock()
	delete(sp.s.dialogs.panes, w.PaneID)
	sp.s.dialogs.mu.Unlock()

	sp.workerDialog(ctx, w)

	f.mu.Lock()
	keys := slices.Clone(f.panes[w.PaneID].sentKeys)
	f.mu.Unlock()
	if sentCount.Load() != 1 || !slices.Equal(keys, []string{"down", "enter"}) {
		t.Fatalf("lost receipt caused duplicate submit: attempts=%d keys=%v", sentCount.Load(), keys)
	}
	sp.mu.Lock()
	ask := sp.lastAskLocked(w.PaneID)
	sp.mu.Unlock()
	if ask == nil {
		t.Fatal("expected fallback human DialogAsk after unknown-outcome error")
	}
}

// TestAutoApproveOtherPanesDoesNotUnfoldCodexQueuedQuestion verifies P1 #5:
// scanning blocked non-worker panes must use a read-only detection probe and
// never send shift+left to expand a collapsed Codex queued question.
func TestAutoApproveOtherPanesDoesNotUnfoldCodexQueuedQuestion(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	sp.st.Settings.AutoApproveCommand = true

	queued := readDialogFixture(t, "codex-question-queued")
	pane := f.add("w2", "codex-1", "codex-1", "codex", "/tmp/work")
	f.panes[pane].screen = queued
	f.panes[pane].unfolded = readDialogFixture(t, "codex-question-expanded")
	f.panes[pane].status = "blocked"

	kind := "codex"
	name := "codex-1"
	list := []Agent{{PaneID: pane, Name: &name, Agent: &kind, AgentStatus: "blocked"}}
	sp.autoApproveOtherPanes(context.Background(), list, "")

	f.mu.Lock()
	keys := slices.Clone(f.panes[pane].sentKeys)
	f.mu.Unlock()
	if len(keys) != 0 {
		t.Fatalf("collapsed Codex question must not be unfolded, got keys=%v", keys)
	}
}

// TestAutoApproveCommandSlowRedrawNoCardOrExtraTrigger verifies P1 #4 under concurrency:
// repeated blocked ticks after a confirmed success must keep 0 chat entries and 1 trigger.
func TestAutoApproveCommandSlowRedrawNoCardOrExtraTrigger(t *testing.T) {
	sp, f, w, _ := decisionTestSuper(t)
	f.panes[w.PaneID].screen = agyCommandDialog
	sp.st.Settings.AutoApproveCommand = true
	ctx := context.Background()

	sp.workerDialog(ctx, w)

	var wg sync.WaitGroup
	for range 4 {
		sp.mu.Lock()
		w.Status = "blocked"
		delete(sp.lastAnswer, w.PaneID)
		sp.mu.Unlock()
		sp.s.dialogs.mu.Lock()
		delete(sp.s.dialogs.panes, w.PaneID)
		sp.s.dialogs.mu.Unlock()
		wg.Go(func() { sp.workerDialog(ctx, w) })
	}
	wg.Wait()

	f.mu.Lock()
	keys := slices.Clone(f.panes[w.PaneID].sentKeys)
	f.mu.Unlock()
	if !slices.Equal(keys, []string{"down", "enter"}) {
		t.Fatalf("expected single submission, got %v", keys)
	}
	sp.mu.Lock()
	entries, triggers := len(sp.st.Entries), len(sp.st.Triggers)
	sp.mu.Unlock()
	if entries != 0 || triggers != 1 {
		t.Fatalf("slow redraw created extra records: entries=%d triggers=%d", entries, triggers)
	}
}
