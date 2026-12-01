package collie

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeliveryArtifactsUseSuccessfulWritesAttachmentsAndReplyLinks(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"preview.html", "failed.md", "shot.png", "notes.md", "shell.md", "changed.go", ".env"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("content"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("preview.html", filepath.Join(dir, "alias.html")); err != nil {
		t.Fatal(err)
	}
	files := &deliveryArtifacts{server: &Server{home: t.TempDir()}, calls: map[string]deliveryArtifactCall{}, seen: map[string]bool{}}
	read := func(format string, row any) {
		t.Helper()
		body, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		files.read(body, format, dir)
	}
	claude := func(kind string, blocks ...map[string]any) {
		read("claude", map[string]any{"type": kind, "timestamp": time.Now().Add(-time.Second),
			"message": map[string]any{"content": blocks}})
	}
	claude("assistant",
		map[string]any{"type": "tool_use", "id": "write", "name": "Write", "input": map[string]string{"file_path": "preview.html"}},
		map[string]any{"type": "tool_use", "id": "failed", "name": "Edit", "input": map[string]string{"file_path": "failed.md"}},
		map[string]any{"type": "tool_use", "id": "shell", "name": "Bash", "input": map[string]string{"command": "cat > shell.md <<'EOF'\nreport\nEOF"}})
	claude("user",
		map[string]any{"type": "tool_result", "tool_use_id": "write", "content": "Written"},
		map[string]any{"type": "tool_result", "tool_use_id": "failed", "is_error": true},
		map[string]any{"type": "tool_result", "tool_use_id": "shell", "content": ""})
	read("claude", map[string]any{"type": "attachment", "attachment": map[string]string{"type": "screenshot", "path": "shot.png"}})
	claude("assistant", map[string]any{"type": "text", "text": "[Preview](alias.html) [Notes](notes.md) [Missing](missing.md) [Config](.env)"})
	read("codex", map[string]any{"type": "response_item", "payload": map[string]string{
		"type": "custom_tool_call", "name": "apply_patch", "call_id": "patch"}})
	read("codex", map[string]any{"type": "response_item", "payload": map[string]string{
		"type": "custom_tool_call_output", "call_id": "patch", "output": "Success. Updated the following files:\nM changed.go"}})
	want := map[string]string{"preview.html": "html", "shot.png": "image", "notes.md": "document", "shell.md": "document", "changed.go": "file"}
	for _, item := range files.items {
		if want[item.Name] != item.Kind || item.Path != filepath.Join(dir, item.Name) {
			t.Fatalf("unexpected artifact %+v", item)
		}
		delete(want, item.Name)
	}
	if len(want) > 0 {
		t.Fatalf("missing artifacts: %v", want)
	}
}

func TestDeliveryBranchUsesPushAfterCheckoutChanges(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	checkout, remote := filepath.Join(root, "checkout"), filepath.Join(root, "remote repo.git")
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := deliveryGit(ctx, dir, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return out
	}
	git(root, "init", "--bare", remote)
	git(root, "init", "-b", "work", checkout)
	git(checkout, "remote", "add", "origin", remote)
	git(checkout, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "Deliver report")
	sha := git(checkout, "rev-parse", "HEAD")
	started := time.Now()
	cmd := exec.CommandContext(ctx, "git", "push", "-u", "origin", "work")
	cmd.Dir = checkout
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("push: %v %s", err, out)
	}
	pushes := deliveryResultPushes(deliveryPushCall{dir: checkout, at: started}, time.Now(), string(out))
	if len(pushes) != 1 || pushes[0].Destination != remote {
		t.Fatalf("push evidence = %+v; output = %q", pushes, out)
	}
	got := discoverDeliveryBranch(ctx, checkout, pushes)
	if got == nil || got.Name != "work" || got.SHA != sha || got.Title != "Deliver report" || got.Merged != "" {
		t.Fatalf("pushed branch = %+v", got)
	}
	git(checkout, "checkout", "-b", "main")
	git(checkout, "push", "origin", "main")
	got = discoverDeliveryBranch(ctx, checkout, pushes)
	if got == nil || got.SHA != sha || got.Merged != "main" {
		t.Fatalf("merged task branch = %+v", got)
	}
	pushes[0].Head = strings.Repeat("f", 8)
	if got := discoverDeliveryBranch(ctx, checkout, pushes); got != nil {
		t.Fatalf("unverified commit was associated: %+v", got)
	}
}
