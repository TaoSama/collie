package collie

import (
	"net/http"
	"os"
	"path/filepath"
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
			if err != nil || !info.IsDir() || w.Cwd != dir || !w.hasRestrictedDir() {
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
