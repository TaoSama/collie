package collie

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TaoSama/collie/web"
)

func requestSettingsRestart(sp *Super) *httptest.ResponseRecorder {
	sp.s.web = web.FS
	sp.s.token = "test-token"
	mux := http.NewServeMux()
	sp.s.superRoutes(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/super/router/restart-with-handover", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+sp.s.token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func TestSettingsRestartWithHandover(t *testing.T) {
	isolateHistory(t)
	for _, status := range []string{"idle", "working", "stopped"} {
		t.Run(status, func(t *testing.T) {
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			sp.st.Settings.RouterModel = "new-model"
			sp.st.Settings.RouterArgs = []string{"--permission-mode", "plan"}
			if status != "stopped" {
				pane := f.add("wOld", routerLabel, routerName, "claude", sp.routerDir())
				f.panes[pane].status, f.panes[pane].sim = status, true
				f.panes[pane].log = filepath.Join(t.TempDir(), "old-session.jsonl")
				if err := os.WriteFile(f.panes[pane].log, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			w := requestSettingsRestart(sp)
			if status == "working" {
				if w.Code != http.StatusConflict || sp.routerSwitch != nil || f.count("workspace.close") != 0 {
					t.Fatalf("busy session should stay open: %d %s", w.Code, w.Body)
				}
				return
			}
			if w.Code != http.StatusAccepted || strings.Contains(w.Body.String(), `"handover":true`) != (status == "idle") {
				t.Fatalf("restart: %d %s", w.Code, w.Body)
			}
			if status == "idle" {
				if f.count("workspace.close") != 0 || sp.routerSwitch == nil {
					t.Fatal("restart should reserve handover before closing the old session")
				}
				if again := requestSettingsRestart(sp); again.Code != http.StatusConflict {
					t.Fatalf("duplicate restart: %d %s", again.Code, again.Body)
				}
				completeSettingsHandover(t, sp)
			}
			launchRouter(t, sp)
			if f.count("agent.start") != 1 || sp.routerRunLocked()[0] != "new-model" ||
				strings.Join(sp.st.Settings.RouterArgs, " ") != "--permission-mode plan" {
				t.Fatalf("saved launch options were not applied: %+v", sp.st.Settings)
			}
		})
	}
}

func completeSettingsHandover(t *testing.T, sp *Super) {
	t.Helper()
	ctx := context.Background()
	list, answered, ok := sp.agentsListed(ctx)
	if !ok {
		t.Fatal("agent list failed")
	}
	live := sp.byName(list)
	sp.checkHandover(ctx, live, answered, false)
	if sp.handover == nil {
		t.Fatal("handover prompt was not accepted")
	}
	sp.handover.at = time.Now().Add(-6 * time.Second)
	a := live[routerName]
	a.CompletionSeq++
	live[routerName] = a
	sp.checkHandover(ctx, live, answered, false)
}

func TestSettingsRestartSyncsOldComputer(t *testing.T) {
	isolateHistory(t)
	for _, scenario := range []string{"idle", "stopped", "sync failed", "offline"} {
		t.Run(scenario, func(t *testing.T) {
			remote, _, nodeDir := remoteRig(t)
			f, old := newFakeHerdr(t), newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			node := remote.s.herdr.remote["mac"]
			node.conn = &herdrConn{dial: old.dial}
			sp.s.herdr.attach(node)
			sp.setRouterOn("mac", "")
			if err := sp.syncRouter(context.Background()); err != nil {
				t.Fatal(err)
			}
			if scenario != "stopped" {
				pane := old.add("wOld", routerLabel, routerName, "claude", nodeDir)
				old.panes[pane].log, old.panes[pane].sim = filepath.Join(t.TempDir(), "old-session.jsonl"), true
				if err := os.WriteFile(old.panes[pane].log, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			const note = "memory/notes/handoff.md"
			if err := os.MkdirAll(filepath.Dir(filepath.Join(nodeDir, note)), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(nodeDir, note), []byte("open task on old computer"), 0o600); err != nil {
				t.Fatal(err)
			}
			rt := node.client.Transport
			node.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/context":
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
				case "/api/router/files":
					if old.count("workspace.close") != 0 || f.count("workspace.create") != 0 {
						t.Error("Router closed or launched before the old computer synced")
					}
					if scenario == "sync failed" {
						return nil, errors.New("test sync failure")
					}
				}
				return rt.RoundTrip(r)
			})
			if scenario == "offline" {
				sp.s.herdr.detach("mac", node)
			}

			w := requestSettingsRestart(sp)
			if scenario == "offline" {
				if w.Code != http.StatusServiceUnavailable || sp.routerSwitch != nil || f.count("workspace.create") != 0 {
					t.Fatalf("unconfirmed source: %d %s", w.Code, w.Body)
				}
				return
			}
			if w.Code != http.StatusAccepted || sp.routerSwitch == nil || old.count("workspace.close") != 0 {
				t.Fatalf("restart should wait for sync: %d %s", w.Code, w.Body)
			}
			if scenario == "stopped" {
				sp.checkHandover(context.Background(), nil, map[string]bool{"mac": true}, false)
			} else {
				completeSettingsHandover(t, sp)
			}
			if scenario == "sync failed" {
				if old.count("workspace.close") != 0 || f.count("workspace.create") != 0 ||
					!strings.Contains(chatEvents(sp), "未重启 Collie。无法同步原会话的记忆") {
					t.Fatal("failed sync should leave the source running and explain the failure")
				}
				return
			}
			launchRouter(t, sp)
			got, err := os.ReadFile(filepath.Join(sp.routerDir(), note))
			if err != nil || string(got) != "open task on old computer" || f.count("agent.start") != 1 ||
				sp.routerOn() != "" || (old.count("workspace.close") == 1) != (scenario == "idle") {
				t.Fatalf("new Router started without old memory: note=%q err=%v", got, err)
			}
		})
	}
}
