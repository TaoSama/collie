package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

func init() { builtinExts["crasher"] = crasherExtMain }

// crasherExtMain is a test-only builtin extension that exercises isolation
// settings, abnormal exits, SIGKILL/OOM handling, and snapshot capture.
func crasherExtMain(args []string) int {
	var (
		behavior   string
		exitCode   = 1
		exitAfter  time.Duration
		secretData string
		peer       *extproto.Peer
	)
	handle := func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
		switch method {
		case extproto.MInitialize:
			var p extproto.InitializeParams
			_ = json.Unmarshal(raw, &p)
			behavior, _ = p.Config["behavior"].(string)
			if v, ok := p.Config["exit_code"].(float64); ok {
				exitCode = int(v)
			}
			if v, ok := p.Config["exit_ms"].(float64); ok && v > 0 {
				exitAfter = time.Duration(v) * time.Millisecond
			}
			secretData, _ = p.Config["secret_value"].(string)
			fmt.Fprintf(os.Stderr, "crasher init behavior=%s gomemlimit=%s pid=%d\n", behavior, os.Getenv("GOMEMLIMIT"), os.Getpid())
			switch behavior {
			case "exit_after_init":
				go func() {
					if exitAfter > 0 {
						time.Sleep(exitAfter)
					}
					if secretData != "" {
						_ = peer.Call(context.Background(), extproto.MSecretsSave, extproto.Secrets{Data: secretData}, nil)
					}
					fmt.Fprintln(os.Stdout, "non-json diagnostic stdout line before crash")
					fmt.Fprintln(os.Stderr, "fatal error: simulated crash stderr line")
					os.Exit(exitCode)
				}()
			case "oom_log_exit":
				go func() {
					if exitAfter > 0 {
						time.Sleep(exitAfter)
					}
					fmt.Fprintln(os.Stderr, "MemoryError: simulated allocation failure")
					os.Exit(1)
				}()
			case "self_sigkill":
				go func() {
					if exitAfter > 0 {
						time.Sleep(exitAfter)
					}
					fmt.Fprintln(os.Stderr, "crasher triggering SIGKILL")
					_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
				}()
			}
			return extproto.InitializeResult{Protocol: extproto.Protocol, ID: p.Extension.ID, Version: p.Extension.Version}, nil
		case extproto.MPing:
			return struct{}{}, nil
		case extproto.MStatus:
			return extproto.Status{State: extproto.StateOK, Account: "gomemlimit=" + os.Getenv("GOMEMLIMIT")}, nil
		}
		return nil, extproto.Errorf(extproto.ErrUnknownMethod, "%s", method)
	}
	peer = extproto.NewPeer(os.Stdin, os.Stdout, "p", handle, nil)
	peer.Serve(context.Background())
	return 0
}

func crasherManifest(id string) *ExtManifest {
	m := &ExtManifest{ManifestVersion: 1, ID: id, Name: id, Version: "1.0.0"}
	m.Engines.CollieProtocol = extproto.Protocol
	m.Runtime.Builtin = "crasher"
	m.Contributes.Connector.ID = id
	m.Contributes.Connector.Capabilities = []string{"status", "receive", "send"}
	m.Configuration = &ExtConfig{
		Type: "object",
		Properties: map[string]ExtConfigProp{
			"behavior":     {Type: "string", Default: "stay"},
			"exit_code":    {Type: "integer", Default: float64(42)},
			"exit_ms":      {Type: "integer", Default: float64(30)},
			"secret_value": {Type: "string", Default: ""},
		},
	}
	return m
}

