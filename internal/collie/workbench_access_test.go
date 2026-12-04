package collie

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFeishuCallerPermissions(t *testing.T) {
	sp, h, f := newExtActionCLITest(t)
	router := f.add("router", "Router", sp.routerAgent(), "claude", sp.routerCwd(""))
	conversation := InboxConv{ID: "larkx:group", Ext: larkxID, On: true, Anyone: true, AllowDangerous: true, LarkGrant: 2}
	h.store.mu.Lock()
	h.store.convs[conversation.ID] = &conversation
	h.store.mu.Unlock()

	catalog, err := extCatalog()
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	for _, manifest := range catalog {
		if manifest.ID == featureUsage {
			h.cat[featureUsage] = manifest
			break
		}
	}
	h.mu.Unlock()

	const dispatched, dedicated = "dispatched:p1", "dedicated:p1"
	const requestID, reportID = "t1", "t2"
	thread := conversation.thread()
	workbenchRequest := httptest.NewRequest(http.MethodGet, "/api/super/wb/read/shared", nil)
	module := WBModule{Title: "Shared", Share: wbShareRead, Sensitive: true}
	for _, tc := range []struct {
		name, source string
		request      *larkRequest
		external     bool
	}{
		{name: "owner", source: larkSource, request: &larkRequest{Actor: larkOwner}},
		{name: "allowed member", source: larkSource, request: &larkRequest{Actor: larkMember, Grant: 2}, external: true},
		{name: "restricted member", source: larkSource, request: &larkRequest{Actor: larkMember}, external: true},
		{name: "legacy request without identity", source: larkSource, external: true},
		{name: "unrelated source with owner metadata", source: "webhook:example", request: &larkRequest{Actor: larkOwner}, external: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			sp.mu.Lock()
			sp.st.Workers["dispatched"] = &Worker{Name: "dispatched", PaneID: dispatched, Thread: mainThread, LarkRequestTrigger: requestID}
			sp.st.Workers["dedicated"] = &Worker{Name: "dedicated", PaneID: dedicated, Thread: thread, Conv: conversation.ID, ConvTrigger: requestID}
			sp.st.Threads[thread] = &Thread{ID: thread, Subscribers: []string{"dedicated"}}
			sp.st.Triggers = []*Trigger{
				{ID: requestID, Source: tc.source, Thread: thread, LarkRequest: tc.request, Status: "delivered", At: now},
				{ID: reportID, Source: "worker", Thread: mainThread, LarkRequestTrigger: requestID, Status: "delivered", At: now},
				{ID: "t3", Thread: "ext:example:public", Status: "delivered", At: now},
			}
			sp.routerTurn = &routerTurn{Pane: router, StartedAt: now, Triggers: []string{requestID}}
			sp.mu.Unlock()

			check := func(t *testing.T, pane string, external bool) {
				t.Helper()
				_, outside, err := sp.s.wbCaller(workbenchRequest, pane)
				if err != nil || outside != external {
					t.Fatalf("workbench caller: external = %v, err = %v, want %v", outside, err, external)
				}
				if err := wbAllowed(module, false, outside); (err != nil) != external {
					t.Fatalf("workbench sensitive read: %v, want refused = %v", err, external)
				}
				t.Setenv("HERDR_PANE_ID", pane)
				err = cliExt([]string{"do", featureUsage, "set_header_focus", "--arg", "focus=all"})
				if external && (err == nil || !strings.Contains(err.Error(), "外部会话")) || !external && err != nil {
					t.Fatalf("ext write: %v, want refused = %v", err, external)
				}
			}

			t.Run("dedicated worker", func(t *testing.T) { check(t, dedicated, tc.external) })
			t.Run("dispatched worker", func(t *testing.T) { check(t, dispatched, tc.external) })
			t.Run("Router request", func(t *testing.T) { check(t, router, tc.external) })
			sp.mu.Lock()
			sp.routerTurn.Triggers = []string{reportID}
			sp.mu.Unlock()
			t.Run("Router report", func(t *testing.T) { check(t, router, tc.external) })
			sp.mu.Lock()
			sp.routerTurn.Triggers = []string{reportID, "t3"}
			sp.mu.Unlock()
			t.Run("Router mixed turn", func(t *testing.T) { check(t, router, true) })
			if !tc.external {
				t.Run("worker with other outside subscription", func(t *testing.T) {
					sp.mu.Lock()
					sp.st.Threads["ext:example:public"] = &Thread{Subscribers: []string{"dedicated"}}
					sp.mu.Unlock()
					t.Cleanup(func() {
						sp.mu.Lock()
						delete(sp.st.Threads, "ext:example:public")
						sp.mu.Unlock()
					})
					check(t, dedicated, true)
				})
			}
		})
	}
	if _, _, err := sp.s.wbCaller(workbenchRequest, "unknown:p1"); err == nil {
		t.Fatal("workbench must still require a recognized caller")
	}
}
