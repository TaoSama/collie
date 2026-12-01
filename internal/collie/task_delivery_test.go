package collie

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeliveryPRURL(t *testing.T) {
	const valid = "https://github.com/example/project/pull/12"
	for _, input := range []string{valid, valid + "/?tab=files#diff"} {
		if got := parseDeliveryPR(input).URL(); got != valid {
			t.Fatalf("parse %q = %q", input, got)
		}
	}
	for _, input := range []string{
		"https://github.com.example.com/example/project/pull/12",
		"https://example@github.com/example/project/pull/12",
		"https://github.com/example/../pull/12",
		"https://github.com/example/project/issues/12",
		"https://github.com/example/project/pull/999999999999999999999999999999",
	} {
		if got := parseDeliveryPR(input).URL(); got != "" {
			t.Fatalf("accepted %q as %q", input, got)
		}
	}
}

func TestDeliveryPushFromToolResult(t *testing.T) {
	cwd := t.TempDir()
	at := time.Date(2026, 1, 1, 12, 30, 2, 0, time.UTC)
	output := "Process exited with code 0\nOutput:\nTo github.com:Example/Project.git\n   1234567..89abcde  work -> work\n"
	transcriptRow := func(stamp time.Time, payload map[string]string) []byte {
		t.Helper()
		line, err := json.Marshal(map[string]any{"type": "response_item", "timestamp": stamp, "payload": payload})
		if err != nil {
			t.Fatal(err)
		}
		return line
	}
	call := transcriptRow(at, map[string]string{
		"type": "function_call", "name": "exec_command", "call_id": "push",
		"arguments": `{"cmd":"git -C ../worktree push origin HEAD","workdir":` + quoteForDeliveryTest(t, cwd) + `}`,
	})
	for _, test := range []struct {
		name, output string
		since        time.Time
		want         bool
	}{
		{"same run", output, at, true},
		{"earlier run", output, at.Add(time.Nanosecond), false},
		{"failed command", strings.Replace(output, "code 0", "code 1", 1), at, false},
		{"already up to date", "Process exited with code 0\nOutput:\nEverything up-to-date", at, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := transcriptRow(at.Add(time.Second), map[string]string{"type": "function_call_output", "call_id": "push", "output": test.output})
			calls := map[string]deliveryPushCall{}
			deliveryPushLine(call, "codex", cwd, test.since, calls)
			got := deliveryPushLine(result, "codex", cwd, test.since, calls)
			if !test.want {
				if len(got) != 0 {
					t.Fatalf("unexpected push: %+v", got)
				}
			} else if len(got) != 1 || got[0].Repo != "example/project" || got[0].Branch != "work" ||
				got[0].Head != "89abcde" || got[0].Dir != filepath.Join(cwd, "..", "worktree") {
				t.Fatalf("push = %+v", got)
			}
		})
	}
}

func quoteForDeliveryTest(t *testing.T, value string) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestDeliveryPullDiscoveryRequiresSameHeadAndPush(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "work"}, {"remote", "add", "origin", "https://github.com/example/project.git"},
		{"-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "first"},
	} {
		if _, err := deliveryGit(ctx, dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	head, err := deliveryGit(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	gh := `#!/bin/sh
case "$6" in
  repos/example/project/pulls)
    case "$DELIVERY_TEST_LIST" in
      missing) printf '[]' ;;
      failure) exit 1 ;;
      *) printf '[%s]' "$DELIVERY_TEST_PR" ;;
    esac ;;
  repos/example/project/pulls/12) printf '%s' "$DELIVERY_TEST_PR" ;;
  *) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	pr := strings.ReplaceAll(`{"number":12,"title":"Deliver project","html_url":"https://github.com/example/project/pull/12","state":"open","head":{"sha":"@HEAD@","ref":"work","repo":{"full_name":"example/project"}},"base":{"ref":"main","repo":{"full_name":"example/project"}}}`, "@HEAD@", head)
	push := deliveryPush{Dir: dir, Repo: "example/project", Branch: "work", Head: head[:8]}
	for _, test := range []struct {
		name, list, pr, status string
		pushes                 []deliveryPush
		fails                  bool
	}{
		{"linked", "", pr, "linked", []deliveryPush{push}, false},
		{"stale push", "", pr, "unknown", []deliveryPush{{Dir: dir, Repo: push.Repo, Branch: push.Branch, Head: "ffffffff"}}, false},
		{"unproven", "", pr, "unknown", nil, false},
		{"no PR", "missing", pr, "none", nil, false},
		{"query error", "failure", pr, "unknown", []deliveryPush{push}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("DELIVERY_TEST_LIST", test.list)
			t.Setenv("DELIVERY_TEST_PR", test.pr)
			got, err := discoverDeliveryPull(ctx, dir, test.pushes)
			if (err != nil) != test.fails || got.Status != test.status {
				t.Fatalf("discovery = %+v, %v; want %s", got, err, test.status)
			}
			if got.Status == "linked" && (got.PR == nil || got.PR.Repository != "project" || got.PR.Head != head) {
				t.Fatalf("linked PR = %+v", got.PR)
			}
		})
	}
}

func TestDeliveryBindingSurvivesReloadAndRejectsStaleWrite(t *testing.T) {
	sp, _, call := newPendingTestEnv(t)
	task := "tasks/project.md"
	file := filepath.Join(sp.memDir(), task)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("# Project\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := "/api/super/task/delivery?path=" + task
	if rec := call("GET", path, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"unknown"`) {
		t.Fatalf("unbound task: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", path, map[string]string{"url": "https://example.com/project/pull/1"}); rec.Code != 400 {
		t.Fatalf("invalid URL response: %d %s", rec.Code, rec.Body)
	}

	before := deliveryBinding{}
	first := deliveryBinding{URL: "https://github.com/example/project/pull/1", Machine: "node"}
	next := deliveryBinding{URL: "https://github.com/example/project/pull/2"}
	if err := sp.saveDeliveryBinding(task, before, first); err != nil {
		t.Fatal(err)
	}
	if err := sp.saveDeliveryBinding(task, before, next); err != errTaskConflict {
		t.Fatalf("stale update: %v", err)
	}
	_, _, got, err := sp.taskDeliverySnapshot(task)
	if err != nil || got != first {
		t.Fatalf("read from DB: %+v %v", got, err)
	}
	if err := sp.saveDeliveryBinding(task, got, next); err != nil {
		t.Fatal(err)
	}
	_, _, got, err = sp.taskDeliverySnapshot(task)
	if err != nil || got != next {
		t.Fatalf("updated binding in DB: %+v %v", got, err)
	}
}
