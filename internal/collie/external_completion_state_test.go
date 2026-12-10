package collie

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDesktopSessionsPreserveListedTurnState(t *testing.T) {
	desktopCache.Lock()
	desktopCache.at, desktopCache.app = time.Now(), false
	desktopCache.rows = []desktopRow{
		{id: "cx-run", kind: "codex", surface: surfaceCLI, session: "codex-run", running: true},
		{id: "cx-rest-cli", kind: "codex", surface: surfaceCLI, session: "codex-rest-cli"},
		{id: "ag-wait", kind: "agy", surface: surfaceCLI, session: "agy-wait", waiting: true},
		{id: "cx-rest-desktop", kind: "codex", surface: surfaceDesktop, session: "codex-rest-desktop"},
		{id: "cx-herdr", kind: "codex", surface: surfaceCLI, session: "herdr", running: true},
	}
	desktopCache.Unlock()
	t.Cleanup(forgetDesktopRows)

	codexRun := &External{Session: "codex-run", Kind: "codex"}
	codexRestCLI := &External{Session: "codex-rest-cli", Kind: "codex"}
	agyWait := &External{Session: "agy-wait", Kind: "agy"}
	listed := map[string]*External{
		"codex-run": codexRun, "codex-rest-cli": codexRestCLI, "agy-wait": agyWait, "herdr": nil,
	}
	out := (&Server{home: t.TempDir()}).desktopSessions(nil, listed, time.Now())
	if len(out) != 1 || out[0].Session != "codex-rest-desktop" {
		t.Fatalf("desktopSessions returned %+v, want only the unlisted desktop row", out)
	}
	if got := out[0]; got.Status != "idle" || got.Live {
		t.Fatalf("resting Codex desktop = status %q live %v, want idle with live=false", got.Status, got.Live)
	}
	for name, tc := range map[string]struct {
		got  *External
		want string
	}{
		"working":     {codexRun, "working"},
		"resting CLI": {codexRestCLI, "idle"},
		"waiting":     {agyWait, "waiting"},
	} {
		if tc.got.Status != tc.want {
			t.Errorf("%s status = %q, want %q", name, tc.got.Status, tc.want)
		}
	}
}

func TestTranscriptSourceVersionReachesPatchJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	line := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"list files"}]}}`
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := transcriptSourceModTime(path, "codex"); !got.Equal(fi.ModTime()) {
		t.Fatalf("source mtime = %v, want %v", got, fi.ModTime())
	}
	tr := newTranscript(path, "codex")
	if !tr.update() {
		t.Fatal("initial transcript update did not read the fixture")
	}
	if !tr.sourceUpdated.Equal(fi.ModTime()) {
		t.Fatalf("transcript source mtime = %v, want %v", tr.sourceUpdated, fi.ModTime())
	}
	var sync msgSync
	patch := sync.patch(tr)
	if patch == nil {
		t.Fatal("initial patch is nil")
	}
	patch.SourceUpdated = tr.sourceUpdated
	data, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		SourceUpdated time.Time `json:"source_updated"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.SourceUpdated.Equal(fi.ModTime()) {
		t.Fatalf("patch source_updated = %v, want %v", decoded.SourceUpdated, fi.ModTime())
	}
	zero, err := json.Marshal(msgPatch{})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(zero, &fields); err != nil {
		t.Fatal(err)
	}
	if _, present := fields["source_updated"]; present {
		t.Fatalf("zero source_updated must be omitted, got %s", zero)
	}
}
