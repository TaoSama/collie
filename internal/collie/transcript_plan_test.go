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

func TestTranscriptPlanRecoveryPreservesTailBoundary(t *testing.T) {
	const user = `{"type":"user","message":{"content":"Start the turn"}}` + "\n"
	const edit = `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Edit","id":"%s","input":{"file_path":"%s","old_string":"old","new_string":"new"}}]}}` +
		"\n" + `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"%s","content":"ok"}]}}` + "\n"
	var log strings.Builder
	log.WriteString(user)
	log.WriteString(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"TodoWrite","id":"plan","input":{"todos":[{"content":"Verify","status":"in_progress"}]}}]}}` + "\n")
	fmt.Fprintf(&log, edit, "first", "early.txt", "first")
	filler := strings.Repeat("x", 12<<10)
	for i := range maxMessages * 2 {
		fmt.Fprintf(&log, `{"type":"assistant","message":{"id":"m%d","content":[{"type":"text","text":%q}]}}`+"\n", i, filler)
	}
	fmt.Fprintf(&log, edit, "last", "late.txt", "last")
	const final = `{"type":"assistant","message":{"id":"final","content":[{"type":"text","text":"Finished the turn."}]}}` + "\n" +
		`{"type":"system","subtype":"turn_duration","durationMs":5000}` + "\n"
	for _, tc := range []struct {
		name     string
		ordinary bool
	}{{"worker receipt", true}, {"router visibility", false}} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "turn.jsonl")
			must(t, os.WriteFile(path, []byte(log.String()), 0600))
			tr := newTranscript(path, "claude")
			tr.ordinary = tc.ordinary
			must(t, tr.load(t.Context(), nil, true))
			if tr.began == 0 || !slices.Equal(tr.plan, []planStep{{Text: "Verify", Status: "in_progress"}}) {
				t.Fatalf("expected a truncated tail and recovered plan, got start %d and plan %+v", tr.began, tr.plan)
			}
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			must(t, err)
			_, err = f.WriteString(final)
			closeErr := f.Close()
			must(t, err)
			must(t, closeErr)
			if !tr.update() {
				t.Fatal("appended turn did not update the transcript")
			}
			if tc.ordinary {
				visible := tr.publicMessages()
				got := visible[len(visible)-1].TurnFiles
				if got == nil || !got.Partial || len(got.Files) != 1 || got.Files[0].Path != "late.txt" {
					t.Fatalf("expected a partial receipt for the tail edit, got %+v", got)
				}
			} else if tr.wbBoundary || !tr.wbTurn || len(tr.publicMessages()) != 0 {
				t.Fatal("the Router's partial turn became visible before a user boundary")
			}
		})
	}
}
