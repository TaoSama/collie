package collie

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSuperSayTopicAndQuotePriority(t *testing.T) {
	sp, _, call := newPendingTestEnv(t)

	// Seed an entry under topic B and an untagged entry.
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "e1", Role: "collie", Thread: mainThread, Text: "来自话题B", Topic: "话题B", At: at},
		&Entry{ID: "e2", Role: "collie", Thread: mainThread, Text: "无话题消息", At: at.Add(time.Minute)},
	)
	sp.st.Seq = 2
	sp.mu.Unlock()

	postSay := func(body map[string]any) map[string]any {
		t.Helper()
		w := call(http.MethodPost, "/api/super/say", body)
		if w.Code != http.StatusOK {
			t.Fatalf("POST /api/super/say = %d: %s", w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode ack: %v", err)
		}
		return out
	}

	// 1. Explicit topic is cleaned, persisted, returned in ACK, preserved on client_id retry,
	//    and attached to Router delivery as [topic: ...].
	ack1 := postSay(map[string]any{
		"text":      "帮我查下状态",
		"topic":     "  话题A\n附加  ",
		"client_id": "cid-explicit-1",
	})
	if ack1["topic"] != "话题A 附加" {
		t.Fatalf("ack1 topic = %v, want %q", ack1["topic"], "话题A 附加")
	}
	ack1Retry := postSay(map[string]any{
		"text":      "帮我查下状态",
		"topic":     "其他话题",
		"client_id": "cid-explicit-1",
	})
	if ack1Retry["entry"] != ack1["entry"] || ack1Retry["topic"] != "话题A 附加" {
		t.Fatalf("idempotent retry ack = %+v, want entry=%v topic=%q", ack1Retry, ack1["entry"], "话题A 附加")
	}
	sp.mu.Lock()
	eExplicit, _ := sp.entryLocked(ack1["entry"].(string))
	trExplicit := sp.st.trigger(ack1["trigger"].(string))
	sp.mu.Unlock()
	if eExplicit == nil || eExplicit.Topic != "话题A 附加" {
		t.Fatalf("stored entry = %+v", eExplicit)
	}
	if trExplicit == nil {
		t.Fatal("missing trigger for explicit topic say")
	}
	delivery := sp.deliveryPrompt(routerName, "/opt/bin/collie", []*Trigger{trExplicit}, larkDelivery{}, false, 120)
	if !strings.Contains(delivery, "· [topic: 话题A 附加] ·") {
		t.Fatalf("router delivery missing topic tag:\n%s", delivery)
	}

	// 2. Quote priority: quoting an entry in topic B overrides body.Topic = topic A.
	ackQuote := postSay(map[string]any{
		"text":      "追问话题B",
		"re":        "e1",
		"topic":     "话题A",
		"client_id": "cid-quote-b",
	})
	if ackQuote["topic"] != "话题B" {
		t.Fatalf("quote-priority ack topic = %v, want %q", ackQuote["topic"], "话题B")
	}
	sp.mu.Lock()
	eQuote, _ := sp.entryLocked(ackQuote["entry"].(string))
	sp.mu.Unlock()
	if eQuote == nil || eQuote.Topic != "话题B" {
		t.Fatalf("quote-priority stored entry = %+v", eQuote)
	}

	// 3. Quoting an untagged entry falls back to explicit body.Topic.
	ackUntaggedQuote := postSay(map[string]any{
		"text":      "追问无话题",
		"re":        "e2",
		"topic":     "话题A",
		"client_id": "cid-quote-untagged",
	})
	if ackUntaggedQuote["topic"] != "话题A" {
		t.Fatalf("untagged quote fallback topic = %v, want %q", ackUntaggedQuote["topic"], "话题A")
	}
}

func TestLeaderSayTopicAndIdempotentAck(t *testing.T) {
	sp, _, call := newPendingTestEnv(t)

	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "e1", Role: "collie", Thread: mainThread, Text: "来自话题B", Topic: "话题B", At: at},
	)
	sp.st.Seq = 1
	sp.mu.Unlock()

	postSay := func(body map[string]any) map[string]any {
		t.Helper()
		w := call(http.MethodPost, "/api/super/say", body)
		if w.Code != http.StatusOK {
			t.Fatalf("POST /api/super/say = %d: %s", w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode ack: %v", err)
		}
		return out
	}

	// 1. Leader say with explicit topic tags both mine and result card, and returns topic in first + retry ACK.
	ack1 := postSay(map[string]any{
		"text":      "/goal check build",
		"topic":     "构建监控",
		"client_id": "cid-leader-1",
	})
	if ack1["topic"] != "构建监控" {
		t.Fatalf("leader first ack = %+v, want topic 构建监控", ack1)
	}
	ack1Retry := postSay(map[string]any{
		"text":      "/goal check build",
		"topic":     "别的话题",
		"client_id": "cid-leader-1",
	})
	if ack1Retry["entry"] != ack1["entry"] || ack1Retry["topic"] != "构建监控" {
		t.Fatalf("leader retry ack = %+v, want entry=%v topic=构建监控", ack1Retry, ack1["entry"])
	}
	sp.mu.Lock()
	if len(sp.st.Entries) != 3 {
		sp.mu.Unlock()
		t.Fatalf("entries len = %d, want 3", len(sp.st.Entries))
	}
	mine, card := sp.st.Entries[1], sp.st.Entries[2]
	sp.mu.Unlock()
	if mine.Topic != "构建监控" || card.Topic != "构建监控" || card.Tone != "leader-off" {
		t.Fatalf("leader mine=%+v card=%+v", mine, card)
	}

	// 2. Leader say with cross-topic quote respects quote priority on both mine and card.
	ack2 := postSay(map[string]any{
		"text":      "/loop 30m check",
		"re":        "e1",
		"topic":     "构建监控",
		"client_id": "cid-leader-quote",
	})
	if ack2["topic"] != "话题B" {
		t.Fatalf("leader quote ack = %+v, want topic 话题B", ack2)
	}
	sp.mu.Lock()
	mine2, card2 := sp.st.Entries[3], sp.st.Entries[4]
	sp.mu.Unlock()
	if mine2.Topic != "话题B" || card2.Topic != "话题B" {
		t.Fatalf("leader quote mine=%+v card=%+v", mine2, card2)
	}
}
