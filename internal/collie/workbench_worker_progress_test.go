package collie

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/TaoSama/collie/web"
)

func TestWorkbenchWorkerProgress(t *testing.T) {
	sp, host, _ := newExtTestHub(t)
	sp.s.web = web.FS
	sp.s.auths = newAuth(sp.db, "master")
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

	mux := http.NewServeMux()
	sp.s.wbRoutes(mux)
	call := func(token string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/wb/worker-progress", nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got HTTP %d, want %d: %s", w.Code, want, w.Body.String())
		}
		return w
	}
	call("", http.StatusUnauthorized)
	call(browser, http.StatusConflict)
	turnOnWorkbench(t, host)
	call(machine, http.StatusUnauthorized)

	created := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	reported := created.Add(time.Minute)
	longReport := "记录：数据已同步\n" + strings.Repeat("进度", 300)
	sp.mu.Lock()
	sp.st.Workers["active"] = &Worker{
		Name: "active", Task: "同步状态\n第二行", Status: "working", CreatedAt: created,
		LastReport: longReport, ReportAt: reported,
	}
	sp.st.Workers["ended"] = &Worker{Name: "ended", Ended: true, LastReport: "已结束"}
	sp.mu.Unlock()

	w := call(browser, http.StatusOK)
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("worker progress should not be cached")
	}
	var got struct {
		Workers map[string]wbWorkerProgress `json:"workers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	progress := got.Workers["active"]
	if len(got.Workers) != 1 || progress.Task != "同步状态" ||
		!progress.CreatedAt.Equal(created) || !progress.ReportAt.Equal(reported) ||
		!strings.HasPrefix(progress.LastReport, "记录：数据已同步") || len(progress.LastReport) > 424 {
		t.Fatalf("unexpected progress snapshot: %+v", got.Workers)
	}
}
