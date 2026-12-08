package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestMatchAutoSkipCLIUpdatePositive(t *testing.T) {
	cases := []struct {
		name      string
		fixture   string
		screen    string
		wantLabel string
		wantKeys  []string
	}{
		{
			name:      "codex npm update fixture",
			fixture:   "codex-update-npm",
			wantLabel: "Skip until next version",
			wantKeys:  []string{"down", "down", "enter"},
		},
		{
			name:      "codex curl update fixture",
			fixture:   "codex-update-curl",
			wantLabel: "Skip until next version",
			wantKeys:  []string{"down", "down", "enter"},
		},
		{
			name:      "codex narrow update fixture",
			fixture:   "codex-update-narrow",
			wantLabel: "Skip until next version",
			wantKeys:  []string{"down", "down", "enter"},
		},
		{
			name: "codex classic exclamation heading with emoji",
			screen: "  ✨ Update available! 0.167.0 -> 0.172.0\n" +
				"  Release notes: https://github.com/openai/codex/releases/latest\n\n" +
				"› 1. Update now (runs `sh -c 'curl -fsSL https://example.com/install.sh || exit 1'`)\n" +
				"  2. Skip\n" +
				"  3. Skip until next version\n\n" +
				"  enter continue · esc skip",
			wantLabel: "Skip until next version",
			wantKeys:  []string{"down", "down", "enter"},
		},
		{
			name: "codex reordered skip until next version at option 1",
			screen: "  Update available · 0.167.0 → 0.172.0\n\n" +
				"› 1. Skip until next version\n" +
				"  2. Update now (runs `npm install -g @openai/codex`)\n" +
				"  3. Skip\n\n" +
				"  enter continue · esc skip",
			wantLabel: "Skip until next version",
			wantKeys:  []string{"enter"},
		},
		{
			name: "codex reordered skip until next version at option 2",
			screen: "  Update available · 0.167.0 → 0.172.0\n\n" +
				"› 1. Update now (runs `npm install -g @openai/codex`)\n" +
				"  2. Skip until next version\n" +
				"  3. Skip\n\n" +
				"  enter continue · esc skip",
			wantLabel: "Skip until next version",
			wantKeys:  []string{"down", "enter"},
		},
		{
			name: "codex cursor already on option 2 moves once down to option 3",
			screen: "  Update available · 0.167.0 → 0.172.0\n\n" +
				"  1. Update now (runs `npm install -g @openai/codex`)\n" +
				"› 2. Skip\n" +
				"  3. Skip until next version\n\n" +
				"  enter continue · esc skip",
			wantLabel: "Skip until next version",
			wantKeys:  []string{"down", "enter"},
		},
		{
			name: "codex 2-choice fallback to Skip when Skip until next version absent",
			screen: "  Update available · 0.167.0 → 0.172.0\n\n" +
				"› 1. Update now (runs `npm install -g @openai/codex`)\n" +
				"  2. Skip\n\n" +
				"  enter continue · esc skip",
			wantLabel: "Skip",
			wantKeys:  []string{"down", "enter"},
		},
		{
			name: "claude interactive update prefers Skip until next version over Remind me later",
			screen: "╭────╮\n" +
				"│ Update available: 2.1.338\n" +
				"│ Install update?\n" +
				"│ ❯ 1. Install update\n" +
				"│   2. Remind me later\n" +
				"│   3. Skip until next version (esc)\n" +
				"╰────╯",
			wantLabel: "Skip until next version (esc)",
			wantKeys:  []string{"down", "down", "enter"},
		},
		{
			name: "claude 2-choice fallback to Remind me later",
			screen: "Claude Code update available (2.1.337 -> 2.1.338)\n" +
				"❯ 1. Install update\n" +
				"  2. Remind me later\n" +
				"Enter to confirm · Esc to cancel",
			wantLabel: "Remind me later",
			wantKeys:  []string{"down", "enter"},
		},
		{
			name: "claude 2-choice fallback to Not now",
			screen: "Update Claude Code?\n" +
				"❯ 1. Update now\n" +
				"  2. Not now\n" +
				"Enter to confirm · Esc to cancel",
			wantLabel: "Not now",
			wantKeys:  []string{"down", "enter"},
		},
		{
			name: "claude unnumbered cursor menu",
			screen: "New version available: 2.1.338\n\n" +
				"❯ Update now\n" +
				"  Skip\n" +
				"  Skip until next version\n\n" +
				"Enter to confirm · Esc to cancel",
			wantLabel: "Skip until next version",
			wantKeys:  []string{"down", "down", "enter"},
		},
		{
			name: "agy reserved numbered update prompt prefers Skip until next version",
			screen: "Antigravity CLI update available (1.5.26 → 1.6.0)\n" +
				"> 1. Install update\n" +
				"  2. Not now\n" +
				"  3. Skip until next version\n" +
				"↑/↓ Navigate · enter Confirm · esc Cancel",
			wantLabel: "Skip until next version",
			wantKeys:  []string{"down", "down", "enter"},
		},
		{
			name: "agy reserved 2-choice update prompt falls back to Later",
			screen: "New version available (1.6.0)\n" +
				"> 1. Update now\n" +
				"  2. Later\n" +
				"↑/↓ Navigate · enter Confirm · esc Cancel",
			wantLabel: "Later",
			wantKeys:  []string{"down", "enter"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			screen := tc.screen
			if tc.fixture != "" {
				screen = readDialogFixture(t, tc.fixture)
			}
			a, visible := visibleApproval(screen)
			if !visible {
				t.Fatalf("expected visible dialog, got %+v", a)
			}
			c, ok := matchAutoSkipCLIUpdate(a)
			if !ok {
				t.Fatalf("expected CLI update skip match for %q, choices=%+v", tc.name, a.Choices)
			}
			if oneLine(c.Label) != tc.wantLabel {
				t.Fatalf("picked %q, want %q", oneLine(c.Label), tc.wantLabel)
			}
			if !slices.Equal(c.Keys, tc.wantKeys) {
				t.Fatalf("keys = %v, want %v", c.Keys, tc.wantKeys)
			}
			// Must never also match command auto-approval.
			if cmdChoice, cmdOK := matchAutoApproveCommand(a); cmdOK {
				t.Fatalf("update dialog unexpectedly matched command approval: %+v", cmdChoice)
			}
		})
	}
}

