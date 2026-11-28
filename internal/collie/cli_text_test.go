package collie

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCLIMessageBody(t *testing.T) {
	type request struct {
		path string
		body map[string]string
	}
	requests := make(chan request, 2)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		requests <- request{r.URL.Path, body}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hub.Close()
	dir := t.TempDir()
	t.Setenv("COLLIE_HOME", dir)
	for name, value := range map[string]string{"addr": hub.URL, "token": "test-token"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	const diagnostic = "请检查未找到命令：example 的原因"
	const stdinText = diagnostic + "\nKeep `go test` and $PATH literal.\n"
	const ordinary = "Discuss command not found and no such file or directory."
	commands := []struct {
		name, path, key string
		args            []string
		fields          map[string]string
	}{
		{"reply", "/api/super/reply", "text", []string{"--re", "t1"}, map[string]string{"re": "t1"}},
		{"send", "/api/super/send", "text", []string{"worker", "--thread", "chat:other"}, map[string]string{"to": "worker", "thread": "chat:other"}},
		{"spawn", "/api/super/spawn", "task", []string{"--name", "worker"}, map[string]string{"name": "worker"}},
		{"report", "/api/super/report", "text", []string{"--worker", "worker"}, map[string]string{"worker": "worker"}},
		{"say", "/api/super/say", "text", nil, nil},
		{"timer", "/api/super/timers", "text", []string{"add", "in 30m", "--to", "worker"}, map[string]string{"spec": "in 30m", "target": "worker"}},
		{"hook", "/hooks/sample", "text", []string{"sample", "--from", "tester"}, map[string]string{"from": "tester"}},
	}
	type bodyCase struct {
		name  string
		args  []string
		stdin string
		want  string
	}
	stdinCases := []bodyCase{
		{"implicit stdin", nil, stdinText, stdinText},
		{"explicit stdin", []string{"-"}, stdinText, stdinText},
		{"ordinary positional text", []string{ordinary}, "", ordinary},
	}
	for _, cmd := range commands {
		cases := stdinCases
		if cmd.name != "timer" && cmd.name != "hook" {
			cases = append(cases,
				bodyCase{"reject positional diagnostic", []string{diagnostic}, "", ""},
				bodyCase{"force positional diagnostic", []string{diagnostic, "--force"}, "", diagnostic},
			)
		}
		for _, tc := range cases {
			t.Run(cmd.name+"/"+tc.name, func(t *testing.T) {
				stdin, err := os.CreateTemp(dir, "stdin")
				if err != nil {
					t.Fatal(err)
				}
				previous := os.Stdin
				os.Stdin = stdin
				t.Cleanup(func() {
					os.Stdin = previous
					if err := stdin.Close(); err != nil {
						t.Error(err)
					}
				})
				if _, err := stdin.WriteString(tc.stdin); err != nil {
					t.Fatal(err)
				}
				if _, err := stdin.Seek(0, 0); err != nil {
					t.Fatal(err)
				}

				err = cliCommands[cmd.name](slices.Concat(cmd.args, tc.args))
				if tc.want == "" {
					if err == nil || !strings.Contains(err.Error(), "<<'EOF'") || !strings.Contains(err.Error(), "--force") {
						t.Errorf("want diagnostic error with recovery steps, got %v", err)
					}
					select {
					case got := <-requests:
						t.Fatalf("rejected body reached the hub: %+v", got)
					default:
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				select {
				case got := <-requests:
					if got.path != cmd.path || got.body[cmd.key] != tc.want {
						t.Errorf("got %+v, want %s with %q", got, cmd.path, tc.want)
					}
					for key, want := range cmd.fields {
						if got.body[key] != want {
							t.Errorf("%s = %q, want %q", key, got.body[key], want)
						}
					}
				default:
					t.Fatal("no request reached the hub")
				}
			})
		}
	}
}

func TestShellDiagnostic(t *testing.T) {
	for _, text := range []string{
		"prefix bash: line 1: foo: command not found suffix",
		"bash: foo: command not found",
		"zsh: command not found: foo",
		"zsh:1: command not found: foo",
		"zsh:1: no such file or directory: ./foo",
		"zsh: ./foo: no such file or directory",
		"请检查未找到命令：示例",
	} {
		if !shellDiagnostic.MatchString(text) {
			t.Errorf("missed shell diagnostic in %q", text)
		}
	}
	for _, text := range []string{
		"Did you see \"command not found\"?",
		"Please report no such file or directory errors.",
		"zsh: explain command not found",
		"未找到命令：",
		"阅读 `$PATH` 和 `go test`。",
	} {
		if shellDiagnostic.MatchString(text) {
			t.Errorf("matched ordinary text %q", text)
		}
	}
}

func TestCLIHeredocTemplates(t *testing.T) {
	for _, example := range []string{
		"{{BIN}} reply --re t123 <<'EOF'\nHere is the result.\nEOF",
		"{{BIN}} send WORKER <<'EOF'\nCheck the log before retrying.\nEOF",
		"{{BIN}} spawn --name WORKER <<'EOF'\nInvestigate the failed build and report the cause.\nEOF",
	} {
		if !strings.Contains(routerDoc, example) {
			t.Errorf("router template missing %q", example)
		}
	}
	if prompt := workerBrief("/path/to/collie", &Worker{Name: "test", Thread: mainThread, Task: "test brief"}); !strings.Contains(prompt, "/path/to/collie report <<'EOF'\nYour report\nEOF") {
		t.Errorf("worker prompt missing heredoc example:\n%s", prompt)
	}
}
