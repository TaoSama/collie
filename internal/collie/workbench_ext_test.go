package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
	"github.com/TaoSama/collie/web"
)

func TestWorkbenchExtensionLifecycle(t *testing.T) {
	sp, host, dir := newExtTestHub(t)
	turnOnWorkbench(t, host)
	wb := newWorkbench(sp.db, dir, filepath.Join(dir, "router"))
	sp.wb, wb.ext = wb, host
	sp.s.token = "fixture"
	sp.s.web = web.FS
	sp.s.auths = newAuth(sp.db, "fixture")
	code, _ := sp.s.auths.newCode("browser")
	_, viewer, err := sp.s.auths.redeem(code, "browser", "fixture browser", "")
	if err != nil {
		t.Fatal(err)
	}

	m := fakeManifest("fixture", "actions")
	m.Contributes.Connector.Capabilities = []string{"status"}
	m.Contributes.Connector.Actions = nil
	m.Contributes.Workbench = []json.RawMessage{
		json.RawMessage(`{"id":"panel","title":"Sample","capabilities":["render","read","action"],"sensitive":true}`),
		json.RawMessage(`{"id":"future","title":"Future","capabilities":["render"],"version":2}`),
	}
	if err := m.validate(); err != nil {
		t.Fatal(err)
	}

	client, program := net.Pipe()
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
		if err := program.Close(); err != nil {
			t.Error(err)
		}
	})
	var mu sync.Mutex
	revision := "a"
	purpose := make(chan string, 3)
	peer := extproto.NewPeer(client, client, "h", nil, nil)
	fixture := extproto.NewPeer(program, program, "p", func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		switch method {
		case extproto.MWorkbenchRender:
			return extproto.WorkbenchView{Version: 1, Sections: []extproto.WorkbenchSection{{Title: "<section>", Rows: []extproto.WorkbenchRow{
				{Kind: "metric", Label: "<sample>", Value: "1", Trend: []float64{0, 1}, Action: &extproto.WorkbenchButton{ID: "update", Label: "Update"}},
				{Kind: "unknown", Label: "drop"},
			}}}}, nil
		case extproto.MWorkbenchRead:
			var req extproto.WorkbenchReadRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			purpose <- req.Purpose
			return extproto.WorkbenchRead{Markdown: "**Summary**", DataAt: time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)}, nil
		case extproto.MWorkbenchAction:
			var req extproto.WorkbenchActionRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			mu.Lock()
			defer mu.Unlock()
			if req.Phase == "prepare" {
				return extproto.WorkbenchPreview{Title: "Review", Detail: "Sample A → B", Expected: revision}, nil
			}
			if req.Phase != "execute" || req.Expected != revision || req.OperationID == "" {
				return nil, fmt.Errorf("stale state")
			}
			revision += "b"
			return extproto.WorkbenchActionResult{Message: "Observed B"}, nil
		default:
			return nil, extproto.Errorf(extproto.ErrUnknownMethod, "%s", method)
		}
	}, nil)
	serve := func(p *extproto.Peer) {
		if err := p.Serve(t.Context()); err != nil && !extproto.IsCode(err, extproto.ErrClosed) && t.Context().Err() == nil {
			t.Error(err)
		}
	}
	go serve(peer)
	go serve(fixture)
	run := &extRun{man: m, peer: peer, proc: extProcState{State: extRunning}}
	host.mu.Lock()
	host.cat[m.ID], host.sets[m.ID], host.runs[m.ID] = m, ExtSetting{ID: m.ID, Enabled: true}, run
	host.mu.Unlock()

	mux := http.NewServeMux()
	sp.s.wbRoutes(mux)
	request := func(method, path, body, cookie, site, origin, nonce string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://hub.test"+path, bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer fixture")
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
			if nonce != "" {
				req.AddCookie(&http.Cookie{Name: wbActionCookie, Value: nonce})
			}
			if site != "" {
				req.Header.Set("Sec-Fetch-Site", site)
			}
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	call := func(method, path, body, cookie string) *httptest.ResponseRecorder {
		return request(method, path, body, cookie, "same-origin", "http://hub.test", "browser-a")
	}
	check := func(w *httptest.ResponseRecorder, status int, contains string) {
		t.Helper()
		if w.Code != status || !strings.Contains(w.Body.String(), contains) {
			t.Fatalf("got %d %s, expected %d with %q", w.Code, w.Body.String(), status, contains)
		}
	}
	key := "fixture:panel"
	id := wbExtensionID(key)
	path := "/api/wb/" + id
	check(call("GET", "/api/wb", "", ""), 200, key)
	layout := fmt.Sprintf(`{"groups":[{"id":"fav","title":"Fav"}],"modules":[{"id":"%s","kind":"extension","extension":"%s","group":"fav","share":"keep"}]}`, id, key)
	check(call("POST", "/api/wb", layout, ""), 200, "Sample")
	stored := newWorkbench(wb.db, dir, wb.router).config().Modules[0]
	if stored.Title != "" || stored.Extension != key {
		t.Fatalf("stored layout: %+v", stored)
	}
	check(call("GET", path+"/render", "", ""), 200, `\u003csample\u003e`)
	read := "/api/super/wb/read/" + id
	check(call("GET", read, "", ""), 200, "**Summary**")
	check(call("GET", read+"?human=1", "", ""), 200, "2026-01-02T03:04:00Z")
	if err := wb.snapshot(t.Context(), stored, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"agent", "human", "snapshot"} {
		select {
		case got := <-purpose:
			if got != want {
				t.Fatalf("read purpose %s, want %s", got, want)
			}
		default:
			t.Fatalf("missing read purpose %s", want)
		}
	}
	sp.mu.Lock()
	sp.st.Workers["outer"] = &Worker{Name: "outer", PaneID: "worker-pane", Thread: extThreadPrefix + "fixture"}
	sp.mu.Unlock()
	check(call("GET", "/api/super/wb/ls?pane=worker-pane", "", ""), 200, `"modules":[]`)
	check(call("GET", read+"?pane=worker-pane", "", ""), 403, "敏感")
	check(call("POST", path+"/prepare", `{"action":"update"}`, ""), 403, "Collie")
	check(call("POST", path+"/prepare", `{"action":"missing"}`, "fixture"), 409, "不可用")
	check(request("POST", path+"/prepare", `{"action":"update"}`, "fixture", "same-site", "http://neighbor.test", "browser-a"), 403, "Collie")
	check(request("POST", path+"/prepare", `{"action":"update"}`, "fixture", "", "https://hub.test", "browser-a"), 403, "Collie")
	lan := request("POST", path+"/prepare", `{"action":"update"}`, "fixture", "", "http://hub.test", "")
	check(lan, 200, "Sample A")
	if cookies := lan.Result().Cookies(); len(cookies) != 1 || cookies[0].Name != wbActionCookie || cookies[0].Value == "" {
		t.Fatal("prepare did not issue a browser session cookie")
	}

	prepare := func() string {
		w := call("POST", path+"/prepare", `{"action":"update"}`, "fixture")
		check(w, 200, "Sample A")
		var got struct{ Ticket string }
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Ticket == "" || strings.Contains(w.Body.String(), "expected") {
			t.Fatalf("preview: %s (%v)", w.Body, err)
		}
		return fmt.Sprintf(`{"ticket":%q}`, got.Ticket)
	}
	ticket := prepare()
	check(request("POST", path+"/execute", ticket, "fixture", "same-origin", "http://hub.test", "browser-b"), 409, "不可用")
	check(call("POST", path+"/execute", ticket, viewer), 409, "不可用")
	check(call("POST", path+"/execute", ticket, "fixture"), 200, "Observed B")
	check(call("POST", path+"/execute", ticket, "fixture"), 409, "不可用")
	run.mu.Lock()
	run.peer = nil
	run.mu.Unlock()
	check(call("GET", path+"/render", "", ""), 200, "offline")
	if due := wb.due(time.Now().Add(48 * time.Hour)); len(due) != 0 {
		t.Fatalf("disconnected module scheduled: %+v", due)
	}
	run.mu.Lock()
	run.peer = peer
	run.mu.Unlock()

	stale := prepare()
	mu.Lock()
	revision = "external-update"
	mu.Unlock()
	check(call("POST", path+"/execute", stale, "fixture"), 502, "结果未确认")

	restarted := prepare()
	run.mu.Lock()
	run.proc.PID++
	run.mu.Unlock()
	check(call("POST", path+"/execute", restarted, "fixture"), 409, "不可用")

	pending := prepare()
	host.mu.Lock()
	host.sets[m.ID] = ExtSetting{ID: m.ID}
	delete(host.runs, m.ID)
	host.mu.Unlock()
	check(call("POST", path+"/execute", pending, "fixture"), 409, "不可用")
	check(call("GET", path+"/render", "", ""), 200, "disabled")
	check(call("GET", "/api/wb", "", ""), 200, key)
	check(call("GET", "/api/super/wb/ls", "", ""), 200, `"modules":[]`)
	if due := wb.due(time.Now().Add(48 * time.Hour)); len(due) != 0 {
		t.Fatalf("disabled module scheduled: %+v", due)
	}
}

func TestWorkbenchViewBounds(t *testing.T) {
	view := extproto.WorkbenchView{Version: 1, Sections: []extproto.WorkbenchSection{{Rows: make([]extproto.WorkbenchRow, extproto.WorkbenchMaxRows+1)}}}
	if err := validateWBView(&view, false); err == nil {
		t.Fatal("accepted too many rows")
	}
	view.Sections[0].Rows = []extproto.WorkbenchRow{{Kind: "metric", Trend: make([]float64, extproto.WorkbenchMaxTrend+1)}}
	if err := validateWBView(&view, false); err == nil {
		t.Fatal("accepted too many trend points")
	}
}