func TestMatchAutoSkipCLIUpdateNegativeAndFailClosed(t *testing.T) {
	cases := []struct {
		name    string
		fixture string
		screen  string
	}{
		{
			name: "update modal without skip option fails closed",
			screen: "  Update available · 0.167.0 → 0.172.0\n\n" +
				"› 1. Update now (runs `npm install -g @openai/codex`)\n" +
				"  2. View release notes\n\n" +
				"  enter continue · esc skip",
		},
		{
			name: "update modal with only bare No fails closed",
			screen: "Update available: 2.1.338\n" +
				"Install update?\n" +
				"❯ 1. Install update\n" +
				"  2. No\n" +
				"Enter to confirm · Esc to cancel",
		},
		{
			name: "update modal with only Cancel fails closed",
			screen: "Update available!\n" +
				"› 1. Update now\n" +
				"  2. Cancel\n" +
				"Enter to confirm · Esc to cancel",
		},
		{
			name: "update modal with No exit fails closed",
			screen: "Update available!\n" +
				"› 1. Update now\n" +
				"  2. No, exit\n" +
				"Enter to confirm · Esc to cancel",
		},
		{
			name: "update modal with ambiguous same-tier skip choices fails closed",
			screen: "Update available!\n" +
				"› 1. Update now\n" +
				"  2. Skip\n" +
				"  3. Skip for now\n" +
				"Enter to confirm · Esc to cancel",
		},
		{
			name: "update heading with no install action choice fails closed",
			screen: "Update available: 2.1.338\n" +
				"❯ 1. Yes, load plugins\n" +
				"  2. Not now\n" +
				"Enter to confirm · Esc to cancel",
		},
		{
			name: "claude device re-enroll with Not now must not match",
			screen: "This computer was removed from your devices\n" +
				"❯ 1. Yes, register this computer again\n" +
				"  2. Not now\n" +
				"Enter to confirm · Esc to cancel",
		},
		{
			name: "non-update heading with Update now and Skip fails closed",
			screen: "Choose an option:\n" +
				"› 1. Update now\n" +
				"  2. Skip until next version\n" +
				"  Enter to confirm · Esc to cancel",
		},
		{
			name: "update file edit prompt must not match",
			screen: "Update file\n  README.md\n" +
				"❯ 1. Update now\n" +
				"  2. Skip\n" +
				"Enter to confirm · Esc to cancel",
		},
		{
			name: "scrollback update banner before folder access must not match",
			screen: "Update available · 0.167.0 → 0.172.0\n\n" +
				"Folder access\n  /workspace\n  Trust this folder?\n" +
				"› 1. Trust and continue\n" +
				"  2. Skip\n" +
				"  Enter to confirm · Esc to cancel",
		},
		{
			name: "scrollback update banner before login must not match",
			screen: "Update available: 2.1.338\n\n" +
				"Select login method:\n" +
				"> 1. Google OAuth\n" +
				"  2. Not now\n" +
				"↑/↓ Navigate · enter Confirm",
		},
		{
			name: "bash command mimicking update heading must not match",
			screen: "Bash command\n" +
				"  Update available\n" +
				"Do you want to proceed?\n" +
				"❯ 1. Update now\n" +
				"  2. Skip until next version",
		},
		{
			name: "codex user question with update labels must not match",
			screen: "Update available?\n" +
				"› 1. Update now\n" +
				"  2. Skip until next version\n" +
				"  enter submit · ⌃] skip · ⇧→ main prompt",
		},
		{
			name: "claude user question with Chat about this must not match",
			screen: "Update available\n" +
				"❯ 1. Update now\n" +
				"  2. Skip until next version\n" +
				"  3. Chat about this\n" +
				"Enter to select · Esc to cancel",
		},
		{name: "claude folder trust", fixture: "claude-folder-trust"},
		{name: "codex folder trust", fixture: "codex-folder-child"},
		{name: "agy login", fixture: "agy-login"},
		{name: "codex user question", fixture: "codex-question-expanded"},
		{name: "agy command dialog", screen: agyCommandDialog},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			screen := tc.screen
			if tc.fixture != "" {
				screen = readDialogFixture(t, tc.fixture)
			}
			a, visible := visibleApproval(screen)
			if !visible {
				t.Fatalf("case %q not visible", tc.name)
			}
			if c, ok := matchAutoSkipCLIUpdate(a); ok {
				t.Fatalf("unexpected CLI update skip match for %q: %+v", tc.name, c)
			}
		})
	}
}

