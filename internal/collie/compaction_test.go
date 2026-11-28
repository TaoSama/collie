package collie

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestScreenCompacting(t *testing.T) {
	for _, tt := range []struct {
		kind, screen string
		want         bool
	}{
		{"claude", "✽ Compacting conversation… (1s · ↓ 2 tokens)\n\n────────\n❯\n────────\n⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt", true},
		{"codex", "◦ Compacting context (1s • esc to interrupt)\n› Ask Codex to do anything", true},
		{"agy", "> /compact\n⣯  Compacting conversation… (1s · esc to cancel)\nesc to cancel   auto · Gemini 4 Neon · high", true},
		{"agy", "Conversation compacted\n3 steps summarized\n>\n? for shortcuts   auto", false},
		{"claude", "● Error compacting conversation\n❯", false},
		{"claude", "● Started a shell\n❯\n ⏵⏵ bypass permissions on · 1 shell", false},
		{"codex", "› Please explain what Compacting context means\n• Working (2s • esc to interrupt)", false},
		{"codex", "• Context compacted\n› Ask Codex to do anything", false},
		{"claude", "✽ Compacting conversation… (1s)\n● OK\n❯", false},
		{"agy", "◯ wait for build   2m", false},
	} {
		t.Run(tt.kind+"/"+tt.screen, func(t *testing.T) {
			if got := screenCompacting(tt.kind, tt.screen); got != tt.want {
				t.Fatalf("compacting = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTickDefersWorkerCompletionWhileCompacting(t *testing.T) {
	_, sp, p := simAgent(t)
	sp.st.Settings.Paused = true
	w := &Worker{Name: "worker-1", Thread: mainThread, Status: "working", PaneID: "wA:p1"}
	sp.st.Workers[w.Name] = w
	ctx := context.Background()

	p.status, p.completionSeq = "done", 2
	p.detection = "✻ Compacting conversation… (2s)\n❯\n ⏵⏵ bypass permissions on · esc to interrupt"
	sp.tick(ctx)
	if w.Status != "working" || w.CompletionSeq != 0 || w.Background != nil || len(sp.st.Triggers) != 0 {
		t.Fatalf("compaction settled the turn: %+v", w)
	}

	p.detection = "● OK\n❯"
	sp.tick(ctx)
	if w.Status != "done" || w.Background == nil {
		t.Fatalf("the completed turn was not picked up: %+v", w)
	}
	w.Background.clearAt = time.Now().Add(-backgroundFooterGrace)
	sp.tick(ctx)
	if got := sp.st.Triggers; len(got) != 1 || !strings.Contains(got[0].Text, "finished a turn") {
		t.Fatalf("want one completion, got %+v", got)
	}
}
