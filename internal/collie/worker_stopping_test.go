package collie

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWorkerStoppingDefersSubscriberRouting(t *testing.T) {
	for _, closeOK := range []bool{true, false} {
		name := "close fails"
		if closeOK {
			name = "close succeeds"
		}
		t.Run(name, func(t *testing.T) {
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			sp.st.Settings.Paused = true // inspect routing without sending
			thread := "test:subscription"
			w := &Worker{Name: "w1", Kind: "claude", Thread: thread, Status: "idle",
				Session: "fixture-session", WorkspaceID: "test-workspace", stopping: true}
			w.PaneID = f.add(w.WorkspaceID, "fixture", w.Name, w.Kind, sp.s.home)
			sp.st.Workers[w.Name] = w
			sp.threadLocked(thread).Subscribers = []string{w.Name}
			tr := sp.Ingest("system", thread, "fixture", "arrived during stop", "", "", "")

			sp.tick(t.Context())
			if tr.Status != "queued" || len(tr.Targets) != 0 {
				t.Errorf("event routed before the close result: status %s, targets %v", tr.Status, tr.Targets)
			}
			sp.mu.Lock()
			w.stopping = false
			sp.mu.Unlock()
			if !closeOK {
				f.mu.Lock()
				f.closeError = &HerdrError{Code: "close_failed"}
				f.mu.Unlock()
			}
			if err := sp.s.stopWorker(t.Context(), w.Name); (err == nil) != closeOK {
				t.Fatalf("unexpected close result: %v", err)
			}

			sp.tick(t.Context())
			target := w.Name
			if closeOK {
				target = routerName
			}
			if tr.Status != "queued" || !slices.Equal(tr.Targets, []string{target}) {
				t.Fatalf("event after close = %s %v, want queued for %s", tr.Status, tr.Targets, target)
			}
		})
	}
}

func TestWorkerStoppingKeepsReceiptFromReroute(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	w := &Worker{Name: "w1", Kind: "claude", Thread: mainThread, Status: "idle", stopping: true}
	sp.st.Workers[w.Name] = w
	tr := sp.Ingest("router", mainThread, routerName, "queued before stop", "", w.Name, "")
	tr.Receipt = &deliveryReceipt{Target: w.Name}

	sp.rerouteToRouter(w.Name, []*Trigger{tr})
	if tr.Status != "queued" || !slices.Equal(tr.Targets, []string{w.Name}) || tr.Receipt.State != "" || tr.Receipt.RoutedBack {
		t.Errorf("receipt rerouted before stop completed: status %s, targets %v, receipt %+v", tr.Status, tr.Targets, tr.Receipt)
	}
	w.stopping = false
	if err := sp.s.stopWorker(t.Context(), w.Name); err != nil {
		t.Fatal(err)
	}
	if tr.Status != "failed" || tr.Receipt.Reason != "原会话已停止" || tr.Receipt.RoutedBack {
		t.Fatalf("receipt after confirmed stop = %s %+v", tr.Status, tr.Receipt)
	}
}

func TestWorkerStoppingClosesWorkspaceCreatedDuringCodexResume(t *testing.T) {
	for _, closeOK := range []bool{true, false} {
		name := "close fails"
		if closeOK {
			name = "close succeeds"
		}
		t.Run(name, func(t *testing.T) {
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, newFakeHerdr(t))
			creating, allowCreate := make(chan struct{}), make(chan struct{})
			interrupting, allowInterrupt := make(chan struct{}), make(chan struct{})
			releaseCreate := sync.OnceFunc(func() { close(allowCreate) })
			releaseInterrupt := sync.OnceFunc(func() { close(allowInterrupt) })
			f.onCreate = func(*fakePane) {
				close(creating)
				<-allowCreate
			}
			if !closeOK {
				f.closeError = &HerdrError{Code: "close_failed", Message: "fixture close rejected"}
			}
			api := http.NewServeMux()
			api.HandleFunc("GET /api/dirs", sp.s.listDirs)
			notifyInterrupt := sync.OnceFunc(func() { close(interrupting) })
			api.HandleFunc("POST /api/codex/interrupt", func(w http.ResponseWriter, r *http.Request) {
				notifyInterrupt()
				select {
				case <-allowInterrupt:
					writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
				case <-r.Context().Done():
					t.Error(r.Context().Err())
				}
			})
			defer releaseCreate()
			defer releaseInterrupt()
			node := &Machine{ID: "test-node", Name: "fixture", Home: sp.s.home, Online: true,
				Agents: []string{"codex"}, conn: &herdrConn{dial: f.dial},
				client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					rec := httptest.NewRecorder()
					api.ServeHTTP(rec, r)
					return rec.Result(), nil
				})}}
			sp.s.herdr.attach(node)
			spec := SpawnSpec{Name: "w1", Kind: "codex", Machine: node.ID, Cwd: sp.s.home,
				Resume: "fixture-session", Conv: "test:conversation"}
			w, started, err := sp.Spawn(spec)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-creating:
			case <-time.After(5 * time.Second):
				t.Fatal("resume did not reach workspace.create")
			}

			stopped := make(chan error, 1)
			go func() { stopped <- sp.s.stopWorker(t.Context(), w.Name) }()
			select {
			case <-interrupting:
			case <-time.After(5 * time.Second):
				t.Fatal("stop did not reach the Codex interrupt")
			}
			releaseCreate()
			select {
			case err := <-started:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("resume did not publish its new pane")
			}
			pane, workspace := w.PaneID, w.WorkspaceID
			releaseInterrupt()
			select {
			case err := <-stopped:
				if closeOK && err != nil || !closeOK && (err == nil || !strings.Contains(err.Error(), "fixture close rejected")) {
					t.Errorf("stop returned %v (close succeeds: %t)", err, closeOK)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("stop did not finish")
			}

			local, _ := split(pane)
			f.mu.Lock()
			alive := f.panes[local] != nil
			f.mu.Unlock()
			if closeOK {
				if alive || !w.Stopped || !w.Ended || w.PaneID != "" || w.WorkspaceID != "" ||
					f.count("workspace.close") != 1 || strings.Count(chatEvents(sp), "w1 已停止") != 1 {
					t.Fatal("stop completed without closing the workspace created during resume")
				}
			} else if !alive || w.Stopped || w.Ended || w.PaneID != pane || w.WorkspaceID != workspace ||
				strings.Contains(chatEvents(sp), "w1 已停止") {
				t.Fatal("failed close lost the resumed pane or announced success")
			}
		})
	}
}