func TestAutoSkipCLIUpdateWorkerGuardsAndQuietRecord(t *testing.T) {
	codexUpdate := readDialogFixture(t, "codex-update-npm")

	guardCases := []struct {
		name  string
		setup func(*Super, *Worker)
	}{
		{"disabled by default", func(sp *Super, _ *Worker) { sp.st.Settings.AutoApproveCommand = false }},
		{"paused delivery", func(sp *Super, _ *Worker) { sp.st.Settings.AutoApproveCommand = true; sp.st.Settings.Paused = true }},
		{"restricted worker", func(sp *Super, w *Worker) { sp.st.Settings.AutoApproveCommand = true; w.Restricted = true }},
		{"restricted launch", func(sp *Super, w *Worker) { sp.st.Settings.AutoApproveCommand = true; w.RestrictedLaunch = true }},
	}

	for _, tc := range guardCases {
		t.Run(tc.name, func(t *testing.T) {
			sp, f, w, _ := decisionTestSuper(t)
			f.panes[w.PaneID].screen = codexUpdate
			tc.setup(sp, w)
			sp.workerDialog(context.Background(), w)
			f.mu.Lock()
			keys := slices.Clone(f.panes[w.PaneID].sentKeys)
			f.mu.Unlock()
			if len(keys) != 0 {
				t.Fatalf("expected zero keys sent under %q, got %v", tc.name, keys)
			}
			if sp.lastAskLocked(w.PaneID) == nil {
				t.Fatalf("expected human DialogAsk under %q", tc.name)
			}
		})
	}

	t.Run("enabled skips codex update with dynamic keys and quiet event", func(t *testing.T) {
		sp, f, w, _ := decisionTestSuper(t)
		f.panes[w.PaneID].screen = codexUpdate
		sp.st.Settings.AutoApproveCommand = true

		sp.workerDialog(context.Background(), w)

		f.mu.Lock()
		keys := slices.Clone(f.panes[w.PaneID].sentKeys)
		f.mu.Unlock()
		if !slices.Equal(keys, []string{"down", "down", "enter"}) {
			t.Fatalf("sentKeys = %v, want [down down enter]", keys)
		}
		if len(sp.st.Entries) != 0 {
			t.Fatalf("expected no chat decision card, got %+v", sp.st.Entries)
		}
		if len(sp.notifyBuf) != 0 {
			t.Fatalf("expected no push/webhook notifications, got %d", len(sp.notifyBuf))
		}
		if len(sp.st.Triggers) != 1 || sp.st.Triggers[0].Source != "system" || sp.st.Triggers[0].Status != "delivered" ||
			!strings.Contains(sp.st.Triggers[0].Text, "自动跳过 CLI 升级") ||
			!strings.Contains(sp.st.Triggers[0].Text, "Skip until next version") {
			t.Fatalf("unexpected quiet system trigger: %+v", sp.st.Triggers)
		}
	})

	t.Run("reordered option 1 Skip until next version sends enter only", func(t *testing.T) {
		sp, f, w, _ := decisionTestSuper(t)
		f.panes[w.PaneID].screen = "  Update available · 0.167.0 → 0.172.0\n\n" +
			"› 1. Skip until next version\n" +
			"  2. Update now (runs `npm install -g @openai/codex`)\n" +
			"  3. Skip\n\n" +
			"  enter continue · esc skip"
		sp.st.Settings.AutoApproveCommand = true

		sp.workerDialog(context.Background(), w)

		f.mu.Lock()
		keys := slices.Clone(f.panes[w.PaneID].sentKeys)
		f.mu.Unlock()
		if !slices.Equal(keys, []string{"enter"}) {
			t.Fatalf("sentKeys = %v, want [enter]", keys)
		}
	})

	t.Run("fail-closed update modal without skip leaves human card", func(t *testing.T) {
		sp, f, w, _ := decisionTestSuper(t)
		f.panes[w.PaneID].screen = "  Update available · 0.167.0 → 0.172.0\n\n" +
			"› 1. Update now (runs `npm install -g @openai/codex`)\n" +
			"  2. View release notes\n\n" +
			"  enter continue · esc skip"
		sp.st.Settings.AutoApproveCommand = true

		sp.workerDialog(context.Background(), w)

		f.mu.Lock()
		keys := slices.Clone(f.panes[w.PaneID].sentKeys)
		f.mu.Unlock()
		if len(keys) != 0 {
			t.Fatalf("fail-closed update modal must send zero keys, got %v", keys)
		}
		if sp.lastAskLocked(w.PaneID) == nil {
			t.Fatal("expected human DialogAsk for fail-closed update modal")
		}
	})

	t.Run("consecutive startup update then folder trust only skips update", func(t *testing.T) {
		sp, f, w, _ := decisionTestSuper(t)
		sp.st.Settings.AutoApproveCommand = true
		sp.st.Settings.AskPermissions = true
		f.panes[w.PaneID].screen = codexUpdate

		sp.workerDialog(context.Background(), w)

		f.mu.Lock()
		f.panes[w.PaneID].screen = readDialogFixture(t, "codex-folder-child")
		f.mu.Unlock()
		sp.mu.Lock()
		w.Status = "blocked"
		delete(sp.lastAnswer, w.PaneID)
		sp.mu.Unlock()

		sp.workerDialog(context.Background(), w)

		f.mu.Lock()
		keys := slices.Clone(f.panes[w.PaneID].sentKeys)
		f.mu.Unlock()
		if !slices.Equal(keys, []string{"down", "down", "enter"}) {
			t.Fatalf("folder trust after update must not be auto-answered, got keys=%v", keys)
		}
		if sp.lastAskLocked(w.PaneID) == nil {
			t.Fatal("expected human DialogAsk for follow-up folder trust dialog")
		}
	})
}

