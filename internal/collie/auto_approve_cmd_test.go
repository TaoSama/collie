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
	"testing"
	"time"
)

func TestMatchAutoApproveCommandPositive(t *testing.T) {
	cases := []struct {
		name      string
		screen    string
		wantLabel string
	}{
		{
			name: "agy run this command",
			screen: "Run this command?\n  go test ./...\n" +
				"> 1. Yes, allow once\n" +
				"  2. Yes, and always allow in this conversation for commands that start with 'go test'\n" +
				"  3. No, suggest changes\n" +
				"↑/↓ Navigate · enter Confirm · esc Cancel",
			wantLabel: "Yes, and always allow in this conversation for commands that start with 'go test'",
		},
		{
			name: "agy run command short",
			screen: "Run command?\n  npm test\n" +
				"> 1. Allow once\n" +
				"  2. Always allow\n" +
				"  3. Deny\n" +
				"↑/↓ Navigate · enter Confirm · esc Cancel",
			wantLabel: "Always allow",
		},
		{
			name: "agy allow this command",
			screen: "Allow this command?\n  make build\n" +
				"> 1. Allow once\n" +
				"  2. Yes, and always allow\n" +
				"  3. Cancel\n" +
				"↑/↓ Navigate · enter Confirm",
			wantLabel: "Yes, and always allow",
		},
		{
			name: "agy git describe command",
			screen: "Run this command?\n  git describe --tags\n" +
				"> 1. Yes, allow once\n" +
				"  2. Yes, and always allow in this conversation for commands that start with 'git describe'\n" +
				"  3. No, suggest changes\n" +
				"↑/↓ Navigate · enter Confirm · esc Cancel",
			wantLabel: "Yes, and always allow in this conversation for commands that start with 'git describe'",
		},
		{
			name: "codex session command",
			screen: "Would you like to run the following command?\n\n  $ npm test\n\n" +
				"› 1. Yes, proceed\n" +
				"  2. Yes, and don't ask again for this command in this session\n" +
				"  3. No, and tell Codex what to do differently\n" +
				"  Press enter to confirm or esc to cancel",
			wantLabel: "Yes, and don't ask again for this command in this session",
		},
		{
			name: "codex session command with quoted describe",
			screen: "Would you like to run the following command?\n\n  $ git describe --tags\n\n" +
				"› 1. Yes, proceed\n" +
				"  2. Yes, and don't ask again for 'git describe' in this session\n" +
				"  3. No, and tell Codex what to do differently\n" +
				"  Press enter to confirm or esc to cancel",
			wantLabel: "Yes, and don't ask again for 'git describe' in this session",
		},
		{
			name: "codex outside sandbox with always allow",
			screen: "Would you like to run the following command outside the sandbox?\n  $ cargo test\n" +
				"› 1. Yes, proceed\n" +
				"  2. Yes, and don't ask again for this command in this session\n" +
				"  3. No, and tell Codex what to do differently\n" +
				"  Press enter to confirm or esc to cancel",
			wantLabel: "Yes, and don't ask again for this command in this session",
		},
		{
			name: "claude bash explicit session-scoped approval",
			screen: "╭────╮\n│ Bash command\n│   git describe --always\n│ Do you want to proceed?\n" +
				"│ ❯ 1. Yes\n" +
				"│   2. Yes, and don't ask again for 'git describe' in this session\n" +
				"│   3. No, and tell Claude what to do differently (esc)\n╰────╯",
			wantLabel: "Yes, and don't ask again for 'git describe' in this session",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, visible := visibleApproval(tc.screen)
			if !visible {
				t.Fatalf("expected visible dialog, got %+v", a)
			}
			c, ok := matchAutoApproveCommand(a)
			if !ok {
				t.Fatalf("expected match for %q, choices=%+v", tc.name, a.Choices)
			}
			if oneLine(c.Label) != tc.wantLabel {
				t.Fatalf("picked %q, want %q", oneLine(c.Label), tc.wantLabel)
			}
		})
	}
}

