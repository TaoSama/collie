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
				"A review that leads to a decision such as merging, deploying\n  or publishing needs `--opt` choices instead.",
				"### Follow-up offers in chat:main",
				"- With `--opt`, put the answer or conclusion in the first line and the\n  choices after it.",
				"Ask one decision per message.", "offer\n  common combinations or ask about each separately.",
				"on what it does, its cost and the visible change.", "“(recommended)” in the human's language",
				"without letters or numbers\n  such as A, 2 or ①.", "When a choice involves someone doing the work, name who.",
				"Leave out dead-end buttons", "plan and its total cost.", "or an existing screenshot.",
				"- Answer first, then end with a short `--opt` offer to check back",
				"Omit the offer for routine one-off answers.",
				"look for the same topic in existing notes and recent chat.",
				"Reuse its note and refer back to any existing offer or active checks.",
				"Offer new options only when a material development changes the scope.",
				"Schedule checks only after the human agrees to that follow-up.",
				"one-shot `collie timer add` timers (`in` or `at`)",
				"within seven days of approval.", "Let the schedule expire without renewal.",
				"Put the note path in each timer and record the timer IDs in the note.",
				"Verify them with `collie timer ls`",
				"chat with the topic, sources, actual check times and last day.",
				"Mention any\n  checks that could not be scheduled.",
				"read the note before looking up results and again before\n  replying.",
				"Skip closed, canceled or expired checks.",
				"verified unchanged, source unavailable or confirmed change.",
				"`collie reply --check`, citing the source and date.",
				"Update the note with\n  new findings.", "Stay quiet for unchanged results.",
				"Recheck a temporary failure\n  at the next scheduled check.",
				"If the source stays unavailable, say so once\n  in the original chat and record that reply in the note.",
				"result is settled, mark the note closed.", "If the human says\n  stop, mark it canceled.",
				"delete the remaining checks with\n  `collie timer rm ID`.",
				"Use `reply --opt` as described under Replies",
				"Continue without trusting", "Review hooks", "`esc`",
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
		"task list", "task review SLUG --version N", "Let Collie schedule routine rechecks.",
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

func TestRouterDocWorkerDefaultsAndColdStart(t *testing.T) {
	sp := &Super{s: &Server{}, dir: t.TempDir(), bin: "collie", st: &State{}}
	sp.st.Settings.WorkerAgentSettings = WorkerAgentSettings{
		WorkerKind: "codex", WorkerMachine: "node-1", WorkerCwd: "/opt/work",
		WorkerModel: "stored-model", WorkerEffort: "high", WorkerAlias: "test-launcher",
	}
	read := func() string {
		t.Helper()
		if err := sp.writeRouterFiles(); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	doc := read()
	mustInclude(t, doc, `kind "codex", computer "node-1", cwd "/opt/work"`, `alias "test-launcher" (supplies the model)`, `effort "high"`,
		"Keep subjective comparisons out of launch decisions", "Run `herdr pane read` on the worker's computer.")
	if strings.Contains(doc, "stored-model") || strings.Contains(doc, "{{WDEFAULTS}}") {
		t.Fatal("manual has a stale model or unresolved defaults")
	}
	sp.st.Settings.WorkerAlias = ""
	sp.st.Settings.WorkerMachine = ""
	mustInclude(t, read(), `computer "hub"`, `model "stored-model"`)
	mustInclude(t, sp.sessionStart(), "already has the generated Collie Router instructions", "Otherwise read ROUTER.md now.", "Then read memory/instructions.md")
}

func TestRouterConditionalReplyKeepsScreenBoundary(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	prompt := sp.deliveryPrompt(routerName, "/opt/bin/collie", []*Trigger{{ID: "t3", Text: "rate limit reached"}}, larkDelivery{}, false, 120)
	_, guide, found := strings.Cut(prompt, "\n"+routerReplyGuidance)
	if !found {
		t.Fatal("delivery is missing the reply and screen boundary")
	}
	mustInclude(t, guide, "only for an answer, verified result or decision", "/opt/bin/collie reply", "≤120 characters", "Follow each event’s return instructions")
	for _, boundary := range []string{routerReplyGuidance + guide, "Reply with `collie reply`, usually ≤120 characters."} {
		screen := "rate limit reached\n" + boundary
		if msg, _ := routerScreenError(screen+"\nDone\n❯", false); msg != "" {
			t.Fatalf("counted a prompt echo as an API stop: %q", msg)
		}
		if msg, kind := routerScreenError(screen+"\nrate limit reached\n❯", false); msg != "rate limit reached" || kind != stopQuota {
			t.Fatalf("missed a real failure following the prompt: %q (%v)", msg, kind)
		}
	}
}
