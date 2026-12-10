package collie

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRestrictedWorkerUsesNodeDataDirectory(t *testing.T) {
	const conv = "lark-bot:app-1/oc_group#topic"
	for _, scenario := range []string{"current node", "legacy node", "blocked directory"} {
		t.Run(scenario, func(t *testing.T) {
			nodeData, nodeHome := t.TempDir(), t.TempDir()
			t.Setenv("COLLIE_HOME", nodeData)
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			api := (&Server{home: nodeHome, node: true}).NodeRoutes()
			switch scenario {
			case "legacy node":
				api = http.NewServeMux()
			case "blocked directory":
				if err := os.Symlink(nodeHome, filepath.Join(nodeData, restrictedWorkerRoot)); err != nil {
					t.Fatal(err)
				}
			}
			var machine *Machine
			sp.s.herdr, machine = remoteNode(t, f, api, true)
			machine.Home, machine.Agents = nodeHome, []string{"claude"}
			w, ready, err := sp.Spawn(SpawnSpec{Conv: conv, Machine: machine.ID, Kind: "claude", Cwd: nodeHome, Restricted: true})
			if scenario != "current node" {
				if err == nil || !strings.Contains(err.Error(), "restricted worker directory") || f.count("workspace.create") != 0 {
					t.Fatalf("restricted spawn used a fallback: worker=%v error=%v", w, err)
				}
				return
			}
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
			dir := filepath.Join(nodeData, restrictedWorkerRoot, restrictedWorkerKey(conv))
			info, err := os.Stat(dir)
			if err != nil || !info.IsDir() || w.Cwd != dir || !w.hasRestrictedLaunch() {
				t.Fatalf("worker directory = %q, stat=%v, error=%v", w.Cwd, info, err)
			}
			infoPane, err := sp.s.herdr.Pane(t.Context(), w.PaneID)
			if err != nil || deref(infoPane.Cwd) != dir {
				t.Fatalf("herdr started at %q, want %q, error=%v", deref(infoPane.Cwd), dir, err)
			}
			if _, err := os.Stat(filepath.Join(sp.dir, restrictedWorkerRoot)); !os.IsNotExist(err) {
				t.Fatalf("unexpected workspace on hub: %v", err)
			}
		})
	}
}

func TestRestrictedWorkerLaunchOverridesAccountDefaults(t *testing.T) {
	for _, tc := range []struct {
		kind, alias string
		args        []string
	}{
		{"codex", "codex62", []string{"--sandbox", "workspace-write", "--ask-for-approval", "on-request"}},
		{"claude", "ccx", []string{"--permission-mode", "default", "--settings", `{"permissions":{"defaultMode":"default","disableBypassPermissionsMode":"disable"}}`}},
		{"agy", "agyn", []string{"--sandbox", "--dangerously-skip-permissions=false"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			nodeData, nodeHome := t.TempDir(), t.TempDir()
			t.Setenv("COLLIE_HOME", nodeData)
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			node := (&Server{home: nodeHome, node: true}).NodeRoutes()
			h, m := remoteNode(t, f, node, true)
			sp.s.herdr = h
			m.Home, m.Agents = nodeHome, []string{tc.kind}
			commands := make(chan []string, 1)
			m.conn.dial = func(ctx context.Context) (net.Conn, error) {
				conn, err := f.dial(ctx)
				if err != nil {
					return nil, err
				}
				return startCapture{conn, commands}, nil
			}
			w, ready, err := sp.Spawn(SpawnSpec{Conv: "group#topic", Machine: m.ID, Kind: tc.kind, Alias: &tc.alias, Restricted: true})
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
				if !slices.Equal(args, tc.args) {
					t.Fatalf("launch args %q, want %q", args, tc.args)
				}
			default:
				t.Fatal("restricted worker did not use the direct launch path")
			}
			if workerAlias(w) != "" || !w.hasRestrictedLaunch() {
				t.Fatalf("restricted launch was not recorded: %+v", w)
			}
			if _, err := os.Stat(agySettings(nodeHome)); !os.IsNotExist(err) {
				t.Fatalf("restricted start unexpectedly pre-trusted agy: %v", err)
			}
		})
	}
}

// A restricted external turn must start plain even when the account's default
// worker kind carries a launcher alias: the default alias is dropped instead
// of launching the restricted turn through it.
func TestRestrictedWorkerDropsAccountDefaultAlias(t *testing.T) {
	nodeData, nodeHome := t.TempDir(), t.TempDir()
	t.Setenv("COLLIE_HOME", nodeData)
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	node := (&Server{home: nodeHome, node: true}).NodeRoutes()
	h, m := remoteNode(t, f, node, true)
	sp.s.herdr = h
	m.Home, m.Agents = nodeHome, []string{"claude"}
	// The account default a normal same-kind worker would launch through.
	sp.st.Settings.WorkerKind = "claude"
	sp.st.Settings.WorkerAlias = "cc-default"
	// Register it as resolvable on the machine so an alias launch really
	// happens instead of falling back to a plain agent after a lookup miss.
	sp.s.aliases.put(m.ID, aliasReport{RC: "~/.bashrc", Aliases: []LauncherAlias{{Name: "cc-default", Kind: "claude"}}}, nil)
	commands := make(chan []string, 1)
	m.conn.dial = func(ctx context.Context) (net.Conn, error) {
		conn, err := f.dial(ctx)
		if err != nil {
			return nil, err
		}
		return startCapture{conn, commands}, nil
	}
	w, ready, err := sp.Spawn(SpawnSpec{Conv: "larkx:oc_doc", Machine: m.ID, Kind: "claude", Restricted: true})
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
			t.Fatalf("restricted launch inherited the account alias, args=%q", args)
		}
	default:
		t.Fatal("restricted worker did not use the direct launch path")
	}
	if workerAlias(w) != "" || !w.hasRestrictedLaunch() {
		t.Fatalf("restricted worker must keep no alias: %+v", w)
	}
}

type startCapture struct {
	net.Conn
	commands chan<- []string
}

func (c startCapture) Write(data []byte) (int, error) {
	var req struct {
		Method string
		Params struct{ Args []string }
	}
	if err := json.Unmarshal(data, &req); err != nil {
		return 0, err
	}
	if req.Method == "agent.start" {
		c.commands <- req.Params.Args
	}
	return c.Conn.Write(data)
}

func TestRestrictedWorkerDirectoryDistinguishesDisconnectFromConfigurationError(t *testing.T) {
	for _, mode := range []string{"retry", "machine_offline", "configuration"} {
		t.Run(mode, func(t *testing.T) {
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			h, m := remoteNode(t, f, http.NewServeMux(), true)
			sp.s.herdr = h
			m.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if mode == "machine_offline" {
					h.detach(m.ID, nil)
				}
				if mode == "configuration" {
					return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader("invalid worker directory"))}, nil
				}
				return nil, io.EOF
			})}
			_, _, err := sp.Spawn(SpawnSpec{Conv: "doc", Restricted: true, Machine: m.ID, Kind: "claude"})
			if mode == "machine_offline" {
				var he *HerdrError
				if !errors.As(err, &he) || he.Code != mode {
					t.Fatalf("expected machine_offline, got %v", err)
				}
				return
			}
			var failure *workerLaunchError
			if !errors.As(err, &failure) || failure.Category != mode {
				t.Fatalf("expected %s, got %v", mode, err)
			}
		})
	}
}