func TestMatchAutoApproveCommandNegative(t *testing.T) {
	cases := []struct {
		name    string
		fixture string
		screen  string
	}{
		{
			name: "codex execpolicy prefix rule persists globally",
			screen: "Would you like to run the following command?\n\n  $ go test ./...\n\n" +
				"› 1. Yes, proceed\n" +
				"  2. Yes, and don't ask again for commands that start with `go test`\n" +
				"  3. No, and tell Codex what to do differently\n" +
				"  Press enter to confirm or esc to cancel",
		},
		{
			name: "claude bash project-level persistent rule",
			screen: "╭────╮\n│ Bash command\n│   go test ./...\n│ Do you want to proceed?\n" +
				"│ ❯ 1. Yes\n" +
				"│   2. Yes, and don't ask again for go test commands in /workspaces/repo\n" +
				"│   3. No, and tell Claude what to do differently (esc)\n╰────╯",
		},
		{
			name: "claude bash git describe project-level persistent rule",
			screen: "╭────╮\n│ Bash command\n│   git describe --always\n│ Do you want to proceed?\n" +
				"│ ❯ 1. Yes\n" +
				"│   2. Yes, and don't ask again for git describe commands in /workspaces/exit-tool\n" +
				"│   3. No, and tell Claude what to do differently (esc)\n╰────╯",
		},
		{
			name: "claude bash bare dont ask again persists to project settings",
			screen: "Bash command\n  git status --short\n\nDo you want to proceed?\n" +
				"⚠ Claude Code will automatically block this request in 0:45, to avoid holding up an unattended session\n" +
				"❯ 1. Yes\n" +
				"  2. Yes, and don't ask again\n" +
				"  3. No, and tell Claude what to do differently (esc)",
		},
		{
			name:   "option 2 is no cancel",
			screen: "Run this command?\n  git status\n> 1. Yes, run command\n  2. No, cancel\n↑/↓ Navigate · enter Confirm",
		},
		{
			name:   "claude 2-choice no",
			screen: testDialog,
		},
		{
			name:   "codex 2-choice no",
			screen: "Would you like to run the following command?\n  $ rm -rf /tmp/x\n› 1. Yes, proceed\n  2. No, and tell Codex what to do differently\n  Press enter to confirm or esc to cancel",
		},
		{
			name: "agy persist to settings.json in label",
			screen: "Run this command?\n  git status\n" +
				"> 1. Yes, allow once\n" +
				"  2. Yes, and always allow for commands that start with 'git status' (Persist to settings.json)\n" +
				"  3. No, suggest changes\n↑/↓ Navigate · enter Confirm",
		},
		{
			name: "agy persist to settings.json wrapped into desc",
			screen: "Run this command?\n  git status\n" +
				"> 1. Yes, allow once\n" +
				"  2. Yes, and always allow\n" +
				"     Persist to settings.json\n" +
				"  3. No, suggest changes\n↑/↓ Navigate · enter Confirm",
		},
		{
			name: "option 2 all projects",
			screen: "Run this command?\n  go test ./...\n" +
				"> 1. Allow once\n" +
				"  2. Always allow for all projects\n" +
				"  3. Deny\n↑/↓ Navigate · enter Confirm",
		},
		{name: "claude folder trust", fixture: "claude-folder-trust"},
		{name: "codex folder trust", fixture: "codex-folder-child"},
		{name: "agy login", fixture: "agy-login"},
		{name: "codex update", fixture: "codex-update-npm"},
		{name: "codex user question", fixture: "codex-question-expanded"},
		{
			name:   "codex hooks review",
			screen: "Hooks need review\n 1 hook is new or changed.\n Source: project\n› 1. Review hooks\n  2. Trust all and continue\n  Enter to confirm",
		},
		{
			name:   "claude read file",
			screen: "Read file\n  /tmp/notes.md\n\nDo you want to proceed?\n❯ 1. Yes\n  2. Yes, and don't ask again\n  3. No",
		},
		{
			name:   "claude edit file",
			screen: "Edit file\n  README.md\n\nDo you want to make this edit?\n❯ 1. Yes\n  2. Yes, allow all edits during this session\n  3. No",
		},
		{
			name:   "claude mcp server",
			screen: "Approve this project MCP server?\n\n  documentation\n❯ 1. Allow once\n  2. Always allow for this project\n  3. Deny",
		},
		{
			name:   "codex network access",
			screen: "Allow network access?\n\n  example.com\n› 1. Allow once\n  2. Always allow\n  3. Deny\n  Enter to confirm",
		},
		{
			name:   "agy browser tool",
			screen: "Allow this tool to open a browser?\n\n  Open example.com\n> 1. Allow once\n  2. Always allow\n  3. Deny\n↑/↓ Navigate · enter Confirm",
		},
		{
			name:   "agy file access",
			screen: "Allow access to /tmp/secret?\n> 1. Yes, allow once\n  2. Yes, and always allow in this conversation\n  3. No\n↑/↓ Navigate · enter Confirm",
		},
		{
			name: "scrollback bash command before edit file",
			screen: "Bash command\n  git status\nDo you want to proceed?\n\nEdit file\n  README.md\nDo you want to make this edit?\n" +
				"❯ 1. Yes\n  2. Yes, and don't ask again\n  3. No",
		},
		{
			name: "scrollback bash command before permission pending",
			screen: "Bash command\n  git status\nDo you want to proceed?\n\nPermission request pending\n" +
				"❯ 1. Yes\n  2. Yes, and don't ask again\n  3. No",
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
				t.Fatalf("fixture %q not visible", tc.name)
			}
			if c, ok := matchAutoApproveCommand(a); ok {
				t.Fatalf("unexpected auto-approve match for %q: %+v", tc.name, c)
			}
		})
	}
}

