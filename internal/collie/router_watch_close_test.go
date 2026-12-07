package collie

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSuperStateLateWatchFrameAfterCloseNeverResurrectsRouter(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method string
		params map[string]any
	}{
		{name: "workspace_close", method: "workspace.close", params: map[string]any{"workspace_id": "old@node-a"}},
		{name: "pane_close", method: "pane.close", params: map[string]any{"pane_id": "old:p1@node-a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sp, _, _ := newPendingTestEnv(t)
			remoteHome := t.TempDir()
			sp.rsync.machine = "node-a"
			sp.rsync.dir = remoteHome
			sp.mu.Lock()
			sp.setRouterOn("node-a", "")
			sp.mu.Unlock()

			var remoteHasRouter atomic.Bool
			remoteHasRouter.Store(true)
			var remoteDelay atomic.Int64

			// Loopback HTTP watch stream feeding Hub's real watchOnce() loop.
			watchFrames := make(chan []byte, 4)
			watchFrameProcessed := make(chan struct{}, 4)
			watchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fl, ok := w.(http.Flusher)
				if !ok {
					http.Error(w, "no flusher", 500)
					return
				}
				w.Header().Set("Content-Type", "application/x-ndjson")
				w.WriteHeader(200)
				fl.Flush()
				for {
					select {
					case <-r.Context().Done():
						return
					case frame := <-watchFrames:
						_, _ = w.Write(frame)
						fl.Flush()
						select {
						case watchFrameProcessed <- struct{}{}:
						default:
						}
					}
				}
			}))
			t.Cleanup(watchSrv.Close)

			sp.s.herdr = newHerdr("", "test", sp.dir)
			sp.s.herdr.local.conn.dial = newFakeHerdr(t).dial
			addOnlineRemoteMachine(sp.s.herdr, "node-a", remoteHome, func(ctx context.Context) (net.Conn, error) {
				c1, c2 := net.Pipe()
				go func() {
					defer c2.Close()
					sc := bufio.NewScanner(c2)
					if !sc.Scan() {
						return
					}
					var req struct {
						ID     string `json:"id"`
						Method string `json:"method"`
					}
					_ = json.Unmarshal(sc.Bytes(), &req)
					if req.Method == "workspace.close" || req.Method == "pane.close" {
						remoteHasRouter.Store(false)
						resp, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
						_, _ = c2.Write(append(resp, '\n'))
						return
					}
					if d := time.Duration(remoteDelay.Load()); d > 0 {
						timer := time.NewTimer(d)
						select {
						case <-timer.C:
						case <-ctx.Done():
							timer.Stop()
							return
						}
					}
					agents := []map[string]any{}
					if remoteHasRouter.Load() {
						agents = append(agents, map[string]any{
							"pane_id": "old:p1", "workspace_id": "old", "cwd": remoteHome,
							"name": routerName, "agent": "claude", "agent_status": "working",
						})
					}
					resp, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{"agents": agents}})
					_, _ = c2.Write(append(resp, '\n'))
				}()
				return c1, nil
			})

			// Point node-a's watch client at the loopback watch server and start watchOnce.
			sp.s.herdr.mu.RLock()
			mc := sp.s.herdr.remote["node-a"]
			sp.s.herdr.mu.RUnlock()
			mc.client = &http.Client{
				Transport: &http.Transport{
					DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
						return (&net.Dialer{}).DialContext(ctx, network, watchSrv.Listener.Addr().String())
					},
				},
			}
			watchCtx, cancelWatch := context.WithCancel(t.Context())
			watchDone := make(chan struct{})
			go func() {
				defer close(watchDone)
				_ = sp.s.herdr.watchOnce(watchCtx, mc)
			}()
			t.Cleanup(func() {
				cancelWatch()
				<-watchDone
			})

			// Pre-serialize a watch frame sampled BEFORE close.
			staleLine, _ := json.Marshal(map[string]any{
				"agent.list": map[string]any{
					"agents": []map[string]any{{
						"pane_id": "old:p1", "workspace_id": "old", "cwd": remoteHome,
						"name": routerName, "agent": "claude", "agent_status": "working",
					}},
				},
			})
			staleLine = append(staleLine, '\n')

			// 1. Confirm Router running before close.
			if v := sp.s.superState(t.Context()); !v.Router.Alive || v.Router.PaneID != "old:p1@node-a" {
				t.Fatalf("warm Router = %+v, want alive old:p1@node-a", v.Router)
			}

			// 2. Close remote Router via workspace.close or pane.close and confirm direct list is empty.
			if err := sp.s.herdr.Call(t.Context(), tc.method, tc.params, nil); err != nil {
				t.Fatalf("%s failed: %v", tc.method, err)
			}
			if v := sp.s.superState(t.Context()); v.Router.Alive {
				t.Fatalf("after %s direct list should report asleep, got %+v", tc.method, v.Router)
			}

			// 3. Deliver the pre-close serialized watch frame late over HTTP watch.
			watchFrames <- staleLine
			<-watchFrameProcessed
			// Give watchOnce a moment to finish m.snap.set(lists).
			time.Sleep(40 * time.Millisecond)

			if _, ok := mc.snap.get("agent.list"); ok {
				t.Fatalf("late pre-close watch frame was wrongly installed into listSnap after %s", tc.method)
			}
			if v := sp.s.superState(t.Context()); v.Router.Alive || v.Router.PaneID != "" {
				t.Fatalf("late watch frame resurrected closed Router after %s: %+v", tc.method, v.Router)
			}

			// 4. Subsequent slow 2.2s list on node-a must also stay asleep (no resurrected cache fallback).
			remoteDelay.Store(int64(2200 * time.Millisecond))
			if v := sp.s.superState(t.Context()); v.Router.Alive || v.Router.PaneID != "" {
				t.Fatalf("timeout fallback resurrected closed Router after %s: %+v", tc.method, v.Router)
			}
		})
	}
}

