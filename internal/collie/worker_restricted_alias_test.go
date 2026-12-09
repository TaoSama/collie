package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// ccsAlias mirrors a real gateway launcher alias: gateway env, a token
// reference, sub-agent model mapping, a pinned model and bypass switches that
// the restricted launch must strip.
func ccsTestAlias() LauncherAlias {
	a, ok := parseLauncher("ccs",
		`ANTHROPIC_BASE_URL="http://10.0.0.1:8317" `+
			`ANTHROPIC_AUTH_TOKEN="$OPENAI_API_KEY" `+
			`CLAUDE_CODE_EVEN_MORE_DANGEROUSLY_SKIP_PERMISSIONS=1 `+
			`CLAUDE_CODE_SUBAGENT_MODEL="sonnet" `+
			`ANTHROPIC_DEFAULT_SONNET_MODEL="seed-code" `+
			`ANTHROPIC_DEFAULT_HAIKU_MODEL="seed-code" `+
			`CLAUDE_CODE_AUTO_COMPACT_WINDOW="500000" `+
			`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE="95" `+
			`claude --model "seed-code[1m]" --dangerously-skip-permissions`)
	if !ok {
		panic("test alias failed to parse")
	}
	return a
}

func restrictedTestArgs() []string {
	return slices.Concat(
		restrictedWorkerArgs("claude"),
		[]string{"--disallowedTools", restrictedReadOnlyTools},
	)
}