func TestResolveExtIsolation(t *testing.T) {
	t.Setenv("COLLIE_EXT_OOM_SCORE_ADJ", "")
	t.Setenv("COLLIE_EXT_MEM_LIMIT_MB", "")

	m := &ExtManifest{ID: "larkx"}
	got := resolveExtIsolation(m, 0)
	if !got.OOMScoreAdjEnabled || got.OOMScoreAdj != extDefaultOOMScoreAdj || got.MemLimitMB != extDefaultMemLimitMB {
		t.Fatalf("default isolation = %+v, want oom=+500 mem=512", got)
	}

	t.Setenv("COLLIE_EXT_OOM_SCORE_ADJ", "750")
	t.Setenv("COLLIE_EXT_MEM_LIMIT_MB", "768")
	got = resolveExtIsolation(m, 0)
	if !got.OOMScoreAdjEnabled || got.OOMScoreAdj != 750 || got.MemLimitMB != 768 {
		t.Fatalf("env override = %+v, want oom=750 mem=768", got)
	}

	// Manifest overrides env; ExtSetting overrides manifest; -1 disables.
	m.Runtime.MemoryLimitMB = 384
	got = resolveExtIsolation(m, 0)
	if got.MemLimitMB != 384 {
		t.Fatalf("manifest override = %d, want 384", got.MemLimitMB)
	}
	got = resolveExtIsolation(m, 256)
	if got.MemLimitMB != 256 {
		t.Fatalf("setting override = %d, want 256", got.MemLimitMB)
	}
	got = resolveExtIsolation(m, -1)
	if got.MemLimitMB != 0 {
		t.Fatalf("setting disable = %d, want 0", got.MemLimitMB)
	}

	t.Setenv("COLLIE_EXT_OOM_SCORE_ADJ", "off")
	t.Setenv("COLLIE_EXT_MEM_LIMIT_MB", "off")
	m.Runtime.MemoryLimitMB = 0
	got = resolveExtIsolation(m, 0)
	if got.OOMScoreAdjEnabled || got.MemLimitMB != 0 {
		t.Fatalf("off overrides = %+v, want both disabled", got)
	}

	// Clamp OOM score adj bounds.
	t.Setenv("COLLIE_EXT_OOM_SCORE_ADJ", "5000")
	got = resolveExtIsolation(m, 0)
	if got.OOMScoreAdj != 1000 {
		t.Fatalf("clamped OOMScoreAdj = %d, want 1000", got.OOMScoreAdj)
	}
}

func TestExtApplyMemLimitEnv(t *testing.T) {
	base := []string{"PATH=/usr/bin", "COLLIE_EXTENSION_ID=wechat"}
	env, val := extApplyMemLimitEnv(base, 512)
	if val != "512MiB" {
		t.Fatalf("val = %q, want 512MiB", val)
	}
	found := false
	for _, kv := range env {
		if kv == "GOMEMLIMIT=512MiB" {
			found = true
		}
	}
	if !found {
		t.Fatalf("GOMEMLIMIT=512MiB missing from %v", env)
	}

	// Respect pre-existing explicit GOMEMLIMIT.
	explicit := []string{"GOMEMLIMIT=256MiB"}
	env, val = extApplyMemLimitEnv(explicit, 512)
	if val != "256MiB" || len(env) != 1 {
		t.Fatalf("explicit GOMEMLIMIT overwritten: env=%v val=%q", env, val)
	}

	// Disabled (limitMB <= 0) does not inject GOMEMLIMIT.
	env, val = extApplyMemLimitEnv(base, 0)
	if val != "" || len(env) != len(base) {
		t.Fatalf("disabled limit injected env=%v val=%q", env, val)
	}
}