func TestSuperStateClosingUnrelatedLocalPanePreservesRemoteRouter(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)
	remoteHome := t.TempDir()
	sp.rsync.machine = "node-a"
	sp.rsync.dir = remoteHome
	sp.mu.Lock()
	sp.setRouterOn("node-a", "")
	sp.mu.Unlock()

	sp.s.herdr = newHerdr("", "test", sp.dir)
	sp.s.herdr.local.conn.dial = func(ctx context.Context) (net.Conn, error) {
		c1, c2 := net.Pipe()
		go func() {
			defer c2.Close()
			sc := bufio.NewScanner(c2)
			if !sc.Scan() {
				return
			}
			var req struct {
				ID     string `json:"id"`
				Method string `json:"method"`
			}
			_ = json.Unmarshal(sc.Bytes(), &req)
			result := map[string]any{}
			if req.Method == "agent.list" {
				result["agents"] = []any{}
			}
			resp, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": result})
			_, _ = c2.Write(append(resp, '\n'))
		}()
		return c1, nil
	}
	addOnlineRemoteMachine(sp.s.herdr, "node-a", remoteHome, func(ctx context.Context) (net.Conn, error) {
		c1, c2 := net.Pipe()
		go func() {
			defer c2.Close()
			sc := bufio.NewScanner(c2)
			if !sc.Scan() {
				return
			}
			var req struct {
				ID     string `json:"id"`
				Method string `json:"method"`
			}
			_ = json.Unmarshal(sc.Bytes(), &req)
			if req.Method == "agent.list" {
				t.Errorf("expected fresh remote watch snapshot for agent.list, got live RPC")
			}
			resp, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
			_, _ = c2.Write(append(resp, '\n'))
		}()
		return c1, nil
	})

	// Populate a fresh remote watch snapshot containing running Router old:p1@node-a.
	remoteSnap, _ := json.Marshal(map[string]any{
		"agents": []map[string]any{{
			"pane_id": "old:p1@node-a", "workspace_id": "old@node-a", "cwd": remoteHome,
			"name": routerName, "agent": "claude", "agent_status": "working",
		}},
	})
	sp.s.herdr.mu.RLock()
	mc := sp.s.herdr.remote["node-a"]
	sp.s.herdr.mu.RUnlock()
	mc.snap.set(map[string]json.RawMessage{"agent.list": remoteSnap})

	// Close an unrelated pane on Hub local machine ("").
	if err := sp.s.herdr.Call(t.Context(), "pane.close", map[string]any{"pane_id": "other:p9"}, nil); err != nil {
		t.Fatalf("local pane.close failed: %v", err)
	}

	// Remote Router must remain alive/working from its unaffected watch snapshot across repeated reads.
	for i := range 2 {
		v := sp.s.superState(t.Context())
		if !v.Router.Alive || v.Router.Status != "working" || v.Router.PaneID != "old:p1@node-a" {
			t.Fatalf("read %d after unrelated local pane.close misreported remote Router: %+v", i, v.Router)
		}
	}
}