const agyCommandDialog = "Run this command?\n  go test ./...\n" +
	"> 1. Yes, allow once\n" +
	"  2. Yes, and always allow in this conversation for commands that start with 'go test'\n" +
	"  3. No, suggest changes\n" +
	"↑/↓ Navigate · enter Confirm · esc Cancel"

func TestAutoApproveCommandWorkerGuardsAndQuietRecord(t *testing.T) {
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
			f.panes[w.PaneID].screen = agyCommandDialog
			tc.setup(sp, w)
			sp.workerDialog(context.Background(), w)
			f.mu.Lock()
			keys := slices.Clone(f.panes[w.PaneID].sentKeys)
			f.mu.Unlock()
			if len(keys) != 0 {
				t.Fatalf("expected no keys sent under %q, got %v", tc.name, keys)
			}
			if sp.lastAskLocked(w.PaneID) == nil {
				t.Fatalf("expected fallback DialogAsk under %q", tc.name)
			}
		})
	}

	t.Run("enabled auto-approves option 2 quietly", func(t *testing.T) {
		sp, f, w, _ := decisionTestSuper(t)
		f.panes[w.PaneID].screen = agyCommandDialog
		sp.st.Settings.AutoApproveCommand = true

		sp.workerDialog(context.Background(), w)

		f.mu.Lock()
		keys := slices.Clone(f.panes[w.PaneID].sentKeys)
		f.mu.Unlock()
		if !slices.Equal(keys, []string{"down", "enter"}) {
			t.Fatalf("sentKeys = %v, want [down enter]", keys)
		}
		if len(sp.st.Entries) != 0 {
			t.Fatalf("expected no chat:main decision card or entries, got %+v", sp.st.Entries)
		}
		if len(sp.notifyBuf) != 0 {
			t.Fatalf("expected no push/webhook notifications, got %d", len(sp.notifyBuf))
		}
		if len(sp.st.Triggers) != 1 || sp.st.Triggers[0].Source != "system" || sp.st.Triggers[0].Status != "delivered" ||
			!strings.Contains(sp.st.Triggers[0].Text, "go test ./...") {
			t.Fatalf("expected quiet system delivered trigger, got %+v", sp.st.Triggers)
		}
	})
}

func TestAutoApproveCommandDedupeAndReset(t *testing.T) {
	sp, f, w, _ := decisionTestSuper(t)
	f.panes[w.PaneID].screen = agyCommandDialog
	sp.st.Settings.AutoApproveCommand = true
	ctx := context.Background()

	sp.workerDialog(ctx, w)
	// Simulate dialog still visible after dialogRedraw window without leaving blocked.
	sp.mu.Lock()
	w.Status = "blocked"
	sp.lastAnswer[w.PaneID] = time.Now().Add(-time.Minute)
	sp.mu.Unlock()
	sp.s.dialogs.mu.Lock()
	delete(sp.s.dialogs.panes, w.PaneID)
	sp.s.dialogs.mu.Unlock()

	sp.workerDialog(ctx, w)
	f.mu.Lock()
	firstKeys := slices.Clone(f.panes[w.PaneID].sentKeys)
	f.mu.Unlock()
	if len(firstKeys) != 2 {
		t.Fatalf("dedupe failed: sentKeys = %v, want single submission [down enter]", firstKeys)
	}
	if len(sp.st.Entries) != 0 || len(sp.st.Triggers) != 1 {
		t.Fatalf("slow redraw must not create chat card or extra trigger: entries=%d triggers=%d", len(sp.st.Entries), len(sp.st.Triggers))
	}

	// After the pane leaves blocked, cleanup clears lastAutoApprove so a later dialog works.
	sp.mu.Lock()
	sp.cleanupBlockedDialogsLocked([]Agent{{PaneID: w.PaneID, AgentStatus: "working"}}, map[string]bool{"": true})
	w.Status = "blocked"
	sp.mu.Unlock()

	sp.workerDialog(ctx, w)
	f.mu.Lock()
	afterKeys := slices.Clone(f.panes[w.PaneID].sentKeys)
	f.mu.Unlock()
	if len(afterKeys) != 4 {
		t.Fatalf("expected second approval after leaving blocked, sentKeys = %v", afterKeys)
	}
}

