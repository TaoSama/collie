package collie

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAutomaticHandoverUsesAbsoluteTokens(t *testing.T) {
	for _, tc := range []struct {
		name      string
		used      int
		rotatePct int
		want      bool
	}{
		{"at absolute threshold despite old 80 percent", routerHandoverTokens, 80, true},
		{"below absolute threshold despite old 1 percent", routerHandoverTokens - 1, 1, false},
		{"automatic handover remains optional", 1_000_000, -1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			f := newFakeHerdr(t)
			sp := newRouterTestSuper(t, f)
			sp.st.Settings.RotatePct = tc.rotatePct
			pane := f.add("wOld", routerLabel, routerName, "claude", sp.routerDir())
			appendFile(t, filepath.Join(sp.s.home, ".claude", "projects", "router", "old-session.jsonl"),
				claudeUsageLine("message", time.Now().Format(time.RFC3339Nano), tc.used, 0, 0, 0))

			sp.checkHandover(context.Background(), map[string]liveAgent{
				routerName: {Pane: pane, Kind: "claude", Status: "idle", Session: "old-session"},
			}, map[string]bool{"": true}, false)

			if (sp.handover != nil) != tc.want || (f.count("agent.prompt") == 1) != tc.want {
				t.Fatalf("handover = %+v, prompts = %d, want %v", sp.handover, f.count("agent.prompt"), tc.want)
			}
			if tc.want && !strings.Contains(chatEvents(sp), "150000 token") {
				t.Fatalf("handover notice does not report absolute tokens:\n%s", chatEvents(sp))
			}
		})
	}
}
