package collie

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLegacySequencelessWatchDisconnectReportsNewRound(t *testing.T) {
	codex := "codex"
	machineID := "node-r4-legacy-watch"
	paneID := "w2:p1@" + machineID
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	t.Cleanup(func() {
		titles.Lock()
		delete(titles.by, machineID)
		titles.Unlock()
	})

	var (
		mu            sync.Mutex
		compSeq       uint64 = 6
		allowWatch    atomic.Bool
		watchCancelMu sync.Mutex
		watchCancel   context.CancelFunc
	)
	allowWatch.Store(true)

	dial := pipeHerdrDial(func(method string) (any, *HerdrError) {
		mu.Lock()
		seq := compSeq
		mu.Unlock()
		switch method {
		case "workspace.list":
			return map[string]any{"type": "workspace_list", "workspaces": []Workspace{{ID: "w2", Label: "legacy", Number: 2}}}, nil
		case "pane.list":
			return map[string]any{"type": "pane_list", "panes": []Pane{{ID: "w2:p1", WorkspaceID: "w2", Agent: &codex, AgentStatus: "done"}}}, nil
		case "agent.list":
			return map[string]any{"type": "agent_list", "agents": []Agent{{PaneID: "w2:p1", WorkspaceID: "w2", Agent: &codex, AgentStatus: "done", CompletionSeq: seq}}}, nil
		default:
			return nil, &HerdrError{Code: "unsupported", Message: method}
		}
	})
	localDial := pipeHerdrDial(func(method string) (any, *HerdrError) {
		switch method {
		case "workspace.list":
			return map[string]any{"type": "workspace_list", "workspaces": []Workspace{}}, nil
		case "pane.list":
			return map[string]any{"type": "pane_list", "panes": []Pane{}}, nil
		case "agent.list":
			return map[string]any{"type": "agent_list", "agents": []Agent{}}, nil
		default:
			return nil, &HerdrError{Code: "unsupported", Message: method}
		}
	})

	node := &Server{herdr: newHerdr("", machineID, dir), node: true}
	node.herdr.local.conn.dial = dial

	// Legacy node: strips seq/agent_seq & X-Collie-List-Seq from watch, returns 404 on /api/lists.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/watch":
			if !allowWatch.Load() {
				http.Error(w, "watch down", http.StatusServiceUnavailable)
				return
			}
			fl, _ := w.(http.Flusher)
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.WriteHeader(http.StatusOK)
			fl.Flush()
			streamCtx, cancel := context.WithCancel(r.Context())
			watchCancelMu.Lock()
			watchCancel = cancel
			watchCancelMu.Unlock()
			defer cancel()
			for {
				_, line := node.herdr.listsFrame(streamCtx)
				sc := bufio.NewScanner(bytes.NewReader(line))
				if sc.Scan() {
					var m map[string]json.RawMessage
					if json.Unmarshal(sc.Bytes(), &m) == nil {
						delete(m, "seq")
						delete(m, "agent_seq")
						stripped, _ := json.Marshal(m)
						if _, err := w.Write(append(stripped, '\n')); err != nil {
							return
						}
						fl.Flush()
					}
				}
				select {
				case <-streamCtx.Done():
					return
				case <-time.After(watchEvery):
				}
			}
		case "/api/titles":
			writeJSON(w, http.StatusOK, map[string]any{"sessions": map[string]paneSession{}})
		case nodeListsPath:
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	hubHerdr := newHerdr("", "hub", dir)
	hubHerdr.local.conn.dial = localDial
	mc := &Machine{
		ID: machineID, Name: machineID, Online: true,
		conn: &herdrConn{dial: dial},
		snap: &listSnap{},
		client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			r = r.Clone(r.Context())
			r.URL.Scheme = "http"
			r.URL.Host = srv.Listener.Addr().String()
			r.RequestURI = ""
			return http.DefaultTransport.RoundTrip(r)
		})},
	}
	hubHerdr.attach(mc)
	t.Cleanup(func() { hubHerdr.detach(machineID, nil) })

	watchCtx, stopWatch := context.WithCancel(context.Background())
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		hubHerdr.watch(watchCtx, mc)
	}()
	t.Cleanup(func() {
		stopWatch()
		watchCancelMu.Lock()
		if watchCancel != nil {
			watchCancel()
		}
		watchCancelMu.Unlock()
		<-watchDone
	})

	hub := &Server{
		herdr: hubHerdr, home: dir,
		sup:  &Super{db: db, st: &State{Workers: map[string]*Worker{}}},
		seen: seenPanes{now: func() time.Time { return time.Date(2026, 12, 8, 23, 50, 0, 0, time.UTC) }},
	}

	markSeen := func() {
		t.Helper()
		rec := httptest.NewRecorder()
		hub.seenPane(rec, httptest.NewRequest(http.MethodPost, "/api/seen", bytes.NewBufferString(`{"pane":"`+paneID+`"}`)))
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/seen = %d: %s", rec.Code, rec.Body)
		}
	}

	// 1. Sequence-less watch establishes round 6 and human marks seen.
	waitForWatchCache(t, mc.snap)
	ctx := t.Context()
	if st := hub.state(ctx); !st.OK || len(st.Agents) != 1 || st.Agents[0].Status != "done" {
		t.Fatalf("initial legacy watch state = %+v, want done", st)
	}
	markSeen()
	assertSeenRowState(t, db, paneID, "after legacy round 6 seen", 6, 1, 1)

	// 2. Drop watch while keeping raw RPC alive; wait for snap.clear().
	allowWatch.Store(false)
	watchCancelMu.Lock()
	if watchCancel != nil {
		watchCancel()
	}
	watchCancelMu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, ok := mc.snap.get("pane.list"); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("watch cache did not clear after disconnect")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 3. Round 7 finishes over raw RPC fallback; MUST report done and persist (7, 1, 0).
	mu.Lock()
	compSeq = 7
	mu.Unlock()
	st7 := hub.state(ctx)
	if !st7.OK || len(st7.Agents) != 1 || st7.Agents[0].Status != "done" {
		t.Fatalf("legacy RPC fallback round 7 state = %+v, want done", st7)
	}
	assertSeenRowState(t, db, paneID, "after legacy RPC round 7", 7, 1, 0)
	markSeen()
	assertSeenRowState(t, db, paneID, "after legacy round 7 seen", 7, 1, 1)

	// 4. Another round while watch stays down also reports done.
	mu.Lock()
	compSeq = 8
	mu.Unlock()
	st8 := hub.state(ctx)
	if !st8.OK || len(st8.Agents) != 1 || st8.Agents[0].Status != "done" {
		t.Fatalf("legacy RPC fallback round 8 state = %+v, want done", st8)
	}
	assertSeenRowState(t, db, paneID, "after legacy RPC round 8", 8, 1, 0)

	// 5. Watch reconnects with round 9 and advances cleanly past fallback watermarks.
	mu.Lock()
	compSeq = 9
	mu.Unlock()
	allowWatch.Store(true)
	waitForWatchCache(t, mc.snap)
	st9 := hub.state(ctx)
	if !st9.OK || len(st9.Agents) != 1 || st9.Agents[0].Status != "done" {
		t.Fatalf("legacy watch reconnect round 9 state = %+v, want done", st9)
	}
	assertSeenRowState(t, db, paneID, "after legacy watch reconnect round 9", 9, 1, 0)
}
