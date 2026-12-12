package collie

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readRouterManualAndHelp(t *testing.T, dir string, topics ...string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "ROUTER.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, topic := range topics {
		body, err := os.ReadFile(filepath.Join(dir, "help", topic+".md"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, body...)
	}
	return string(raw)
}

func TestSplitAndReadRouterHelp(t *testing.T) {
	doc := "# Router\nkeep\n<!-- help:cli -->\n## CLI\n{{BIN}} reply\n<!-- /help:cli -->\ntail\n"
	manual, topics, err := splitRouterHelp(doc)
	if err != nil {
		t.Fatal(err)
	}
	if manual != "# Router\nkeep\ntail\n" || len(topics) != 1 {
		t.Fatalf("manual = %q, topics = %+v", manual, topics)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "help"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "help", "stale.md"), []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	render := strings.NewReplacer("{{BIN}}", "/opt/collie", "{{WB}}", "").Replace
	topics["workbench"] = "{{WB}}\n"
	if err := writeRouterHelpFiles(dir, topics, render); err != nil {
		t.Fatal(err)
	}
	body, err := readRouterHelp(dir, "cli")
	if err != nil {
		t.Fatal(err)
	}
	if body != "## CLI\n/opt/collie reply\n" {
		t.Fatalf("help body = %q", body)
	}
	stale, err := os.ReadFile(filepath.Join(dir, "help", "stale.md"))
	if err != nil || string(stale) != "stale" {
		t.Fatalf("user help file changed: %q, %v", stale, err)
	}
	disabled, err := os.ReadFile(filepath.Join(dir, "help", "workbench.md"))
	if err != nil || len(disabled) != 0 {
		t.Fatalf("disabled help topic = %q, %v", disabled, err)
	}
}

func TestRouterHelpReadsCurrentManualSections(t *testing.T) {
	sp := &Super{s: &Server{}, dir: t.TempDir(), bin: "collie", st: &State{}}
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatal(err)
	}
	manual, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(manual), "<!-- help:") {
		t.Fatal("generated up-front manual retains a help marker")
	}
	rich, err := readRouterHelp(sp.routerDir(), "richtext")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rich, "Fenced `kpi`") || strings.Contains(rich, "## Memory") {
		t.Fatalf("wrong richtext section:\n%s", rich)
	}
	cli, err := readRouterHelp(sp.routerDir(), "cli")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cli, "collie spawn") || strings.Contains(cli, "## Task follow-up") {
		t.Fatalf("wrong CLI section:\n%s", cli)
	}
	if _, err := readRouterHelp(sp.routerDir(), "../secret"); err == nil {
		t.Fatal("unsafe help topic succeeded")
	}
	timers, err := readRouterHelp(sp.routerDir(), "timers")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# prints", "reply --re t97 --check", "timer rm m41"} {
		if !strings.Contains(timers, want) {
			t.Fatalf("timers help lost %q:\n%s", want, timers)
		}
	}
	if _, err := readRouterHelp(t.TempDir(), "cli"); err == nil || !strings.Contains(err.Error(), "Router working directory") {
		t.Fatalf("missing manual error is not actionable: %v", err)
	}
}

func TestSplitRouterHelpRejectsBadMarkers(t *testing.T) {
	for _, doc := range []string{
		"<!-- help:bad topic -->\nx\n<!-- /help:bad topic -->\n",
		"<!-- help:cli -->\nx\n",
		"<!-- /help:cli -->\n",
	} {
		if _, _, err := splitRouterHelp(doc); err == nil {
			t.Fatalf("splitRouterHelp(%q) succeeded", doc)
		}
	}
}