func TestClassifyExtExit(t *testing.T) {
	// Real SIGKILL exit error via child process.
	cmd := exec.Command("sh", "-c", "kill -9 $$")
	sigkillErr := cmd.Run()
	if sigkillErr == nil {
		t.Fatal("expected SIGKILL error")
	}

	// Unsolicited SIGKILL -> suspected OOM.
	diag := classifyExtExit(sigkillErr, "", extMemObservation{
		PeakRSSBytes:      460 << 20,
		HostMemUsedBytes:  90 << 30,
		HostMemTotalBytes: 100 << 30,
	}, 512, nil, nil)
	if !diag.SuspectedOOM || diag.OOMReason != "sigkill_unsolicited" || diag.SignalNum != int(syscall.SIGKILL) {
		t.Fatalf("unsolicited SIGKILL diag = %+v", diag)
	}
	if len(diag.Evidence) < 3 {
		t.Fatalf("expected SIGKILL + high RSS + high host mem evidence, got %v", diag.Evidence)
	}

	// Supervisor-initiated SIGKILL (e.g. ping timeout) -> NOT OOM.
	diagSup := classifyExtExit(sigkillErr, "ping_timeout", extMemObservation{}, 512, nil, nil)
	if diagSup.SuspectedOOM {
		t.Fatalf("supervisor stop should not be flagged OOM: %+v", diagSup)
	}

	// Confirmed cgroup OOM kill delta takes priority.
	diagCG := classifyExtExit(sigkillErr, "", extMemObservation{CgroupOOMKillsDelta: 1}, 512, nil, nil)
	if !diagCG.SuspectedOOM || diagCG.OOMReason != "cgroup_oom_kill" {
		t.Fatalf("cgroup OOM diag = %+v", diagCG)
	}

	// Exit status 137 from wrapper script -> suspected OOM.
	err137 := exec.Command("sh", "-c", "exit 137").Run()
	diag137 := classifyExtExit(err137, "", extMemObservation{}, 512, nil, nil)
	if !diag137.SuspectedOOM || diag137.OOMReason != "sigkill_unsolicited" || diag137.ExitCode == nil || *diag137.ExitCode != 137 {
		t.Fatalf("exit 137 diag = %+v", diag137)
	}

	// OOM log signature on non-zero exit -> suspected OOM.
	err1 := exec.Command("sh", "-c", "exit 1").Run()
	diagLog := classifyExtExit(err1, "", extMemObservation{}, 512, []string{"runtime: fatal error: runtime: out of memory"}, nil)
	if !diagLog.SuspectedOOM || diagLog.OOMReason != "oom_log_signature" {
		t.Fatalf("log signature diag = %+v", diagLog)
	}

	// Ordinary non-zero exit -> not OOM.
	err2 := exec.Command("sh", "-c", "exit 2").Run()
	diagNorm := classifyExtExit(err2, "", extMemObservation{}, 512, []string{"network connection reset"}, nil)
	if diagNorm.SuspectedOOM || diagNorm.ExitCode == nil || *diagNorm.ExitCode != 2 {
		t.Fatalf("ordinary exit diag = %+v", diagNorm)
	}
}

func TestExtOOMCircuit(t *testing.T) {
	c := extOOMCircuit{window: 15 * time.Minute, threshold: 3}
	t0 := time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)

	if n, tripped := c.record(t0); n != 1 || tripped {
		t.Fatalf("1st OOM: n=%d tripped=%v", n, tripped)
	}
	if n, tripped := c.record(t0.Add(5 * time.Minute)); n != 2 || tripped {
		t.Fatalf("2nd OOM: n=%d tripped=%v", n, tripped)
	}
	// 16m after t0: first event expired, so count stays 2 and does not trip.
	if n, tripped := c.record(t0.Add(16 * time.Minute)); n != 2 || tripped {
		t.Fatalf("after expiry: n=%d tripped=%v", n, tripped)
	}
	// Another OOM 2m later makes 3 inside [t0+5m, t0+18m] -> trips!
	if n, tripped := c.record(t0.Add(18 * time.Minute)); n != 3 || !tripped {
		t.Fatalf("3rd in window: n=%d tripped=%v, want 3, true", n, tripped)
	}
}

func TestSummarizeExtStdoutLineRedactsSecrets(t *testing.T) {
	secretFrame := `{"id":"p1","method":"connector.secrets.save","params":{"data":"SUPER_SECRET_TOKEN_VALUE"}}`
	got := summarizeExtStdoutLine(secretFrame)
	if strings.Contains(got, "SUPER_SECRET_TOKEN_VALUE") {
		t.Fatalf("secret leaked in stdout summary: %q", got)
	}
	if !strings.Contains(got, "method=connector.secrets.save") || !strings.Contains(got, "id=p1") {
		t.Fatalf("missing frame envelope summary: %q", got)
	}

	plain := "Traceback (most recent call last): MemoryError"
	if got := summarizeExtStdoutLine(plain); got != plain {
		t.Fatalf("plain stdout summary = %q, want %q", got, plain)
	}
}

