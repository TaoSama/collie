package collie

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The prompts with the topics-and-goals setting off must stay exactly what
// they were before the setting existed. testdata/topics_off/ holds those
// outputs, rendered by the code before the change; regenerate them only from
// that code (COLLIE_TOPICS_GOLDEN_WRITE=1).
const topicsGoldenDir = "testdata/topics_off"

// topicsGoldenSuper is a hub with chat, worker reports and Collie replies.
func topicsGoldenSuper(t *testing.T) *Super {
	t.Helper()
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	at := time.Date(2026, 12, 6, 9, 30, 0, 0, time.UTC)
	sp.st.Workers = map[string]*Worker{"okr-w": {Name: "okr-w", Kind: "claude", Thread: mainThread, Task: "整理目标", Status: "working", CreatedAt: at}}
	sp.st.Entries = []*Entry{
		{ID: "e1", Role: "user", Thread: mainThread, Text: "帮我把话题和目标做出来", At: at},
		{ID: "e2", Role: "collie", Thread: mainThread, Text: "好的，派 okr-w 去做", At: at.Add(time.Minute), Re: &Quote{Entry: "e1", Who: "user", Text: "帮我把话题和目标做出来"}},
		{ID: "e3", Role: "event", Thread: mainThread, Text: "派出 okr-w", At: at.Add(2 * time.Minute), Ref: "okr-w", Tone: "spawn"},
		{ID: "e4", Role: "event", Thread: mainThread, Text: "okr-w 回报：完成", At: at.Add(3 * time.Minute), Ref: "okr-w", Tone: "done"},
		{ID: "e5", Role: "collie", Thread: mainThread, Text: "做完了，\n请看", At: at.Add(4 * time.Minute), Options: []string{"好", "再改"}},
		{ID: "e6", Role: "collie", Thread: "t-other", Text: "另一件事", At: at.Add(5 * time.Minute)},
	}
	return sp
}

func topicsGoldenTriggers() []*Trigger {
	at := time.Date(2026, 12, 6, 9, 40, 0, 0, time.UTC)
	return []*Trigger{
		{ID: "t1", Source: "chat", Thread: mainThread, Text: "继续", At: at, Action: "respond", Ref: "e1"},
		{ID: "t2", Source: "worker", Thread: mainThread, From: "okr-w", Text: "okr-w 回报：完成", At: at, Action: "respond", Ref: "okr-w"},
		{ID: "t3", Source: "webhook:ci", Thread: "t-other", Text: "build ok", At: at, Action: "candidate"},
	}
}

// topicsGoldenOutputs renders every prompt the setting may touch.
func topicsGoldenOutputs(t *testing.T, sp *Super) map[string]string {
	t.Helper()
	out := map[string]string{}
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(sp.routerDir(), name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, wb := range []bool{false, true} {
		sp.s.ext = &extHost{sets: map[string]ExtSetting{featureWorkbench: {Enabled: wb}}}
		if err := sp.writeRouterFiles(); err != nil {
			t.Fatal(err)
		}
		suffix := map[bool]string{false: "", true: "_wb"}[wb]
		out["router"+suffix+".md"] = read("ROUTER.md")
		out["messages"+suffix+".md"] = read(filepath.Join("memory", "messages.md"))
		out["dream"+suffix+".txt"] = sp.renderDreamPrompt(time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC), "/opt/bin/collie")
	}
	sp.s.ext = nil
	// The old single-file memory: Dream migrates it first.
	legacy := filepath.Join(sp.routerDir(), "memory.md")
	if err := os.WriteFile(legacy, []byte("old memory\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out["dream_legacy.txt"] = sp.renderDreamPrompt(time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC), "/opt/bin/collie")
	if err := os.Remove(legacy); err != nil {
		t.Fatal(err)
	}
	list := topicsGoldenTriggers()
	out["delivery_single.txt"] = sp.deliveryPrompt(routerName, "/opt/bin/collie", list[:1], larkDelivery{}, false, 120)
	out["delivery_worker.txt"] = sp.deliveryPrompt(routerName, "/opt/bin/collie", list[1:2], larkDelivery{}, false, 120)
	out["delivery_batch.txt"] = sp.deliveryPrompt(routerName, "/opt/bin/collie", list, larkDelivery{}, false, 120)
	out["delivery_to_worker.txt"] = sp.deliveryPrompt("okr-w", "/opt/bin/collie", list[:1], larkDelivery{}, false, 120)
	return out
}

func TestTopicsOffGoldenCapture(t *testing.T) {
	if os.Getenv("COLLIE_TOPICS_GOLDEN_WRITE") != "1" {
		t.Skip("set COLLIE_TOPICS_GOLDEN_WRITE=1 on the code before the setting to regenerate")
	}
	if err := os.MkdirAll(topicsGoldenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range topicsGoldenOutputs(t, topicsGoldenSuper(t)) {
		if err := os.WriteFile(filepath.Join(topicsGoldenDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
