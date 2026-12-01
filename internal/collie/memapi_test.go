package collie

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSuperMemoryTasks(t *testing.T) {
	sp := &Super{dir: t.TempDir()}
	dir := sp.memDir()
	for name, body := range map[string]string{
		"notes/note.md": "note", "tasks/active.md": "active",
		"tasks/done/archived.md": "finished", "tasks/subdir.md/other.md": "other",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	resp := httptest.NewRecorder()
	(&Server{sup: sp}).superMemory(resp, httptest.NewRequest("GET", "/api/super/memory?area=tasks", nil))
	var out struct {
		Files []memFile `json:"files"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Files) != 1 || out.Files[0].Name != "tasks/active.md" || out.Files[0].Text != "active" {
		t.Fatalf("tasks response = %s", resp.Body)
	}
}

func TestSuperMemoryClosedTasks(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	sp := &Super{dir: t.TempDir(), st: &State{TaskFollowups: map[string]*TaskFollowup{
		"tasks/archived.md": {ClosedAt: now.Add(-2 * time.Hour), Detail: "按要求取消"},
		"tasks/moving.md":   {ClosedAt: now.Add(-time.Hour), Detail: "通过回归"},
		"tasks/old.md":      {ClosedAt: now.AddDate(0, 0, -4), Detail: "已结案"},
	}}}
	dir := sp.memDir()
	for name, mod := range map[string]time.Time{
		"tasks/active.md":        now,
		"tasks/done/archived.md": now,
		"tasks/done/legacy.md":   now.Add(-3 * time.Hour),
		"tasks/done/stale.md":    now.AddDate(0, 0, -4),
		"tasks/done/old.md":      now,
		"tasks/done/nested/x.md": now,
		"tasks/moving.md":        now,
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	resp := httptest.NewRecorder()
	(&Server{sup: sp}).superMemory(resp, httptest.NewRequest("GET", "/api/super/memory?area=closed-tasks", nil))
	var out struct {
		Files []closedTaskFile `json:"files"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if resp.Code != 200 || len(out.Files) != 3 ||
		out.Files[0].Name != "tasks/moving.md" || out.Files[0].Detail != "通过回归" ||
		!out.Files[0].ClosedAt.Equal(now.Add(-time.Hour)) ||
		out.Files[1].Name != "tasks/done/archived.md" || out.Files[1].Detail != "按要求取消" ||
		out.Files[2].Name != "tasks/done/legacy.md" || !out.Files[2].ClosedAt.IsZero() ||
		out.Files[2].Text != "tasks/done/legacy.md" {
		t.Fatalf("closed tasks response = %s", resp.Body)
	}
}

func TestDropIndexLine(t *testing.T) {
	index := filepath.Join(t.TempDir(), "index.md")
	in := "# Notes\n\nOne line per file in this folder.\n- agents.md — agent 惯例\n- codex-agents.md — Codex 的\n- [机器](notes/agents.md)\n- agy.md：agy 配置\n"
	if err := os.WriteFile(index, []byte(in), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := dropIndexLine(index, "agents.md"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	want := "# Notes\n\nOne line per file in this folder.\n- codex-agents.md — Codex 的\n- agy.md：agy 配置\n"
	if string(b) != want {
		t.Fatalf("index =\n%s\nwant\n%s", b, want)
	}
	if err := dropIndexLine(filepath.Join(t.TempDir(), "missing.md"), "agents.md"); err != nil {
		t.Fatalf("missing index: %v", err)
	}
}

func TestMemRel(t *testing.T) {
	for path, want := range map[string]bool{
		"notes/agents.md": true, "tasks/done/x.md": true, "instructions.md": true,
		"messages.md": false, "../memory.md": false, "/etc/x.md": false, "notes/x.txt": false,
	} {
		if _, ok := memRel(path); ok != want {
			t.Errorf("memRel(%q) = %v, want %v", path, ok, want)
		}
	}
}