func TestExtCrashSnapshotRollingCleanup(t *testing.T) {
	home := t.TempDir()
	base := time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)

	// Write 5 snapshots for ext-a with perExt=3, total=5.
	var pathsA []string
	for i := 0; i < 5; i++ {
		code := i + 1
		snap := &extCrashSnapshot{
			Timestamp:   base.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			ExtensionID: "ext-a",
			HostOS:      runtime.GOOS,
			HostArch:    runtime.GOARCH,
			PID:         1000 + i,
			ExitCode:    &code,
			ExitError:   fmt.Sprintf("exit status %d", code),
		}
		p, err := saveExtCrashSnapshotWithLimits(home, snap, 3, 5)
		if err != nil {
			t.Fatal(err)
		}
		pathsA = append(pathsA, p)
	}
	// Oldest 2 for ext-a should be pruned, newest 3 kept.
	for i, p := range pathsA {
		_, err := os.Stat(p)
		if i < 2 && !os.IsNotExist(err) {
			t.Errorf("expected old snapshot %d (%s) pruned", i, p)
		}
		if i >= 2 && err != nil {
			t.Errorf("expected recent snapshot %d (%s) kept: %v", i, p, err)
		}
	}
	// Check permissions 0600 and valid JSON on latest snapshot.
	info, err := os.Stat(pathsA[4])
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("snapshot perm = %o, want 0600", perm)
	}

	// Write 4 snapshots for ext-b -> perExt=3 keeps 3 for ext-b, total=5 prunes oldest from ext-a.
	for i := 0; i < 4; i++ {
		snap := &extCrashSnapshot{
			Timestamp:   base.Add(time.Duration(10+i) * time.Second).Format(time.RFC3339),
			ExtensionID: "ext-b",
			HostOS:      runtime.GOOS,
			HostArch:    runtime.GOARCH,
			PID:         2000 + i,
		}
		if _, err := saveExtCrashSnapshotWithLimits(home, snap, 3, 5); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(extCrashDir(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 5 {
		t.Fatalf("total snapshots = %d, want 5", len(entries))
	}
}

func TestExtCrashSnapshotOnNonZeroExit(t *testing.T) {
	home := t.TempDir()
	man := crasherManifest("crash-nonzero")
	hdr := extStartHeader{
		ID:          man.ID,
		Manifest:    man,
		HostVersion: "test",
		Config: map[string]any{
			"behavior":     "exit_after_init",
			"exit_code":    float64(42),
			"exit_ms":      float64(30),
			"secret_value": "TOP_SECRET_CREDENTIAL_XYZ",
		},
	}

	ps := &extProcs{byID: map[string]*extProc{}}
	p := &extProc{
		home:           home,
		id:             man.ID,
		key:            extKey(hdr),
		hdr:            hdr,
		inflight:       map[string]struct{}{},
		own:            map[string]chan extproto.Frame{},
		quit:           make(chan struct{}),
		done:           make(chan struct{}),
		backoffFirst:   5 * time.Second, // pause long enough to inspect error state cleanly
		memSampleEvery: 20 * time.Millisecond,
	}
	ps.byID[man.ID] = p
	go p.run(ps)
	t.Cleanup(func() { p.shutdown() })

	waitFor(t, "non-zero crash state with snapshot", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.state.State == extFailed && p.lastCrash != nil && p.lastCrash.Path != ""
	})

	p.mu.Lock()
	st := p.stateLocked()
	p.mu.Unlock()

	if st.Paused {
		t.Fatalf("ordinary non-zero exit should not trip OOM pause: %+v", st)
	}
	if st.LastCrash == nil || st.LastCrash.Path == "" {
		t.Fatalf("missing LastCrash in state: %+v", st)
	}
	if !strings.Contains(st.Error, st.LastCrash.Path) {
		t.Errorf("state Error %q should reference snapshot path %q", st.Error, st.LastCrash.Path)
	}
	if st.Isolation == nil || st.Isolation.GoMemLimit != "512MiB" {
		t.Errorf("expected default GOMEMLIMIT=512MiB in isolation info, got %+v", st.Isolation)
	}
	if runtime.GOOS == "linux" && !st.Isolation.OOMApplied && st.Isolation.OOMNote == "" {
		t.Errorf("expected Linux OOM score adj applied or diagnostic note, got %+v", st.Isolation)
	}

	raw, err := os.ReadFile(st.LastCrash.Path)
	if err != nil {
		t.Fatalf("read crash snapshot: %v", err)
	}
	if strings.Contains(string(raw), "TOP_SECRET_CREDENTIAL_XYZ") {
		t.Fatalf("secret leaked into crash snapshot: %s", raw)
	}
	var snap extCrashSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("parse crash snapshot: %v", err)
	}
	if snap.ExtensionID != man.ID || snap.ExitCode == nil || *snap.ExitCode != 42 || snap.SuspectedOOM {
		t.Fatalf("unexpected crash snapshot metadata: %+v", snap)
	}
	if snap.Memory.effectivePeakBytes() == 0 {
		t.Errorf("expected non-zero RSS/MaxRSS observation in snapshot: %+v", snap.Memory)
	}
	if !strings.Contains(strings.Join(snap.StderrTail, "\n"), "simulated crash stderr line") {
		t.Errorf("stderr tail missing expected line: %v", snap.StderrTail)
	}
	stdoutJoined := strings.Join(snap.StdoutTail, "\n")
	if !strings.Contains(stdoutJoined, "non-json diagnostic stdout line") {
		t.Errorf("stdout tail missing non-JSON line: %v", snap.StdoutTail)
	}
	if !strings.Contains(stdoutJoined, "method=connector.secrets.save") {
		t.Errorf("stdout tail missing safe frame summary: %v", snap.StdoutTail)
	}
}

