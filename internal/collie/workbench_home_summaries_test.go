package collie

import (
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
	"github.com/TaoSama/collie/web"
)

const zeroFeedFixture = "- 地点记录 records：0 条（去过 0，想去 0）\n- 导入轨迹与路点 tracks：0 个\n"

func TestParseHomeFeedSummary(t *testing.T) {
	for _, c := range []struct {
		name, body string
		want       wbHomeSummary
		ok         bool
	}{
		{"empty", "## 统计\n" + zeroFeedFixture, wbHomeSummary{"地点记录 0 条 · 轨迹 0 个", true}, true},
		{"counts", "- 地点记录 records：19 条（去过 10，想去 9）\r\n- 导入轨迹与路点 tracks：5 个\r\n- 位置：测试占位", wbHomeSummary{"地点记录 19 条 · 轨迹 5 个", false}, true},
		{"only tracks", strings.Replace(zeroFeedFixture, "tracks：0", "tracks：2", 1), wbHomeSummary{"地点记录 0 条 · 轨迹 2 个", false}, true},
		{"missing track count", strings.Split(zeroFeedFixture, "\n")[0], wbHomeSummary{}, false},
		{"different layout", "地点记录 records：0 条（去过 0，想去 0）\n- 导入轨迹与路点 tracks：0 个", wbHomeSummary{}, false},
		{"malformed count", strings.Replace(zeroFeedFixture, "records：0", "records：-1", 1), wbHomeSummary{}, false},
		{"ambiguous count", zeroFeedFixture + "- 导入轨迹与路点 tracks：4 个", wbHomeSummary{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got, ok := parseHomeFeedSummary(c.body); got != c.want || ok != c.ok {
				t.Fatalf("got %+v, %v, want %+v, %v", got, ok, c.want, c.ok)
			}
		})
	}
}

