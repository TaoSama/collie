package collie

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRouterDocPermissionModeAndRichReply(t *testing.T) {
	sp := &Super{s: &Server{}, dir: t.TempDir(), bin: "collie", st: &State{}}
	for _, tc := range []struct {
		ask  bool
		mode string
	}{{false, "bypass"}, {true, "ask-before-tool"}} {
		sp.st.Settings.AskPermissions = tc.ask
		if err := sp.writeRouterFiles(); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"ROUTER.md", "CLAUDE.md", "AGENTS.md", "GEMINI.md"} {
			data, err := os.ReadFile(filepath.Join(sp.routerDir(), name))
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{
				"is `" + tc.mode + "`.", "--file PATH",
				"With `--file` and Markdown links like `[Title](/absolute/path)`",
				"checks this computer first, then other online computers if the file is missing.",
				"Use `machine:/absolute/path` in either format to lock it to one computer.",
				"in one reply", "--opt \"已办好，继续\"",
				"`sequenceDiagram`", "`stateDiagram-v2`", "<summary>Title</summary>",
			} {
				if !strings.Contains(string(data), want) {
					t.Errorf("%s: missing %q", name, want)
				}
			}
			if strings.Contains(string(data), "{{PERMS}}") {
				t.Errorf("%s: permission placeholder left in generated prompt", name)
			}
		}
	}
}

func TestRouterDocWorkflowCommands(t *testing.T) {
	for _, want := range []string{
		"task start SLUG", "task review SLUG --worker WORKER", "task progress SLUG --detail",
		"task list", "task review SLUG --version N", "15m twice, then 30m twice, then 1h",
		"task wait SLUG --decision ENTRY", "task resolve SLUG --detail",
		"task close SLUG --outcome done", "task close SLUG --outcome abandoned", "tasks/done/",
		"Rich blocks render only in Collie chat threads.",
		"`ext:` conversations, `draft:` replies and private Workbench (`wbask`) replies.",
		"paths on this computer only", "--opt \"Done, continue\"",
		"reply --re wbask-", "reply --inbox LINK", "--draft TEXT", "ext list", "ext do",
		"reply --thread THREAD --re WORKER_EVENT_ID", "reply --to wechat", "spawn --re ID",
	} {
		if !strings.Contains(routerDoc, want) {
			t.Errorf("router template missing %q", want)
		}
	}
}