func TestAutoSkipCLIUpdateOtherPanesAndRouter(t *testing.T) {
	codexUpdate := readDialogFixture(t, "codex-update-curl")

	t.Run("non-worker pane concurrent scan skips once", func(t *testing.T) {
		f := newFakeHerdr(t)
		sp := newRouterTestSuper(t, f)
		sp.st.Settings.AutoApproveCommand = true

		pane := f.add("w2", "dev", "codex-1", "codex", "/tmp/work")
		f.panes[pane].screen = codexUpdate
		f.panes[pane].status = "blocked"

		kind := "codex"
		name := "codex-1"
		list := []Agent{{PaneID: pane, Name: &name, Agent: &kind, AgentStatus: "blocked"}}

		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() { sp.autoApproveOtherPanes(context.Background(), list, "") })
		}
		wg.Wait()

		f.mu.Lock()
		keys := slices.Clone(f.panes[pane].sentKeys)
		f.mu.Unlock()
		if !slices.Equal(keys, []string{"down", "down", "enter"}) {
			t.Fatalf("non-worker pane sentKeys = %v, want single [down down enter]", keys)
		}
	})

	t.Run("router trustOwnDir skips update only when enabled and unpaused", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			enabled  bool
			paused   bool
			screen   string
			wantKeys []string
		}{
			{"disabled", false, false, codexUpdate, nil},
			{"paused", true, true, codexUpdate, nil},
			{"enabled update modal", true, false, codexUpdate, []string{"down", "down", "enter"}},
			{"enabled command modal ignored on router", true, false, agyCommandDialog, nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newFakeHerdr(t)
				sp := newRouterTestSuper(t, f)
				sp.st.Settings.AutoApproveCommand = tc.enabled
				sp.st.Settings.Paused = tc.paused

				routerPane := f.add("w0", routerLabel, routerName, "codex", sp.routerDir())
				f.panes[routerPane].screen = tc.screen
				f.panes[routerPane].status = "blocked"

				sp.trustOwnDir(context.Background(), routerPane)

				f.mu.Lock()
				keys := slices.Clone(f.panes[routerPane].sentKeys)
				f.mu.Unlock()
				if !slices.Equal(keys, tc.wantKeys) {
					t.Fatalf("%s: router sentKeys = %v, want %v", tc.name, keys, tc.wantKeys)
				}
			})
		}
	})
}