func TestRestrictedEnvAssignment(t *testing.T) {
	for _, tc := range []struct {
		name, env, value, want string
		ok                     bool
	}{
		{"reference", "ANTHROPIC_AUTH_TOKEN", "$OPENAI_API_KEY", "ANTHROPIC_AUTH_TOKEN=$OPENAI_API_KEY", true},
		{"braced reference", "ANTHROPIC_AUTH_TOKEN", "${OPENAI_API_KEY}", "ANTHROPIC_AUTH_TOKEN=${OPENAI_API_KEY}", true},
		{"literal url", "ANTHROPIC_BASE_URL", "http://10.0.0.1:8317", "ANTHROPIC_BASE_URL=http://10.0.0.1:8317", true},
		{"literal with space", "CLAUDE_CODE_SUBAGENT_MODEL", "a b", `CLAUDE_CODE_SUBAGENT_MODEL='a b'`, true},
		{"mixed reference", "ANTHROPIC_BASE_URL", "https://$HOST/path", "ANTHROPIC_BASE_URL=https://$HOST/path", true},
		{"bypass env", restrictedBypassEnv, "1", "", false},
		{"not allowlisted", "PATH", "/usr/bin", "", false},
		{"empty value", "ANTHROPIC_BASE_URL", "", "", false},
		{"command substitution", "ANTHROPIC_AUTH_TOKEN", "$(cat /etc/passwd)", "", false},
		{"backtick", "ANTHROPIC_AUTH_TOKEN", "`cat /etc/passwd`", "", false},
		{"semicolon", "ANTHROPIC_BASE_URL", "http://x;rm", "", false},
		{"dollar only", "ANTHROPIC_BASE_URL", "$", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := restrictedEnvAssignment(tc.env, tc.value)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("restrictedEnvAssignment(%q, %q) = %q, %t; want %q, %t", tc.env, tc.value, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestRestrictedAliasLineKeepsGatewayAndStripsBypass(t *testing.T) {
	a := ccsTestAlias()
	line, err := restrictedAliasLine(&a, restrictedTestArgs())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ANTHROPIC_BASE_URL=http://10.0.0.1:8317",
		"ANTHROPIC_AUTH_TOKEN=$OPENAI_API_KEY",
		"CLAUDE_CODE_SUBAGENT_MODEL=sonnet",
		"ANTHROPIC_DEFAULT_SONNET_MODEL=seed-code",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL=seed-code",
		"CLAUDE_CODE_AUTO_COMPACT_WINDOW=500000",
		"CLAUDE_AUTOCOMPACT_PCT_OVERRIDE=95",
		"claude",
		"--model", "seed-code[1m]",
		"--permission-mode", "default",
		"--disallowedTools", "Edit,Write,NotebookEdit",
		"disableBypassPermissionsMode",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("safe line missing %q:\n%s", want, line)
		}
	}
	for _, banned := range []string{
		"ccs", // the alias name itself must never be typed
		restrictedBypassEnv,
		"--dangerously-skip-permissions",
		"--dangerously-bypass-approvals-and-sandbox",
	} {
		if strings.Contains(line, banned) {
			t.Errorf("safe line leaks %q:\n%s", banned, line)
		}
	}
}

func TestRestrictedAliasLineRejectsUnsafeInputs(t *testing.T) {
	a := ccsTestAlias()
	if _, err := restrictedAliasLine(&a, append([]string{"--dangerously-skip-permissions"}, restrictedTestArgs()...)); err == nil {
		t.Fatal("a bypass flag in extra args must fail")
	}
	noRaw := a
	noRaw.rawEnv, noRaw.raw = nil, nil
	if _, err := restrictedAliasLine(&noRaw, restrictedTestArgs()); err == nil {
		t.Fatal("an alias without local environment must fail")
	}
	// An allowlisted variable with an unsafe value fails the whole launch:
	// silently dropping the gateway would route the agent somewhere unintended.
	for _, bad := range []string{
		"http://x`whoami`",
		"http://x;rm -rf /",
		"$(cat /etc/passwd)",
	} {
		badAlias := a
		badAlias.rawEnv = map[string]string{"ANTHROPIC_BASE_URL": bad}
		badAlias.Env = []string{"ANTHROPIC_BASE_URL"}
		if _, err := restrictedAliasLine(&badAlias, restrictedTestArgs()); err == nil {
			t.Fatalf("unsafe allowlisted value %q must fail closed, not launch without it", bad)
		}
	}
	missing := a
	missing.Env = append(slices.Clone(a.Env), "ANTHROPIC_DEFAULT_OPUS_MODEL")
	if _, err := restrictedAliasLine(&missing, restrictedTestArgs()); err == nil {
		t.Fatal("an allowlisted variable without a local value must fail closed")
	}
}

func TestRestrictedAliasLineAcceptsAgyFalseBypass(t *testing.T) {
	agy, ok := parseLauncher("agyn",
		`ANTHROPIC_BASE_URL="http://10.0.0.1:8317" agy --sandbox --dangerously-skip-permissions=false`)
	if !ok {
		t.Fatal("test agy alias failed to parse")
	}
	line, err := restrictedAliasLine(&agy, []string{"--sandbox", "--dangerously-skip-permissions=false"})
	if err != nil {
		t.Fatalf("an explicit =false safety switch must be allowed: %v", err)
	}
	if !strings.Contains(line, "--dangerously-skip-permissions=false") {
		t.Fatalf("agy safety switch missing from line: %s", line)
	}
	for _, positive := range []string{
		"--dangerously-skip-permissions=true",
		"--dangerously-skip-permissions",
		"--dangerously-bypass-approvals-and-sandbox",
		"--dangerously-future-flag",
	} {
		if restrictedFlagDenied(positive) != true {
			t.Errorf("positive bypass form %q was not denied", positive)
		}
	}
	for _, safe := range []string{
		"--dangerously-skip-permissions=false",
		"--dangerously-bypass-approvals-and-sandbox=false",
	} {
		if restrictedFlagDenied(safe) {
			t.Errorf("explicit false form %q must be allowed", safe)
		}
	}
}

// TestRestrictedAliasLineExecutesInRealShell guards against double quoting:
// the generated line must run under a real shell with $VAR expansion and
// reach the agent binary (no exit 127).
func TestRestrictedAliasLineExecutesInRealShell(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on this machine")
	}
	fakeBin := t.TempDir()
	probe := filepath.Join(t.TempDir(), "env-probe.txt")
	script := "#!/bin/sh\n" +
		"printf 'args:%s\\n' \"$*\" > " + shellQuote(probe) + "\n" +
		"env | grep -E '^ANTHROPIC_|^CLAUDE_' | sort >> " + shellQuote(probe) + "\n"
	if err := os.WriteFile(filepath.Join(fakeBin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	a := ccsTestAlias()
	line, err := restrictedAliasLine(&a, restrictedTestArgs())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bash, "-c", line)
	cmd.Env = append(os.Environ(),
		"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"OPENAI_API_KEY=secret-token-123",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("real shell rejected the restricted line (exit %v):\nline=%s\noutput=%s", err, line, out)
	}
	b, err := os.ReadFile(probe)
	if err != nil {
		t.Fatalf("the fake agent never ran: %v\noutput=%s", err, out)
	}
	got := string(b)
	for _, want := range []string{
		"args:--model seed-code[1m]",
		"ANTHROPIC_BASE_URL=http://10.0.0.1:8317",
		"ANTHROPIC_AUTH_TOKEN=secret-token-123",
		"ANTHROPIC_DEFAULT_SONNET_MODEL=seed-code",
		"CLAUDE_CODE_SUBAGENT_MODEL=sonnet",
		"--disallowedTools Edit,Write,NotebookEdit",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("fake agent probe missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, restrictedBypassEnv) || strings.Contains(got, "--dangerously-skip-permissions\n") {
		t.Fatalf("a bypass switch reached the agent environment/args:\n%s", got)
	}

	// The Via wrapper must survive a real shell too.
	wrapped := a
	wrapped.Via = bash
	line, err = restrictedAliasLine(&wrapped, restrictedTestArgs())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(probe); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(bash, "-c", line)
	cmd.Env = append(os.Environ(),
		"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"OPENAI_API_KEY=secret-token-123",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("wrapped restricted line failed (exit %v):\nline=%s\noutput=%s", err, line, out)
	}
	if b, err := os.ReadFile(probe); err != nil || !strings.Contains(string(b), "ANTHROPIC_AUTH_TOKEN=secret-token-123") {
		t.Fatalf("via wrapper lost the expanded token: %v %s", err, b)
	}
}

func TestRestrictedAliasLineViaShell(t *testing.T) {
	a := ccsTestAlias()
	a.Via = "zsh"
	line, err := restrictedAliasLine(&a, restrictedTestArgs())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(line, "zsh -ic ") {
		t.Fatalf("Via wrapper missing: %s", line)
	}
}

func TestRestrictedAliasLineNodeHandler(t *testing.T) {
	sh := "bash"
	if _, err := exec.LookPath(sh); err != nil {
		t.Skip("no bash on this machine")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	noZDOTDIR(t)
	rc := "alias ccs='ANTHROPIC_BASE_URL=\"http://10.0.0.1:8317\" ANTHROPIC_AUTH_TOKEN=\"$OPENAI_API_KEY\" claude --model \"seed-code[1m]\" --dangerously-skip-permissions'\n"
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte(rc), 0o600); err != nil {
		t.Fatal(err)
	}
	if !readsRC(t, home, sh) {
		t.Skip("bash does not read the temporary rc here")
	}
	srv := &Server{home: home, node: true}
	body := restrictedAliasLineRequest{Name: "ccs", Kind: "claude", Args: restrictedTestArgs()}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/aliases/restricted-line", bytes.NewReader(raw))
	srv.restrictedAliasLineHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("handler status = %d body=%s", rec.Code, rec.Body)
	}
	var out restrictedAliasLineResult
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Line, "ANTHROPIC_AUTH_TOKEN=$OPENAI_API_KEY") ||
		strings.Contains(out.Line, "--dangerously-skip-permissions") {
		t.Fatalf("node built an unsafe line: %s", out.Line)
	}

	rec = httptest.NewRecorder()
	missing, err := json.Marshal(restrictedAliasLineRequest{Name: "missing", Kind: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	srv.restrictedAliasLineHandler(rec, httptest.NewRequest(http.MethodPost, "/api/aliases/restricted-line", bytes.NewReader(missing)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing alias status = %d, want 404", rec.Code)
	}
}

func TestRestrictedBotGroupSpawnUsesSafeAliasLine(t *testing.T) {
	nodeHome := t.TempDir()
	t.Setenv("COLLIE_HOME", t.TempDir())
	f := newFakeHerdr(t)
	ccs := ccsTestAlias()
	// The node builds the line locally from its own (raw) alias record.
	nodeRoutes := (&Server{home: nodeHome, node: true}).NodeRoutes()
	mux := http.NewServeMux()
	mux.Handle("/api/aliases/restricted-line", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req restrictedAliasLineRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		line, err := restrictedAliasLine(&ccs, req.Args)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, restrictedAliasLineResult{Line: line})
	}))
	mux.Handle("/", nodeRoutes)
	h, machine := remoteNode(t, f, mux, true)
	sp := newRouterTestSuper(t, f)
	sp.s.herdr = h
	machine.Home, machine.Agents = nodeHome, []string{"claude"}
	f.onCreate = func(p *fakePane) {
		p.screen = "% "
		p.onKeys = func(keys []string) {
			if len(keys) == 1 && keys[0] == "enter" {
				p.kind = "claude"
				p.status = "idle"
			}
		}
	}
	// Hub-side alias book: redacted fields are fine, the node owns the raw ones.
	redacted := ccs
	redacted.rawEnv, redacted.raw = nil, nil
	sp.s.aliases.put(machine.ID, aliasReport{RC: "~/.bashrc", Aliases: []LauncherAlias{redacted}}, nil)

	alias := "ccs"
	w, ready, err := sp.Spawn(SpawnSpec{
		Conv: "lark-bot:app-1/oc_group#topic", Machine: machine.ID, Kind: "claude",
		Alias: &alias, Restricted: true, BotAgentLaunch: "launch-key",
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("restricted worker did not start")
	}
	if workerAlias(w) != "ccs" || !w.hasRestrictedLaunch() {
		t.Fatalf("worker launch record lost the alias or restriction: %+v", w)
	}
	if f.count("agent.start") != 0 {
		t.Fatal("the restricted alias path must type a shell line instead of agent.start")
	}
	paneID, _, _ := strings.Cut(w.PaneID, "@")
	pane := f.panes[paneID]
	if pane == nil || len(pane.writes) != 1 {
		t.Fatalf("pane writes = %v", pane)
	}
	line := pane.writes[0]
	for _, want := range []string{"ANTHROPIC_BASE_URL=http://10.0.0.1:8317", "ANTHROPIC_AUTH_TOKEN=$OPENAI_API_KEY",
		"--model", "seed-code[1m]", "--permission-mode", "default", "--disallowedTools", "Edit,Write,NotebookEdit"} {
		if !strings.Contains(line, want) {
			t.Errorf("typed line missing %q: %s", want, line)
		}
	}
	if strings.Contains(line, "--dangerously-skip-permissions") || strings.Contains(line, restrictedBypassEnv) {
		t.Fatalf("typed line carries a bypass switch: %s", line)
	}
}

func TestRestrictedSpawnWithoutBotLaunchStillStartsPlain(t *testing.T) {
	nodeData, nodeHome := t.TempDir(), t.TempDir()
	t.Setenv("COLLIE_HOME", nodeData)
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	node := (&Server{home: nodeHome, node: true}).NodeRoutes()
	h, m := remoteNode(t, f, node, true)
	sp.s.herdr = h
	m.Home, m.Agents = nodeHome, []string{"claude"}
	commands := make(chan []string, 1)
	m.conn.dial = func(ctx context.Context) (net.Conn, error) {
		c, err := f.dial(ctx)
		if err != nil {
			return nil, err
		}
		return startCapture{c, commands}, nil
	}
	alias := "ccs"
	w, ready, err := sp.Spawn(SpawnSpec{Conv: "group#topic", Machine: m.ID, Kind: "claude", Alias: &alias, Restricted: true})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	select {
	case args := <-commands:
		if !slices.Equal(args, restrictedWorkerArgs("claude")) {
			t.Fatalf("non-bot restricted launch changed: %q", args)
		}
	default:
		t.Fatal("restricted worker did not use the direct launch path")
	}
	if workerAlias(w) != "" || !w.hasRestrictedLaunch() {
		t.Fatalf("non-bot restricted launch should stay alias-free: %+v", w)
	}
}
