package collie

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TaoSama/collie/web"
)

func TestExtDefaultMarketUpgrade(t *testing.T) {
	const other = "example/tools"
	for _, tc := range []struct {
		name   string
		legacy []ExtMarket
		want   int
	}{
		{name: "empty list", legacy: []ExtMarket{}, want: 1},
		{name: "other source", legacy: []ExtMarket{{Repo: other, Ref: "stable"}}, want: 2},
		{name: "manually configured", legacy: []ExtMarket{
			{Repo: strings.ToLower(defaultMarketRepo), Ref: "custom", Name: "Custom", Commit: "saved", Checked: time.Unix(123, 0)},
			{Repo: other, Ref: "stable"},
		}, want: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			db, err := openDB(filepath.Join(dir, "herd.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			})
			store := newExtStore(db)
			legacy := string(mustJSON(tc.legacy))
			if err := store.writeKV(marketsKey, legacy); err != nil {
				t.Fatal(err)
			}
			sp, srv := &Super{db: db}, &Server{}
			h := newExtHost(srv, sp, dir)
			got := h.markets()
			if len(got) != tc.want || indexOfMarket(got, defaultMarketRepo) < 0 {
				t.Fatalf("markets after upgrade: %+v", got)
			}
			if string(mustJSON(got[:len(tc.legacy)])) != legacy {
				t.Fatalf("legacy markets changed: %+v", got)
			}
			if err := h.removeMarket(defaultMarketRepo); err != nil {
				t.Fatal(err)
			}
			restarted := newExtHost(srv, sp, dir)
			if got := restarted.markets(); indexOfMarket(got, defaultMarketRepo) >= 0 {
				t.Fatalf("removed market was restored: %+v", got)
			}
		})
	}
}

func TestExtDefaultMarketAPI(t *testing.T) {
	sp, h, dir := newExtTestHub(t)
	var commits, indexes atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("default market sent an authorization header")
		}
		var body string
		switch r.URL.RequestURI() {
		case "/repos/" + defaultMarketRepo + "/commits/main":
			commits.Add(1)
			body = "abc123"
		case "/repos/" + defaultMarketRepo + "/contents/" + marketIndexFile + "?ref=abc123":
			indexes.Add(1)
			body = `{"name":"Collie 扩展市场","extensions":[{"id":"notes","version":"1.0.0","path":"extensions/notes"}]}`
		default:
			t.Errorf("unexpected GitHub request: %s", r.URL)
			http.NotFound(w, r)
			return
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(gh.Close)
	old := marketAPI
	marketAPI = gh.URL
	t.Cleanup(func() { marketAPI = old })

	h.s.token = "market-test"
	h.s.web = web.FS
	mux := http.NewServeMux()
	h.s.extRoutes(mux)
	call := func(method, path, body string, status int) []marketView {
		t.Helper()
		req := httptest.NewRequest(method, "/api/ext-markets"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+h.s.token)
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.Code, status, res.Body.String())
		}
		var response struct{ Markets []marketView }
		if err := json.Unmarshal(res.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Markets
	}
	reqBody := func(fields string) string {
		return `{"repo":"` + defaultMarketRepo + `"` + fields + `}`
	}
	list := call("GET", "", "", 200)
	if len(list) != 1 || list[0].Repo != defaultMarketRepo || list[0].Ref != "main" ||
		list[0].HasToken || list[0].Error != "" || len(list[0].Index) != 1 {
		t.Fatalf("first visit: %+v", list)
	}
	call("GET", "", "", 200)
	call("POST", "/state", reqBody(""), 400)
	call("POST", "/state", reqBody(`,"disabled":true`), 200)
	h.s.ext = newExtHost(h.s, sp, dir)
	list = call("GET", "?fresh", "", 200)
	if len(list) != 1 || !list[0].Disabled || len(list[0].Index) != 1 {
		t.Fatalf("disabled after restart: %+v", list)
	}
	call("POST", "/install", reqBody(`,"id":"notes"`), 400)
	if commits.Load() != 1 || indexes.Load() != 1 {
		t.Fatalf("cached or disabled market contacted GitHub: %d commit, %d index requests", commits.Load(), indexes.Load())
	}
	list = call("POST", "/state", reqBody(`,"disabled":false`), 200)
	if len(list) != 1 || list[0].Disabled || commits.Load() != 2 || indexes.Load() != 2 {
		t.Fatalf("re-enabled: %+v, %d commit and %d index requests", list, commits.Load(), indexes.Load())
	}
	call("POST", "/remove", reqBody(""), 200)
	h.s.ext = newExtHost(h.s, sp, dir)
	if list := call("GET", "?fresh", "", 200); len(list) != 0 {
		t.Fatalf("removed market was restored: %+v", list)
	}
}