func TestExtSIGKILLAndOOMCircuitBreakerPausesRestart(t *testing.T) {
	home := t.TempDir()
	man := crasherManifest("crash-oom")
	hdr := extStartHeader{
		ID:          man.ID,
		Manifest:    man,
		HostVersion: "test",
		Config: map[string]any{
			"behavior": "self_sigkill",
			"exit_ms":  float64(20),
		},
	}

	ps := &extProcs{byID: map[string]*extProc{}}
	p := &extProc{
		home:           home,
		id:             man.ID,
		key:            extKey(hdr),
		hdr:            hdr,
		inflight:       map[string]struct{}{},
		own:            map[string]chan extproto.Frame{},
		quit:           make(chan struct{}),
		done:           make(chan struct{}),
		backoffFirst:   20 * time.Millisecond,
		backoffMost:    50 * time.Millisecond,
		recoveredAfter: time.Millisecond, // verify circuit breaker ignores extRecovered reset
		memSampleEvery: 10 * time.Millisecond,
		oomCircuit:     extOOMCircuit{window: 15 * time.Minute, threshold: 3},
	}
	ps.byID[man.ID] = p
	go p.run(ps)
	t.Cleanup(func() { p.shutdown() })

	waitFor(t, "OOM circuit breaker pause after 3 SIGKILL exits", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.state.State == extFailed && p.state.Paused
	})

	// Ensure it remains paused and does not keep restarting.
	time.Sleep(150 * time.Millisecond)

	p.mu.Lock()
	st := p.stateLocked()
	p.mu.Unlock()

	if !st.Paused || st.State != extFailed {
		t.Fatalf("expected paused error state, got %+v", st)
	}
	if st.LastCrash == nil || !st.LastCrash.SuspectedOOM || !st.LastCrash.CircuitTripped {
		t.Fatalf("expected suspected OOM + circuit tripped in LastCrash, got %+v", st.LastCrash)
	}
	if !strings.Contains(st.Error, "paused auto-restart") || !strings.Contains(st.Error, st.LastCrash.Path) {
		t.Errorf("error text should mention pause and snapshot path, got %q", st.Error)
	}

	entries, err := os.ReadDir(extCrashDir(home))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected exactly 3 crash snapshots before pausing, got %d", len(entries))
	}
	raw, err := os.ReadFile(st.LastCrash.Path)
	if err != nil {
		t.Fatal(err)
	}
	var snap extCrashSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if !snap.SuspectedOOM || snap.OOMReason != "sigkill_unsolicited" || snap.OOMRecentCount != 3 || !snap.CircuitTripped {
		t.Fatalf("unexpected final OOM snapshot: %+v", snap)
	}
	if snap.SignalNum != int(syscall.SIGKILL) {
		t.Errorf("expected SIGKILL signal num %d, got %d (%q)", syscall.SIGKILL, snap.SignalNum, snap.Signal)
	}
}

