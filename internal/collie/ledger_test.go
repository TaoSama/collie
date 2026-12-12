package collie

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHumanLedgerLifecycle(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 12, 11, 0, 0, 0, time.Local)
	decision, err := addLedgerEntry(dir, "decision", "#e41", "", "use the absolute token threshold", at)
	if err != nil {
		t.Fatal(err)
	}
	todo, err := addLedgerEntry(dir, "todo", "e42", "context-slim", "finish the ledger CLI", at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if decision.ID != "l1" || decision.Status != "recorded" || decision.Re != "e41" {
		t.Fatalf("unexpected decision: %+v", decision)
	}
	if todo.ID != "l2" || todo.Status != "open" || todo.Task != "tasks/context-slim.md" {
		t.Fatalf("unexpected todo: %+v", todo)
	}
	ledger, err := loadLedger(dir)
	if err != nil {
		t.Fatal(err)
	}
	open := selectLedgerEntries(ledger, "", true, 50)
	if len(open) != 1 || open[0].ID != "l2" {
		t.Fatalf("open entries = %+v", open)
	}
	resolved, err := resolveLedgerEntry(dir, "l2", at.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Status != "done" || resolved.ResolvedAt == nil || !resolved.ResolvedAt.Equal(at.Add(2*time.Minute)) {
		t.Fatalf("resolved entry = %+v", resolved)
	}
	if _, err := resolveLedgerEntry(dir, "l2", at); err == nil {
		t.Fatal("resolving an already done todo succeeded")
	}
	ledger, err = loadLedger(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ledger.Entries) != 2 || ledger.Entries[0].Status != "recorded" || ledger.Entries[1].Status != "done" {
		t.Fatalf("reloaded ledger = %+v", ledger.Entries)
	}
	temps, err := filepath.Glob(filepath.Join(dir, "memory", ".collie-archive-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(temps) != 0 {
		t.Fatalf("temporary ledger files left behind: %v", temps)
	}
}

func TestLedgerRejectsGrowthBeyondRouterSyncLimit(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 12, 12, 30, 0, 0, time.Local)
	initial := humanLedger{Entries: []ledgerEntry{{
		ID: "l1", Kind: "decision", Status: "recorded", Re: "e1",
		Text: strings.Repeat("x", maxRouterFile-2048), CreatedAt: at,
	}}}
	if err := saveLedger(dir, initial); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(ledgerPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	files, err := readRouterFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if files["memory/ledger.json"].Big {
		t.Fatal("test setup already exceeds the Router sync limit")
	}

	_, err = addLedgerEntry(dir, "todo", "e2", "", strings.Repeat("y", 2048), at)
	if err == nil || !strings.Contains(err.Error(), "Router sync") {
		t.Fatalf("oversized ledger write error = %v", err)
	}
	after, readErr := os.ReadFile(ledgerPath(dir))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !bytes.Equal(after, before) {
		t.Fatal("rejected ledger write changed the mirrored file")
	}
}

func TestLedgerConcurrentAdds(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 12, 13, 0, 0, 0, time.Local)
	const count = 16
	start := make(chan struct{})
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := addLedgerEntry(dir, "todo", fmt.Sprintf("e%d", i), "", fmt.Sprintf("request %d", i), at)
			errs <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	ledger, err := loadLedger(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ledger.Entries) != count {
		t.Fatalf("concurrent adds left %d entries, want %d", len(ledger.Entries), count)
	}
	seen := map[string]bool{}
	for _, entry := range ledger.Entries {
		if seen[entry.ID] {
			t.Fatalf("duplicate ledger ID %q", entry.ID)
		}
		seen[entry.ID] = true
	}
}

func TestLedgerSubcommandHelp(t *testing.T) {
	dir := t.TempDir()
	for name, fn := range map[string]func(string, []string) error{
		"add": cliLedgerAdd, "list": cliLedgerList, "done": cliLedgerDone,
	} {
		t.Run(name, func(t *testing.T) {
			if err := fn(dir, []string{"--help"}); err != nil {
				t.Fatalf("--help returned %v", err)
			}
		})
	}
}

func TestLedgerSelectionAndValidation(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 12, 12, 0, 0, 0, time.Local)
	for _, tc := range []struct{ kind, re, task, text string }{
		{"", "e1", "", "missing kind"},
		{"todo", "", "", "missing source"},
		{"todo", "e1", "../escape", "bad task"},
	} {
		if _, err := addLedgerEntry(dir, tc.kind, tc.re, tc.task, tc.text, at); err == nil {
			t.Fatalf("addLedgerEntry(%+v) succeeded", tc)
		}
	}
	for _, kind := range []string{"todo", "decision", "todo"} {
		if _, err := addLedgerEntry(dir, kind, "e1", "", kind, at); err != nil {
			t.Fatal(err)
		}
	}
	ledger, err := loadLedger(dir)
	if err != nil {
		t.Fatal(err)
	}
	latest := selectLedgerEntries(ledger, "", false, 2)
	if len(latest) != 2 || latest[0].ID != "l3" || latest[1].ID != "l2" {
		t.Fatalf("latest entries = %+v", latest)
	}
	decisions := selectLedgerEntries(ledger, "decision", false, 0)
	if len(decisions) != 1 || decisions[0].ID != "l2" {
		t.Fatalf("decisions = %+v", decisions)
	}
	if err := os.WriteFile(ledgerPath(dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadLedger(dir); err == nil {
		t.Fatal("malformed ledger loaded without an error")
	}
}
