package collie

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFeishuCallerPermissions(t *testing.T) {
	sp, h, f := newExtActionCLITest(t)
	router := f.add("router", "Router", sp.routerAgent(), "claude", sp.routerCwd(""))
	conversation := InboxConv{ID: "larkx:group", Ext: larkxID, On: true, Anyone: true, AllowDangerous: true, LarkGrant: 2}
	dm := InboxConv{ID: "lark-bot:dm", Ext: larkBotID, Kind: "dm", On: true}
	group := InboxConv{ID: "lark-bot:group", Ext: larkBotID, Kind: chatGroup, On: true}
	h.store.mu.Lock()
	for _, conv := range []*InboxConv{&conversation, &dm, &group} {
		h.store.convs[conv.ID] = conv
	}
	h.store.mu.Unlock()

	catalog, err := extCatalog()
	if err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.sets[larkBotID] = ExtSetting{ID: larkBotID, Enabled: true}
	for _, manifest := range catalog {
		if manifest.ID == featureUsage {
			h.cat[featureUsage] = manifest
			break
		}
	}
	h.mu.Unlock()

	const dispatched, dedicated = "dispatched:p1", "dedicated:p1"
	const requestID, reportID = "t1", "t2"
	workbenchRequest := httptest.NewRequest(http.MethodGet, "/api/super/wb/read/shared", nil)
	module := WBModule{Title: "Shared", Share: wbShareRead, Sensitive: true}
	for _, tc := range []struct {
		name, source string
		request      *larkRequest
		botConv      *InboxConv
		botMode      string
		external     bool
	}{
		{name: "owner", source: larkSource, request: &larkRequest{Actor: larkOwner}},
		{name: "allowed member", source: larkSource, request: &larkRequest{Actor: larkMember, Grant: 2}, external: true},
		{name: "restricted member", source: larkSource, request: &larkRequest{Actor: larkMember}, external: true},
		{name: "legacy request without identity", source: larkSource, external: true},
		{name: "unrelated source with owner metadata", source: "webhook:example", request: &larkRequest{Actor: larkOwner}, external: true},
		{name: "bot DM owner", source: larkBotSource, request: &larkRequest{Actor: larkOwner, Sender: "owner"}, botConv: &dm, botMode: larkOwner},
		{name: "bot group restricted", source: larkBotSource, request: &larkRequest{Actor: larkOwner, Sender: "owner"}, botConv: &group, botMode: larkRestricted, external: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conv := &conversation
			if tc.botConv != nil {
				conv = tc.botConv
			}
			thread, now := conv.thread(), time.Now()
			request := &Trigger{ID: requestID, Source: tc.source, Thread: thread, LarkRequest: tc.request, Status: "delivered", At: now,
				WaitForConvWorker: conv.Kind == chatGroup}
			sp.mu.Lock()
			if tc.botConv != nil {
				delivery, ok := sp.larkDeliveryLocked(request)
				if !ok || delivery.mode != tc.botMode {
					sp.mu.Unlock()
					t.Fatalf("bot delivery mode = %q, valid = %v, want %q", delivery.mode, ok, tc.botMode)
				}
			}
			sp.st.Workers["dispatched"] = &Worker{Name: "dispatched", PaneID: dispatched, Thread: mainThread, LarkRequestTrigger: requestID}
			sp.st.Workers["dedicated"] = &Worker{Name: "dedicated", PaneID: dedicated, Thread: thread, Conv: conv.ID, ConvTrigger: requestID}
			sp.st.Threads[thread] = &Thread{ID: thread, Subscribers: []string{"dedicated"}}
			sp.st.Triggers = []*Trigger{
				request,
				{ID: reportID, Source: "worker", Thread: mainThread, LarkRequestTrigger: requestID, Status: "delivered", At: now},
				{ID: "t3", Thread: "ext:example:public", Status: "delivered", At: now},
			}
			sp.routerTurn = &routerTurn{Pane: router, StartedAt: now, Triggers: []string{requestID}}
			sp.mu.Unlock()
			t.Cleanup(func() {
				sp.mu.Lock()
				delete(sp.st.Threads, thread)
				sp.mu.Unlock()
			})

			check := func(t *testing.T, pane string, refuseRead, refuseWrite bool) {
				t.Helper()
				_, outside, err := sp.s.wbCaller(workbenchRequest, pane)
				if err != nil || outside != refuseRead {
					t.Fatalf("workbench caller: external = %v, err = %v, want %v", outside, err, refuseRead)
				}
				if err := wbAllowed(module, false, outside); (err != nil) != refuseRead {
					t.Fatalf("workbench sensitive read: %v, want refused = %v", err, refuseRead)
				}
				t.Setenv("HERDR_PANE_ID", pane)
				err = cliExt([]string{"do", featureUsage, "set_header_focus", "--arg", "focus=all"})
				if refuseWrite && (err == nil || !strings.Contains(err.Error(), "外部会话")) || !refuseWrite && err != nil {
					t.Fatalf("ext write: %v, want refused = %v", err, refuseWrite)
				}
			}

			t.Run("dedicated worker", func(t *testing.T) { check(t, dedicated, true, tc.external) })
			t.Run("dispatched worker", func(t *testing.T) { check(t, dispatched, false, tc.external) })
			t.Run("ended workers", func(t *testing.T) {
				sp.mu.Lock()
				sp.st.Workers["dedicated"].Ended = true
				sp.st.Workers["dispatched"].Ended = true
				sp.routerTurn.Pane = dispatched
				sp.mu.Unlock()
				for _, pane := range []string{dedicated, dispatched} {
					_, external := sp.s.paneCaller(workbenchRequest, pane, true)
					if external != tc.external {
						t.Errorf("ended %s external = %v, want %v", pane, external, tc.external)
					}
					if _, _, err := sp.s.wbCaller(workbenchRequest, pane); err == nil {
						t.Errorf("workbench recognized ended worker %s", pane)
					}
				}
				sp.mu.Lock()
				sp.st.Workers["dedicated"].Ended = false
				sp.st.Workers["dispatched"].Ended = false
				sp.routerTurn.Pane = router
				sp.mu.Unlock()
			})
			t.Run("Router request", func(t *testing.T) { check(t, router, true, tc.external) })
			sp.mu.Lock()
			sp.routerTurn.Triggers = []string{reportID}
			sp.mu.Unlock()
			t.Run("Router report", func(t *testing.T) { check(t, router, false, tc.external) })
			sp.mu.Lock()
			sp.routerTurn.Triggers = []string{reportID, "t3"}
			sp.mu.Unlock()
			t.Run("Router mixed turn", func(t *testing.T) { check(t, router, true, true) })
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
					check(t, dedicated, true, true)
				})
			}
		})
	}
	if _, _, err := sp.s.wbCaller(workbenchRequest, "unknown:p1"); err == nil {
		t.Fatal("workbench must still require a recognized caller")
	}
}

func TestExtWriteDuringRouterListFailure(t *testing.T) {
	sp, _, _ := newExtActionCLITest(t)
	sp.s.herdr = newHerdr(filepath.Join(t.TempDir(), "missing.sock"), "test", t.TempDir())
	const pane = "handoff:p1"
	sp.routerTurn = &routerTurn{Pane: "router:p1", HandoffPane: pane, StartedAt: time.Now(), Triggers: []string{"t1"}}
	sp.st.Triggers = []*Trigger{{ID: "t1", Thread: "ext:example:public", Status: "delivered"}}
	r := httptest.NewRequest(http.MethodPost, "/api/ext/usage/do", nil)
	if _, external := sp.s.paneCaller(r, pane, true); !external {
		t.Fatal("extension write was permitted during an external Router turn with no live list")
	}
	sp.st.Triggers[0].Thread = mainThread
	if _, external := sp.s.paneCaller(r, pane, true); external {
		t.Fatal("ordinary Router turn was marked external")
	}
}