func TestWorkbenchHomeSummaries(t *testing.T) {
	sp, host, dir := newExtTestHub(t)
	turnOnWorkbench(t, host)
	wb := newWorkbench(sp.db, dir, filepath.Join(dir, "router"))
	sp.wb, wb.ext = wb, host
	sp.s.token, sp.s.web = "fixture", web.FS
	sp.s.auths = newAuth(sp.db, "fixture")
	pair := func(kind string) string {
		t.Helper()
		code, _ := sp.s.auths.newCode(kind)
		_, token, err := sp.s.auths.redeem(code, kind, kind+" fixture", "")
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	browser, machine := pair("browser"), pair("machine")

	var reads atomic.Int32
	var unavailable atomic.Bool
	slowStarted := make(chan struct{})
	slowCanceled := make(chan struct{})
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		w.Header().Set("Content-Type", "text/markdown")
		if unavailable.Load() {
			http.Error(w, "fixture unavailable", http.StatusServiceUnavailable)
			return
		}
		body := zeroFeedFixture + "\n## 明细\n私有位置占位"
		switch r.URL.Path {
		case "/slow":
			close(slowStarted)
			<-r.Context().Done()
			close(slowCanceled)
			return
		case "/unrelated":
			body = "没有可识别的计数"
		case "/read":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer feed-fixture" {
				t.Error("expected an authenticated feed read")
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		if _, err := fmt.Fprint(w, body); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(feed.Close)
	groups := []WBGroup{{ID: "fav", Title: "收藏"}}
	records := webModule("records-v2", feed.URL+"/read", wbShareRead)
	records.Sensitive = true
	kept := webModule("archive", feed.URL+"/keep", wbShareKeep)
	other := webModule("other", feed.URL+"/unrelated", wbShareKeep)
	home := webModule("home-dashboard", "", wbShareOff)
	home.Title = "Home Assistant"
	save := func(modules ...WBModule) {
		t.Helper()
		if err := wb.save(wbConfig{Groups: groups, Modules: modules}, nil); err != nil {
			t.Fatal(err)
		}
	}
	save(records, kept, other, home)
	if err := wb.setToken(records.ID, "feed-fixture"); err != nil {
		t.Fatal(err)
	}

	manifest := fakeManifest("homeassistant", "actions")
	manifest.Name = "Home Assistant"
	manifest.Contributes.Workbench = []json.RawMessage{
		json.RawMessage(`{"id":"overview","title":"Home Assistant","capabilities":["render"]}`),
	}
	if err := manifest.validate(); err != nil {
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
	run := &extRun{man: manifest, peer: extproto.NewPeer(client, client, "h", nil, nil), proc: extProcState{State: extRunning}}
	host.mu.Lock()
	host.cat[manifest.ID], host.sets[manifest.ID], host.runs[manifest.ID] = manifest, ExtSetting{ID: manifest.ID, Enabled: true}, run
	host.mu.Unlock()
	t.Cleanup(func() {
		host.mu.Lock()
		delete(host.runs, manifest.ID)
		host.mu.Unlock()
	})

	mux := http.NewServeMux()
	sp.s.wbRoutes(mux)
	request := func(token, source string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/wb/home-summaries?source="+source, nil)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	check := func(w *httptest.ResponseRecorder, want map[string]wbHomeSummary) {
		t.Helper()
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected response: %d %v", w.Code, w.Header())
		}
		var got struct {
			Summaries map[string]wbHomeSummary `json:"summaries"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Summaries == nil || !maps.Equal(got.Summaries, want) {
			t.Fatalf("got %s (%v), want %+v", w.Body.String(), err, want)
		}
		if strings.Contains(w.Body.String(), "私有位置") || strings.Contains(w.Body.String(), "fixture unavailable") {
			t.Fatal("response included feed content")
		}
	}

	for _, token := range []string{"", machine} {
		for _, source := range []string{"feed", "extension"} {
			if w := request(token, source); w.Code != http.StatusUnauthorized {
				t.Fatalf("request without browser authorization: %d", w.Code)
			}
		}
	}
	if reads.Load() != 0 {
		t.Fatal("unauthorized request read the feed")
	}
	zero := wbHomeSummary{Text: "地点记录 0 条 · 轨迹 0 个", Empty: true}
	ready := wbHomeSummary{Text: "原生视图已就绪"}
	check(request(browser, "extension"), map[string]wbHomeSummary{home.ID: ready})
	if n := reads.Load(); n != 0 {
		t.Fatalf("extension summary triggered %d feed reads", n)
	}
	check(request(browser, "feed"), map[string]wbHomeSummary{records.ID: zero, kept.ID: zero})
	if reads.Load() != 3 {
		t.Fatal("expected one attempt per shared web feed")
	}

	unavailable.Store(true)
	check(request(browser, "feed"), nil)
	if reads.Load() != 6 {
		t.Fatal("expected a second read of each shared feed")
	}
	unavailable.Store(false)
	records.Share = wbShareOff
	save(records, home, kept)
	check(request(browser, "feed"), map[string]wbHomeSummary{kept.ID: zero})
	if reads.Load() != 7 {
		t.Fatal("only the retained shared feed should have been read")
	}

	slow := webModule("slow", feed.URL+"/slow", wbShareRead)
	save(slow, kept, home)
	slowResponse := make(chan *httptest.ResponseRecorder, 1)
	go func() { slowResponse <- request(browser, "feed") }()
	select {
	case <-slowStarted:
	case <-time.After(time.Second):
		t.Fatal("slow feed did not start")
	}
	check(request(browser, "extension"), map[string]wbHomeSummary{home.ID: ready})
	select {
	case <-slowResponse:
		t.Fatal("extension summary waited for the feed response")
	default:
	}
	select {
	case response := <-slowResponse:
		check(response, map[string]wbHomeSummary{kept.ID: zero})
	case <-time.After(4 * time.Second):
		t.Fatal("slow feed exceeded the home summary deadline")
	}
	select {
	case <-slowCanceled:
	case <-time.After(time.Second):
		t.Fatal("deadline did not cancel the slow feed")
	}

	viewID := wbExtensionID(wbHomeAssistantView)
	view := WBModule{ID: viewID, Group: "fav", Kind: wbKindExtension, Extension: wbHomeAssistantView, Share: wbShareOff}
	save(view, home)
	check(request(browser, "extension"), map[string]wbHomeSummary{home.ID: ready})
	save(view)
	check(request(browser, "extension"), map[string]wbHomeSummary{viewID: ready})
	run.mu.Lock()
	run.proc.State = "stopped"
	run.mu.Unlock()
	check(request(browser, "extension"), nil)
}
