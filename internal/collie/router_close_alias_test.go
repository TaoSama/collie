package collie

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type shiftedMockWorkspace struct {
	id    string
	panes []string
}

type shiftedHerdrMock struct {
	mu             sync.Mutex
	home           string
	workspaces     []*shiftedMockWorkspace
	routerPane     string
	supportGet     bool
	omitNumber     bool
	supportList    bool
	eofNextPaneGet atomic.Bool
	closedCalls    []string
	delay          atomic.Int64
	holdFirst      chan struct{}
	firstIn        chan struct{}
	firstHeld      atomic.Bool
}

func newShiftedHerdrMock(home string) *shiftedHerdrMock {
	return &shiftedHerdrMock{
		home:        home,
		supportGet:  true,
		supportList: true,
		workspaces: []*shiftedMockWorkspace{
			{id: "w2", panes: []string{"w2:p1"}},
			{id: "w3", panes: []string{"w3:p1"}},
		},
		routerPane: "w2:p1",
	}
}

func (m *shiftedHerdrMock) resolveWSLocked(id string) (*shiftedMockWorkspace, int) {
	for i, w := range m.workspaces {
		if w.id == id {
			return w, i
		}
	}
	if n, ok := parseHerdrWorkspaceIndex(id); ok && n <= len(m.workspaces) {
		return m.workspaces[n-1], n - 1
	}
	return nil, -1
}

// resolvePaneLocked matches Herdr 0.9.5 semantics: workspace aliases are
// positional ("1", "+1", "01", "w_1"), while hyphenated pane suffixes ("w2-2",
// "+1-2", "w_1-2", "w2-+2") address the stable public pane number ("p2").
func (m *shiftedHerdrMock) resolvePaneLocked(id string) (*shiftedMockWorkspace, string, int) {
	for _, w := range m.workspaces {
		for pi, p := range w.panes {
			if p == id {
				return w, p, pi
			}
		}
	}
	if wsPart, pPart, ok := strings.Cut(id, ":"); ok && wsPart != "" && pPart != "" {
		if len(pPart) < 2 || pPart[0] != 'p' || !isCanonicalUint(pPart[1:]) {
			return nil, "", -1
		}
		if w, _ := m.resolveWSLocked(wsPart); w != nil {
			want := w.id + ":" + pPart
			for pi, p := range w.panes {
				if p == want {
					return w, p, pi
				}
			}
		}
		return nil, "", -1
	}
	if wsPart, numStr, ok := strings.Cut(id, "-"); ok && wsPart != "" {
		paneNum, ok := parseHerdrPositiveUint(numStr)
		if !ok {
			return nil, "", -1
		}
		if w, _ := m.resolveWSLocked(wsPart); w != nil {
			want := w.id + ":p" + strconv.Itoa(paneNum)
			for pi, p := range w.panes {
				if p == want {
					return w, p, pi
				}
			}
		}
	}
	return nil, "", -1
}

func (m *shiftedHerdrMock) hasRouterLocked() (string, string, bool) {
	for _, w := range m.workspaces {
		for _, p := range w.panes {
			if p == m.routerPane {
				return w.id, p, true
			}
		}
	}
	return "", "", false
}

func (m *shiftedHerdrMock) remainingPanes() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, w := range m.workspaces {
		out = append(out, w.panes...)
	}
	return out
}