func TestAutoApproveCommandHotEnableViaAPIAndSettleOpenAsk(t *testing.T) {
	sp, f, w, _ := decisionTestSuper(t)
	f.panes[w.PaneID].screen = agyCommandDialog
	ctx := context.Background()

	// Start with setting off: open DialogAsk is recorded.
	sp.workerDialog(ctx, w)
	openAsk := sp.lastAskLocked(w.PaneID)
	if openAsk == nil || openAsk.Ask.Done != nil {
		t.Fatalf("expected open DialogAsk while feature is off, got %+v", openAsk)
	}

	// Save auto_approve_command=true via settings API: must hot-enable without router relaunch.
	cur := sp.settings()
	cur.AutoApproveCommand = true
	body, _ := json.Marshal(map[string]any{"settings": cur})
	rec := httptest.NewRecorder()
	sp.s.superSaveSettings(rec, httptest.NewRequest(http.MethodPost, "/api/super/settings", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("save settings status %d: %s", rec.Code, rec.Body.String())
	}
	if !sp.settings().AutoApproveCommand {
		t.Fatal("AutoApproveCommand not persisted in settings")
	}
	if sp.routerLaunchLocked().Options != nil {
		t.Fatalf("toggling AutoApproveCommand alone must not mark router launch options pending")
	}

	// Next blocked observation settles the already-open DialogAsk automatically.
	sp.workerDialog(ctx, w)
	if openAsk.Ask.Done == nil || openAsk.Ask.Done.By != byCollie {
		t.Fatalf("expected open DialogAsk settled by Collie, got %+v", openAsk.Ask.Done)
	}
}

func TestAutoApproveOtherPanesAndConcurrentRace(t *testing.T) {
	sp, f, w, _ := decisionTestSuper(t)
	sp.st.Settings.AutoApproveCommand = true
	w.Restricted = true
	f.panes[w.PaneID].screen = agyCommandDialog

	routerPane := f.add("w0", "collie", "collie", "claude", sp.routerDir())
	f.panes[routerPane].screen, f.panes[routerPane].status = agyCommandDialog, "blocked"

	otherPane := f.add("w2", "dev", "codex-1", "codex", "/tmp/work")
	f.panes[otherPane].screen = "Would you like to run the following command?\n  $ go test ./...\n" +
		"› 1. Yes, proceed\n" +
		"  2. Yes, and don't ask again for this command in this session\n" +
		"  3. No, and tell Codex what to do differently\n" +
		"  Press enter to confirm or esc to cancel"
	f.panes[otherPane].status = "blocked"

	agentKind := "codex"
	routerKind := "claude"
	otherName := "codex-1"
	routerStr := "collie"
	list := []Agent{
		{PaneID: routerPane, Name: &routerStr, Agent: &routerKind, AgentStatus: "blocked"},
		{PaneID: w.PaneID, Name: &w.Name, Agent: &routerKind, AgentStatus: "blocked"},
		{PaneID: otherPane, Name: &otherName, Agent: &agentKind, AgentStatus: "blocked"},
	}

	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() { sp.autoApproveOtherPanes(context.Background(), list, routerPane) })
	}
	wg.Wait()

	f.mu.Lock()
	otherKeys := slices.Clone(f.panes[otherPane].sentKeys)
	routerKeys := slices.Clone(f.panes[routerPane].sentKeys)
	restrictedKeys := slices.Clone(f.panes[w.PaneID].sentKeys)
	f.mu.Unlock()

	if !slices.Equal(otherKeys, []string{"down", "enter"}) {
		t.Fatalf("non-worker pane sentKeys = %v, want single [down enter]", otherKeys)
	}
	if len(routerKeys) != 0 {
		t.Fatalf("router pane must not be auto-approved, got %v", routerKeys)
	}
	if len(restrictedKeys) != 0 {
		t.Fatalf("restricted worker pane must not be auto-approved, got %v", restrictedKeys)
	}
}
