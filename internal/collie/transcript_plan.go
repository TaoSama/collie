package collie

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"strings"
)

type planStep struct {
	Text   string `json:"text"`
	Status string `json:"status"`
}

func (t *transcript) recordPlan(name string, raw json.RawMessage) {
	switch strings.ToLower(name) {
	case "update_plan", "todowrite", "todo_write", "update_steps":
	default:
		return
	}
	// Codex wraps its arguments in a JSON string. Some step tools similarly
	// wrap their list.
	raw = unwrapPlanJSON(raw)
	var args struct{ Plan, Todos, Steps json.RawMessage }
	if json.Unmarshal(raw, &args) != nil {
		return
	}
	var steps []struct{ Step, Content, Title, ActiveForm, Status string }
	if json.Unmarshal(unwrapPlanJSON([]byte(cmp.Or(string(args.Plan), string(args.Todos), string(args.Steps)))), &steps) != nil || steps == nil {
		return
	}
	plan := make([]planStep, 0, len(steps))
	for _, step := range steps {
		text := clip(cmp.Or(step.Step, step.Content, step.Title, step.ActiveForm), maxInput)
		if text == "" {
			continue
		}
		status := "pending"
		switch strings.ToLower(step.Status) {
		case "completed", "done":
			status = "completed"
		case "in_progress", "running", "active":
			status = "in_progress"
		case "skipped", "cancelled", "canceled":
			status = "skipped"
		case "failed", "error":
			status = "failed"
		}
		plan = append(plan, planStep{Text: text, Status: status})
	}
	if len(steps) == 0 || len(plan) > 0 {
		t.plan, t.planBoundary = plan, t.wbBoundary
	}
}

func unwrapPlanJSON(raw []byte) []byte {
	var inner string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &inner) == nil {
		return []byte(inner)
	}
	return raw
}

// The cold tail may start after the last plan, or inside its turn. Read only
// plan and user records from the full log so the normal parser still enforces
// private turn and compaction boundaries.
func (t *transcript) recoverPlan(ctx context.Context, f io.ReaderAt) error {
	scan := newTranscript(t.path, t.format)
	scan.ordinary = t.ordinary
	r := bufio.NewReaderSize(io.NewSectionReader(f, 0, t.offset), 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			prefix := bytes.Clone(line)
			line, err = r.ReadBytes('\n')
			line = append(prefix, line...)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if !mayAffectPlan(line) {
			continue
		}
		scan.line(line)
		scan.msgs, scan.pending = nil, nil
		scan.clearTurnTools()
		clear(scan.tools)
	}
	t.plan, t.planBoundary = scan.plan, scan.planBoundary
	t.wbTurn, t.wbBoundary, t.wbSeen = scan.wbTurn, scan.wbBoundary, scan.wbSeen
	return nil
}

func mayAffectPlan(line []byte) bool {
	for _, marker := range []string{`"user"`, `"queued_command"`, `"USER_INPUT"`, "update_plan", "TodoWrite", "todowrite", "todo_write", "update_steps"} {
		if bytes.Contains(line, []byte(marker)) {
			return true
		}
	}
	return false
}