func TestAutoSkipCLIUpdateStopsWhenMutatedDuringSecondRead(t *testing.T) {
	codexUpdate := readDialogFixture(t, "codex-update-npm")

	for _, tc := range []struct {
		name   string
		mutate func(*Settings)
	}{
		{"paused during second read", func(s *Settings) { s.Paused = true }},
		{"disabled during second read", func(s *Settings) { s.AutoApproveCommand = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			pane := f.add("w1", "cx", "worker-cx", "codex", "/")
			f.panes[pane].screen, f.panes[pane].status = codexUpdate, "blocked"
			w := &Worker{Name: "worker-cx", Kind: "codex", Thread: mainThread, PaneID: pane, Status: "blocked"}
			sp.st.Workers[w.Name] = w
			sp.st.Settings.AutoApproveCommand = true

			inSecondRead := make(chan struct{})
			releaseRead := make(chan struct{})
			var reads atomic.Int32
			wrapHerdrDial(sp, f, func(method string, params map[string]any) bool {
				if method == "pane.read" && params["pane_id"] == pane && reads.Add(1) == 2 {
					close(inSecondRead)
					<-releaseRead
				}
				return false
			})

			done := make(chan struct{})
			go func() {
				defer close(done)
				sp.workerDialog(context.Background(), w)
			}()

			<-inSecondRead
			cur := sp.settings()
			tc.mutate(&cur)
			body, _ := json.Marshal(map[string]any{"settings": cur})
			rec := httptest.NewRecorder()
			sp.s.superSaveSettings(rec, httptest.NewRequest(http.MethodPost, "/api/super/settings", bytes.NewReader(body)))
			if rec.Code != http.StatusOK {
				t.Fatalf("save settings status %d: %s", rec.Code, rec.Body.String())
			}
			close(releaseRead)
			<-done

			f.mu.Lock()
			keys := slices.Clone(f.panes[pane].sentKeys)
			f.mu.Unlock()
			if len(keys) != 0 {
				t.Fatalf("expected zero keys sent after %s, got %v", tc.name, keys)
			}
		})
	}
}