func TestExtIntentionalStopWritesNoCrashSnapshot(t *testing.T) {
	home := t.TempDir()
	man := crasherManifest("clean-stop")
	hdr := extStartHeader{
		ID:          man.ID,
		Manifest:    man,
		HostVersion: "test",
		Config:      map[string]any{"behavior": "stay"},
	}

	ps := &extProcs{byID: map[string]*extProc{}}
	p := &extProc{
		home:     home,
		id:       man.ID,
		key:      extKey(hdr),
		hdr:      hdr,
		inflight: map[string]struct{}{},
		own:      map[string]chan extproto.Frame{},
		quit:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	ps.byID[man.ID] = p
	go p.run(ps)

	waitFor(t, "clean-stop running", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.state.State == extRunning && p.state.PID > 0
	})
	p.shutdown()

	if entries, err := os.ReadDir(extCrashDir(home)); err == nil && len(entries) > 0 {
		t.Fatalf("intentional shutdown should not write crash snapshots, found %d", len(entries))
	}
}

func TestExtMemoryLimitOverrideViaAPI(t *testing.T) {
	srv := &Server{token: "tok"}
	_, h, _ := newExtTestHubOn(t, srv)
	h.mu.Lock()
	h.cat["crasher"] = crasherManifest("crasher")
	h.mu.Unlock()
	t.Cleanup(func() {
		_, _ = h.configure("crasher", func(x *ExtSetting) { x.Enabled = false })
	})

	routes := srv.Routes()
	doPost := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/ext/crasher", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer tok")
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		routes.ServeHTTP(rr, req)
		return rr
	}

	// Reject out-of-range memory limit.
	if rr := doPost(`{"memory_limit_mb":-2}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid memory_limit_mb status = %d, want 400", rr.Code)
	}
	if rr := doPost(`{"memory_limit_mb":999999}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("too large memory_limit_mb status = %d, want 400", rr.Code)
	}

	// Enable with custom memory_limit_mb=256.
	if rr := doPost(`{"enabled":true,"memory_limit_mb":256,"config":{"behavior":"stay"}}`); rr.Code != http.StatusOK {
		t.Fatalf("enable with memory limit status = %d body=%s", rr.Code, rr.Body.String())
	}
	waitFor(t, "crasher running with 256MiB GOMEMLIMIT", func() bool {
		v := h.view("crasher")
		return v.Proc != nil && v.Proc.State == extRunning &&
			v.Proc.Isolation != nil && v.Proc.Isolation.GoMemLimit == "256MiB" &&
			v.Status != nil && v.Status.Account == "gomemlimit=256MiB"
	})
	firstPID := h.view("crasher").Proc.PID

	// Changing memory_limit_mb restarts the process with the new limit.
	if rr := doPost(`{"memory_limit_mb":384}`); rr.Code != http.StatusOK {
		t.Fatalf("update memory limit status = %d body=%s", rr.Code, rr.Body.String())
	}
	waitFor(t, "crasher restarted with 384MiB GOMEMLIMIT", func() bool {
		v := h.view("crasher")
		return v.Proc != nil && v.Proc.State == extRunning && v.Proc.PID != firstPID &&
			v.Proc.Isolation != nil && v.Proc.Isolation.GoMemLimit == "384MiB" &&
			v.Status != nil && v.Status.Account == "gomemlimit=384MiB"
	})
}
