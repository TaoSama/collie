package collie

import (
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

func TestInboxChannelHealth(t *testing.T) {
	now := time.Now()
	running := &extProcState{State: extRunning, Since: now.Add(-inboxChannelStartup).Format(time.RFC3339Nano)}
	starting := &extProcState{State: extRunning, Since: now.Format(time.RFC3339Nano)}
	tests := []struct {
		name, want, problem string
		enabled             bool
		proc                *extProcState
		status              *extproto.Status
	}{
		{name: "disabled", want: channelOff, proc: running, problem: "computer unavailable"},
		{name: "unknown", want: channelPending, enabled: true, proc: running},
		{name: "starting", want: channelPending, enabled: true, proc: starting, status: &extproto.Status{State: extproto.StateError}},
		{name: "healthy", want: channelHealthy, enabled: true, proc: running, status: &extproto.Status{State: extproto.StateOK}},
		{name: "recovering", want: channelPending, enabled: true, proc: running, status: &extproto.Status{State: extproto.StateOK, SyncState: extproto.SyncPending}},
		{name: "login", want: channelLogin, enabled: true, proc: starting, status: &extproto.Status{State: extproto.StateNotSignedIn}},
		{name: "connector error", want: channelError, enabled: true, proc: running, status: &extproto.Status{State: extproto.StateError}},
		{name: "sync outage", want: channelError, enabled: true, proc: starting, status: &extproto.Status{State: extproto.StateOK, SyncState: extproto.SyncDisconnected}},
		{name: "process failure", want: channelError, enabled: true, proc: &extProcState{State: extFailed}},
		{name: "node outage", want: channelError, enabled: true, proc: running, problem: "computer unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := channelHealth(tt.enabled, tt.proc, tt.status, tt.problem, now); got != tt.want {
				t.Fatalf("health = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestInboxChannelOutageOncePerEpisode(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	now := time.Now()
	id := larkxID
	run := &extRun{h: h, man: fakeManifest(id, "receive"), proc: extProcState{State: extRunning}}
	h.mu.Lock()
	h.cat[id], h.runs[id], h.sets[id] = run.man, run, ExtSetting{ID: id, Enabled: true}
	h.mu.Unlock()
	service := withPush(t, sp)
	o := &channelOutage{}
	step := func(at time.Time, newStatus string, want string) {
		t.Helper()
		run.rememberStatus(extproto.Status{State: newStatus}, at)
		if got := h.observeInboxChannel(id, o, at); got != want {
			t.Fatalf("%s at %v produced %q, want %q", newStatus, at.Sub(now), got, want)
		} else if got != "" {
			sp.queueInboxChannelNotice(id, got, at)
		}
	}
	delay := inboxChannelSettle
	step(now, extproto.StateNotSignedIn, "")
	step(now.Add(delay*2), extproto.StateNotSignedIn, "") // no past connection
	now = now.Add(delay * 3)
	step(now, extproto.StateOK, "")
	step(now.Add(time.Second), extproto.StateError, "")
	step(now.Add(2*time.Second), extproto.StateOK, "") // brief interruption
	step(now.Add(3*time.Second), extproto.StateNotSignedIn, "")
	step(now.Add(delay+3*time.Second), extproto.StateNotSignedIn, channelLogin)
	if len(sp.notifyBuf) != 1 {
		t.Fatalf("queued %d notifications, want the first outage", len(sp.notifyBuf))
	}
	sp.sendNotifications()
	first := service.waitPush(1)[0]
	step(now.Add(delay+4*time.Second), extproto.StateError, "") // symptom changes, same outage
	o = &channelOutage{last: h.store.kv(inboxOutageKey(id))}
	run.channelHealthyAt = time.Time{} // new hub has no in-memory recovery
	step(now.Add(delay+5*time.Second), extproto.StateError, "")
	run.rememberStatus(extproto.Status{State: extproto.StateOK}, now.Add(delay+6*time.Second))
	step(now.Add(delay+7*time.Second), extproto.StateError, "") // recovery between watcher ticks
	step(now.Add(2*delay+7*time.Second), extproto.StateError, channelError)
	if len(sp.notifyBuf) != 1 {
		t.Fatalf("queued %d notifications, want just the new outage", len(sp.notifyBuf))
	}
	sp.notifyAt = time.Time{}
	sp.sendNotifications()
	for _, got := range []pushNote{first, service.waitPush(1)[0]} {
		if got.Hash != "#/auto/hooks/ext/larkx" || got.Tag != "channel:larkx" || got.Answer != nil {
			t.Fatalf("push = %+v", got)
		}
	}
}