func (m *shiftedHerdrMock) dial(ctx context.Context) (net.Conn, error) {
	c1, c2 := net.Pipe()
	go func() {
		defer c2.Close()
		sc := bufio.NewScanner(c2)
		if !sc.Scan() {
			return
		}
		var req struct {
			ID     string         `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.Unmarshal(sc.Bytes(), &req)
		writeOK := func(res any) {
			b, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": res})
			_, _ = c2.Write(append(b, '\n'))
		}
		writeErr := func(code, msg string) {
			b, _ := json.Marshal(map[string]any{"id": req.ID, "error": map[string]any{"code": code, "message": msg}})
			_, _ = c2.Write(append(b, '\n'))
		}
		switch req.Method {
		case "workspace.get":
			m.mu.Lock()
			if !m.supportGet {
				m.mu.Unlock()
				writeErr("unknown_method", "unsupported")
				return
			}
			id, _ := req.Params["workspace_id"].(string)
			w, idx := m.resolveWSLocked(id)
			m.mu.Unlock()
			if w == nil {
				writeErr("workspace_not_found", "workspace "+id+" not found")
				return
			}
			writeOK(map[string]any{"workspace": map[string]any{"workspace_id": w.id, "number": idx + 1}})
		case "pane.get":
			if m.eofNextPaneGet.CompareAndSwap(true, false) {
				return // close c2 immediately to deliver io.EOF
			}
			m.mu.Lock()
			if !m.supportGet {
				m.mu.Unlock()
				writeErr("unknown_method", "unsupported")
				return
			}
			id, _ := req.Params["pane_id"].(string)
			w, p, _ := m.resolvePaneLocked(id)
			m.mu.Unlock()
			if w == nil {
				writeErr("pane_not_found", "pane "+id+" not found")
				return
			}
			writeOK(map[string]any{"pane": map[string]any{"pane_id": p, "workspace_id": w.id}})
		case "workspace.list":
			m.mu.Lock()
			if !m.supportList {
				m.mu.Unlock()
				writeErr("unknown_method", "unsupported")
				return
			}
			out := make([]map[string]any, 0, len(m.workspaces))
			for i, w := range m.workspaces {
				item := map[string]any{"workspace_id": w.id}
				if !m.omitNumber {
					item["number"] = i + 1
				}
				out = append(out, item)
			}
			m.mu.Unlock()
			writeOK(map[string]any{"workspaces": out})
		case "pane.list":
			m.mu.Lock()
			if !m.supportList {
				m.mu.Unlock()
				writeErr("unknown_method", "unsupported")
				return
			}
			out := []map[string]any{}
			for _, w := range m.workspaces {
				for _, p := range w.panes {
					out = append(out, map[string]any{"pane_id": p, "workspace_id": w.id})
				}
			}
			m.mu.Unlock()
			writeOK(map[string]any{"panes": out})
		case "workspace.close":
			m.mu.Lock()
			id, _ := req.Params["workspace_id"].(string)
			closeGroup, _ := req.Params["close_group"].(bool)
			w, idx := m.resolveWSLocked(id)
			if w == nil {
				m.mu.Unlock()
				writeErr("workspace_not_found", "workspace "+id+" not found")
				return
			}
			m.closedCalls = append(m.closedCalls, "workspace.close:"+id)
			if closeGroup {
				m.workspaces = nil
			} else {
				m.workspaces = append(m.workspaces[:idx], m.workspaces[idx+1:]...)
			}
			m.mu.Unlock()
			writeOK(map[string]any{"type": "ok"})
		case "pane.close":
			m.mu.Lock()
			id, _ := req.Params["pane_id"].(string)
			w, _, pi := m.resolvePaneLocked(id)
			if w == nil {
				m.mu.Unlock()
				writeErr("pane_not_found", "pane "+id+" not found")
				return
			}
			m.closedCalls = append(m.closedCalls, "pane.close:"+id)
			w.panes = append(w.panes[:pi], w.panes[pi+1:]...)
			m.mu.Unlock()
			writeOK(map[string]any{"type": "ok"})
		case "agent.list":
			m.mu.Lock()
			wsID, paneID, alive := m.hasRouterLocked()
			hold := m.holdFirst
			firstIn := m.firstIn
			m.mu.Unlock()
			if hold != nil && m.firstHeld.CompareAndSwap(false, true) {
				close(firstIn)
				select {
				case <-hold:
				case <-ctx.Done():
					return
				}
			}
			if d := time.Duration(m.delay.Load()); d > 0 {
				timer := time.NewTimer(d)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					return
				}
			}
			agents := []map[string]any{}
			if alive {
				agents = append(agents, map[string]any{
					"pane_id": paneID, "workspace_id": wsID, "cwd": m.home,
					"name": routerName, "agent": "claude", "agent_status": "working",
				})
			}
			writeOK(map[string]any{"agents": agents})
		default:
			writeOK(map[string]any{})
		}
	}()
	return c1, nil
}

func setupShiftedAliasEnv(t *testing.T, mock *shiftedHerdrMock) *Super {
	t.Helper()
	sp, _, _ := newPendingTestEnv(t)
	sp.rsync.machine = "node-a"
	sp.rsync.dir = mock.home
	sp.mu.Lock()
	sp.setRouterOn("node-a", "")
	sp.mu.Unlock()
	sp.s.herdr = newHerdr("", "test", sp.dir)
	sp.s.herdr.local.conn.dial = newFakeHerdr(t).dial
	addOnlineRemoteMachine(sp.s.herdr, "node-a", mock.home, mock.dial)
	if v := sp.s.superState(t.Context()); !v.Router.Alive || v.Router.PaneID != mock.routerPane+"@node-a" {
		t.Fatalf("warm router = %+v, want alive %s@node-a", v.Router, mock.routerPane)
	}
	return sp
}

func TestSuperStateShiftedNumericWorkspaceCloseAfterDeletingW1(t *testing.T) {
	for _, tc := range []struct {
		name      string
		method    string
		params    map[string]any
		wantCall  string
		wantAlive bool
	}{
		{name: "ws_1_closes_w2", method: "workspace.close", params: map[string]any{"workspace_id": "1@node-a"}, wantCall: "workspace.close:w2", wantAlive: false},
		{name: "ws_+1_closes_w2", method: "workspace.close", params: map[string]any{"workspace_id": "+1@node-a"}, wantCall: "workspace.close:w2", wantAlive: false},
		{name: "ws_w_1_closes_w2", method: "workspace.close", params: map[string]any{"workspace_id": "w_1@node-a"}, wantCall: "workspace.close:w2", wantAlive: false},
		{name: "ws_01_closes_w2", method: "workspace.close", params: map[string]any{"workspace_id": "01@node-a"}, wantCall: "workspace.close:w2", wantAlive: false},
		{name: "pane_+1:p1_closes_w2_p1", method: "pane.close", params: map[string]any{"pane_id": "+1:p1@node-a"}, wantCall: "pane.close:w2:p1", wantAlive: false},
		{name: "pane_w_1:p1_closes_w2_p1", method: "pane.close", params: map[string]any{"pane_id": "w_1:p1@node-a"}, wantCall: "pane.close:w2:p1", wantAlive: false},
		{name: "ws_2_closes_w3_preserves_w2", method: "workspace.close", params: map[string]any{"workspace_id": "2@node-a"}, wantCall: "workspace.close:w3", wantAlive: true},
		{name: "ws_+2_closes_w3_preserves_w2", method: "workspace.close", params: map[string]any{"workspace_id": "+2@node-a"}, wantCall: "workspace.close:w3", wantAlive: true},
		{name: "ws_w_2_closes_w3_preserves_w2", method: "workspace.close", params: map[string]any{"workspace_id": "w_2@node-a"}, wantCall: "workspace.close:w3", wantAlive: true},
		{name: "pane_w_2:p1_closes_w3_p1_preserves_w2", method: "pane.close", params: map[string]any{"pane_id": "w_2:p1@node-a"}, wantCall: "pane.close:w3:p1", wantAlive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mock := newShiftedHerdrMock(t.TempDir())
			sp := setupShiftedAliasEnv(t, mock)

			mock.mu.Lock()
			mock.holdFirst = make(chan struct{})
			mock.firstIn = make(chan struct{})
			mock.mu.Unlock()
			inflightDone := make(chan superView, 1)
			go func() { inflightDone <- sp.s.superState(t.Context()) }()
			select {
			case <-mock.firstIn:
			case <-time.After(2 * time.Second):
				t.Fatal("in-flight agent.list did not start")
			}

			if err := sp.s.herdr.Call(t.Context(), tc.method, tc.params, nil); err != nil {
				t.Fatalf("%s(%v) failed: %v", tc.method, tc.params, err)
			}
			sp.mu.Lock()
			_, stillCached := sp.cachedRouterLiveLocked(time.Now())
			sp.mu.Unlock()
			if stillCached != tc.wantAlive {
				t.Fatalf("after %s(%v) cachedRouterLive=%v, want %v", tc.method, tc.params, stillCached, tc.wantAlive)
			}
			close(mock.holdFirst)

			inFlight := <-inflightDone
			if inFlight.Router.Alive != tc.wantAlive {
				t.Fatalf("in-flight router after %s(%v) = %+v, want alive=%v", tc.method, tc.params, inFlight.Router, tc.wantAlive)
			}
			mock.delay.Store(int64(2200 * time.Millisecond))
			afterTimeout := sp.s.superState(t.Context())
			if afterTimeout.Router.Alive != tc.wantAlive {
				t.Fatalf("2.2s timeout router after %s(%v) = %+v, want alive=%v", tc.method, tc.params, afterTimeout.Router, tc.wantAlive)
			}
			mock.mu.Lock()
			gotCalls := append([]string(nil), mock.closedCalls...)
			mock.mu.Unlock()
			if len(gotCalls) != 1 || gotCalls[0] != tc.wantCall {
				t.Fatalf("closedCalls = %v, want [%s]", gotCalls, tc.wantCall)
			}
		})
	}
}

func TestSuperStatePaneHoleEOFListFallbackNeverClosesWrongPane(t *testing.T) {
	// w2 has [w2:p3, w2:p2] (p1 deleted, reverse list order as seen in Herdr 0.9.5).
	for _, tc := range []struct {
		name       string
		paneArg    string
		routerPane string
		wantErr    bool
		wantAlive  bool
		wantKept   []string
		wantGone   string
	}{
		{name: "w2-2_closes_p2_keeps_p3_router", paneArg: "w2-2@node-a", routerPane: "w2:p3", wantAlive: true, wantKept: []string{"w2:p3", "w3:p1"}, wantGone: "w2:p2"},
		{name: "w2-2_closes_p2_router_keeps_p3", paneArg: "w2-2@node-a", routerPane: "w2:p2", wantAlive: false, wantKept: []string{"w2:p3", "w3:p1"}, wantGone: "w2:p2"},
		{name: "w_1-2_closes_p2_keeps_p3_router", paneArg: "w_1-2@node-a", routerPane: "w2:p3", wantAlive: true, wantKept: []string{"w2:p3", "w3:p1"}, wantGone: "w2:p2"},
		{name: "+1-2_closes_p2_router_keeps_p3", paneArg: "+1-2@node-a", routerPane: "w2:p2", wantAlive: false, wantKept: []string{"w2:p3", "w3:p1"}, wantGone: "w2:p2"},
		{name: "w2-1_missing_p1_returns_not_found_keeps_both", paneArg: "w2-1@node-a", routerPane: "w2:p2", wantErr: true, wantAlive: true, wantKept: []string{"w2:p3", "w2:p2", "w3:p1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mock := newShiftedHerdrMock(t.TempDir())
			mock.workspaces[0].panes = []string{"w2:p3", "w2:p2"}
			mock.routerPane = tc.routerPane
			sp := setupShiftedAliasEnv(t, mock)

			mock.eofNextPaneGet.Store(true)
			err := sp.s.herdr.Call(t.Context(), "pane.close", map[string]any{"pane_id": tc.paneArg}, nil)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("pane.close(%s) = nil, want pane_not_found", tc.paneArg)
				}
			} else if err != nil {
				t.Fatalf("pane.close(%s) failed: %v", tc.paneArg, err)
			}

			remaining := mock.remainingPanes()
			for _, p := range tc.wantKept {
				if !slices.Contains(remaining, p) {
					t.Fatalf("pane %s was wrongly closed; remaining = %v", p, remaining)
				}
			}
			if tc.wantGone != "" && slices.Contains(remaining, tc.wantGone) {
				t.Fatalf("pane %s was not closed; remaining = %v", tc.wantGone, remaining)
			}
			// List fallback is non-authoritative, so Hub must not rewrite pane_id on close.
			if !tc.wantErr {
				rawLocal, _ := split(tc.paneArg)
				mock.mu.Lock()
				gotCalls := append([]string(nil), mock.closedCalls...)
				mock.mu.Unlock()
				if len(gotCalls) != 1 || gotCalls[0] != "pane.close:"+rawLocal {
					t.Fatalf("closedCalls = %v, want [pane.close:%s]", gotCalls, rawLocal)
				}
			}

			mock.delay.Store(int64(2200 * time.Millisecond))
			v := sp.s.superState(t.Context())
			if v.Router.Alive != tc.wantAlive {
				t.Fatalf("after pane.close(%s) router = %+v, want alive=%v", tc.paneArg, v.Router, tc.wantAlive)
			}
		})
	}
}

func TestSuperStateNumericCloseListFallbackWithoutGet(t *testing.T) {
	for _, tc := range []struct {
		name       string
		method     string
		params     map[string]any
		omitNumber bool
		noList     bool
		wantAlive  bool
	}{
		{name: "ws_list_with_number_closes_w2", method: "workspace.close", params: map[string]any{"workspace_id": "1@node-a"}, wantAlive: false},
		{name: "ws_list_with_number_closes_w3_preserves_w2", method: "workspace.close", params: map[string]any{"workspace_id": "2@node-a"}, wantAlive: true},
		{name: "ws_list_w_1_closes_w2", method: "workspace.close", params: map[string]any{"workspace_id": "w_1@node-a"}, wantAlive: false},
		{name: "ws_list_positional_without_number_preserves_w2", method: "workspace.close", params: map[string]any{"workspace_id": "+2@node-a"}, omitNumber: true, wantAlive: true},
		{name: "pane_list_1-1_closes_w2_p1", method: "pane.close", params: map[string]any{"pane_id": "1-1@node-a"}, wantAlive: false},
		{name: "pane_list_2:p1_preserves_w2_p1", method: "pane.close", params: map[string]any{"pane_id": "2:p1@node-a"}, wantAlive: true},
		{name: "unresolvable_alias_without_get_or_list_invalidates_safely", method: "workspace.close", params: map[string]any{"workspace_id": "1@node-a"}, noList: true, wantAlive: false},
		{name: "close_group_invalidates_target_machine_safely", method: "workspace.close", params: map[string]any{"workspace_id": "w3@node-a", "close_group": true}, wantAlive: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mock := newShiftedHerdrMock(t.TempDir())
			mock.supportGet = false
			mock.omitNumber = tc.omitNumber
			mock.supportList = !tc.noList
			sp := setupShiftedAliasEnv(t, mock)

			if err := sp.s.herdr.Call(t.Context(), tc.method, tc.params, nil); err != nil {
				t.Fatalf("%s(%v) failed: %v", tc.method, tc.params, err)
			}
			sp.mu.Lock()
			_, stillCached := sp.cachedRouterLiveLocked(time.Now())
			sp.mu.Unlock()
			if stillCached != tc.wantAlive {
				t.Fatalf("after %s(%v) cachedRouterLive=%v, want %v", tc.method, tc.params, stillCached, tc.wantAlive)
			}
			mock.delay.Store(int64(2200 * time.Millisecond))
			v := sp.s.superState(t.Context())
			if v.Router.Alive != tc.wantAlive {
				t.Fatalf("after %s(%v) router = %+v, want alive=%v", tc.method, tc.params, v.Router, tc.wantAlive)
			}
		})
	}
}
