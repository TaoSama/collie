package collie

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTranscriptPlanAcrossFormats(t *testing.T) {
	for _, tc := range []struct {
		format, user, call, args, filler string
	}{
		{"codex", `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"text":"Start"}]}}`,
			`{"type":"response_item","payload":{"type":"function_call","name":"update_plan","arguments":%q}}`,
			`{"plan":[{"step":"Verify the result","status":"in_progress"}]}`,
			`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"text":%q}]}}`},
		{"claude", `{"type":"user","message":{"content":"Start"}}`,
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"TodoWrite","input":%s}]}}`,
			`{"todos":[{"content":"Verify the result","status":"running"}]}`,
			`{"type":"assistant","message":{"id":"%d","content":[{"type":"text","text":%q}]}}`},
		{"agy", `{"type":"USER_INPUT","content":"Start"}`,
			`{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"update_steps","args":%s}]}`,
			`{"Steps":"[{\"Title\":\"Verify the result\",\"Status\":\"active\"}]"}`,
			`{"type":"PLANNER_RESPONSE","content":%q}`},
	} {
		t.Run(tc.format, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "turn.jsonl")
			var log strings.Builder
			fmt.Fprintln(&log, tc.user)
			fmt.Fprintf(&log, tc.call+"\n", tc.args)
			text := strings.Repeat("x", 12<<10)
			for i := range maxMessages * 2 {
				if tc.format == "claude" {
					fmt.Fprintf(&log, tc.filler+"\n", i, text)
				} else {
					fmt.Fprintf(&log, tc.filler+"\n", text)
				}
			}
			must(t, os.WriteFile(path, []byte(log.String()), 0600))
			tr := newTranscript(path, tc.format)
			tr.ordinary = true
			must(t, tr.load(t.Context(), nil, true))
			page, _ := tr.publicPage()
			want := []planStep{{Text: "Verify the result", Status: "in_progress"}}
			if tr.began == 0 || len(page.Messages) != maxMessages || page.Earlier == 0 || !slices.Equal(page.Plan, want) {
				t.Fatalf("tail at %d, window %d, cursor %d, plan %+v", tr.began, len(page.Messages), page.Earlier, page.Plan)
			}
			for _, msg := range page.Messages {
				if msg.Kind == "tool" {
					t.Fatal("the old plan call is still in the message window")
				}
			}
		})
	}
}

func TestTranscriptPlanUpdateAndClear(t *testing.T) {
	tr := newTranscript("", "codex")
	var sync msgSync
	if patch := sync.patch(tr); patch == nil || patch.Plan != nil {
		t.Fatalf("empty patch: %+v", patch)
	}
	const call = `{"type":"response_item","payload":{"type":"function_call","call_id":"plan","name":"update_plan","arguments":%q}}`
	update := func(args string) {
		t.Helper()
		if !tr.line([]byte(fmt.Sprintf(call, args))) {
			t.Fatal("lost the tool call")
		}
	}
	update(`{"plan":[{"step":"Start","status":"completed"}]}`)
	if patch := sync.patch(tr); !slices.Equal(patch.Plan, []planStep{{Text: "Start", Status: "completed"}}) {
		t.Fatalf("initial plan: %+v", patch.Plan)
	}
	update(`{"plan":[{"step":"Finish","status":"pending"}]}`)
	update(`{"plan":[{"status":"completed"}]}`)
	if patch := sync.patch(tr); !slices.Equal(patch.Plan, []planStep{{Text: "Finish", Status: "pending"}}) {
		t.Fatalf("malformed update replaced the latest valid plan: %+v", patch.Plan)
	}
	update(`{"plan":[]}`)
	patch := sync.patch(tr)
	if patch == nil || patch.Plan == nil || len(patch.Plan) != 0 || sync.patch(tr) != nil {
		t.Fatalf("plan did not clear and settle: %+v", patch)
	}
	body, err := json.Marshal(patch)
	must(t, err)
	if !strings.Contains(string(body), `"plan":[]`) {
		t.Fatalf("wire patch did not carry the cleared plan: %s", body)
	}
}
