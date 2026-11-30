package collie

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRouterSelectionUsesDestinationAndAlias(t *testing.T) {
	running := [2]string{"", "medium"}
	sp := &Super{
		st:             &State{Settings: Settings{RouterKind: "claude", RouterMachine: "old", RouterAlias: "review"}},
		routerLaunched: &routerLaunch{Machine: "old", Alias: "review"},
		routerRun:      &running,
	}
	machine := "old"
	req := routerSwitchRequest{Kind: "claude", Machine: &machine, Alias: "review", Effort: "medium"}
	if target := sp.routerSelectionLocked(req); !sp.sameRouterSelectionLocked(target) {
		t.Fatalf("same alias and machine should keep the running session, got %+v", target)
	}
	machine = "new"
	req.Model = "ignored-model"
	target := sp.routerSelectionLocked(req)
	if target.Model != "" || sp.sameRouterSelectionLocked(target) {
		t.Fatalf("same alias on another computer must switch and own its model, got %+v", target)
	}
	sp.selectAgentLocked(target)
	if s := sp.st.Settings; s.RouterMachine != machine || s.RouterAlias != req.Alias || s.RouterModel != "" || s.RouterEffort != req.Effort {
		t.Fatalf("saved settings: machine=%q alias=%q model=%q effort=%q", s.RouterMachine, s.RouterAlias, s.RouterModel, s.RouterEffort)
	}
	req.Alias = ""
	plain := sp.routerSelectionLocked(req)
	if plain.Alias != "" || plain.Model != req.Model {
		t.Fatalf("clearing alias should keep the explicitly selected model, got %+v", plain)
	}
}

func TestRouterSwitchDoesNotStartIfOldComputerDidNotAnswer(t *testing.T) {
	dir := t.TempDir()
	herdr := newHerdr(filepath.Join(dir, "test.sock"), "test", dir)
	herdr.local.conn.dial = func(context.Context) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			var req struct{ ID string }
			if err := json.NewDecoder(server).Decode(&req); err != nil {
				t.Errorf("read herdr request: %v", err)
				return
			}
			if err := json.NewEncoder(server).Encode(map[string]any{"id": req.ID, "result": map[string]any{"agents": []Agent{}}}); err != nil {
				t.Errorf("write herdr response: %v", err)
			}
		}()
		return client, nil
	}
	s := &Server{herdr: herdr, home: dir}
	s.sup = &Super{
		s: s, st: &State{Settings: Settings{RouterKind: "claude", RouterMachine: "old"}},
		routerLaunched: &routerLaunch{Machine: "old"},
	}
	// A CLI on the destination passes validation. An unanswered source must
	// still prevent a second session from starting.
	machine := ""
	kind := "claude"
	if err := os.MkdirAll(filepath.Join(dir, ".local", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".local", "bin", kind), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(routerSwitchRequest{Kind: kind, Machine: &machine, Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	s.superSwitchAgent(response, httptest.NewRequest(http.MethodPost, "/api/super/router/switch-agent", strings.NewReader(string(body))))
	if response.Code != http.StatusServiceUnavailable || s.sup.routerSwitch != nil || s.sup.st.Settings.RouterMachine != "old" {
		t.Fatalf("switch with unknown source: status=%d settings=%+v", response.Code, s.sup.st.Settings)
	}
}
