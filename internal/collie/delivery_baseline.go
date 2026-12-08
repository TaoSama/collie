package collie

import (
	"context"
	"errors"
	"slices"
	"time"
)

type receiptEvidence struct {
	screen   string
	screenOK bool
	found    map[string]bool
	mark     promptEventCursor
	idMarks  map[string]promptEventCursor
	legacy   bool
}

func (sp *Super) retryingDeliveryLocked(target string, t *Trigger) bool {
	if target == routerName {
		return sp.routerTurn != nil && slices.Contains(sp.routerTurn.Rejected, t.ID)
	}
	w := sp.st.Workers[target]
	return w != nil && w.RetryBrief == t.ID
}

func (sp *Super) effectiveDeliveryBaselineLocked(target string, t *Trigger, attempt deliveryAttempt) *deliveryBaseline {
	if attempt.Baseline != nil {
		cp := *attempt.Baseline
		return &cp
	}
	if sp.retryingDeliveryLocked(target, t) {
		// A retry without a persisted baseline cannot distinguish old rejected
		// echoes or log entries from new delivery evidence.
		return &deliveryBaseline{}
	}
	return nil
}

func (sp *Super) captureRetryBaseline(ctx context.Context, pane, id string) *deliveryBaseline {
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	var info struct {
		Agent Agent `json:"agent"`
	}
	screenOK := false
	seen := 0
	if pane != "" && sp.s.herdr.Call(readCtx, "agent.get", map[string]any{"target": pane}, &info) == nil {
		if res, err := sp.s.herdr.Read(readCtx, pane, "recent_unwrapped", "text", promptReadLines); err == nil {
			screenOK = true
			seen = screenPrompt(res.Text, receiptProbe(id), deref(info.Agent.Agent)).seen
		}
	}
	cancel()
	logCursor, logOK := sp.s.promptEventBaseline(ctx, pane, id)
	if !screenOK && logCursor.Generation == "" {
		logOK = false
	}
	return &deliveryBaseline{
		ScreenOK: screenOK,
		Seen:     seen,
		Log:      logCursor,
		LogOK:    logOK,
	}
}

func receiptProbe(id string) string { return "#" + id + " · " }

func receiptOnScreen(text, kind, id string) bool {
	return receiptOnScreenWithBaseline(text, kind, id, nil)
}

func receiptOnScreenWithBaseline(text, kind, id string, baseline *deliveryBaseline) bool {
	if baseline != nil && !baseline.ScreenOK {
		return false
	}
	look := screenPrompt(text, receiptProbe(id), kind)
	if look.typed != 0 {
		return false
	}
	minSeen := 0
	if baseline != nil {
		minSeen = baseline.Seen
	}
	return look.seen > minSeen
}

// A pane which has closed can no longer give evidence for the receipt.
func (sp *Super) receiptScreen(ctx context.Context, pane string) (text string, screenOK, logAllowed bool) {
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	res, err := sp.s.herdr.Read(readCtx, pane, "recent_unwrapped", "text", promptReadLines)
	if err == nil {
		return res.Text, true, true
	}
	var he *HerdrError
	return "", false, !errors.As(err, &he) || he.Code != "pane_not_found"
}

func (sp *Super) checkBaselineLog(ctx context.Context, pane, id string, baseline *deliveryBaseline, prev promptEventCursor) (bool, promptEventCursor) {
	mark := baseline.Log
	if prev.Generation == mark.Generation && prev.Offset > mark.Offset {
		mark = prev
	}
	result := sp.s.promptEventsWithMode(ctx, pane, []string{id}, mark, true)
	return slices.Contains(result.Found, id), result.Cursor
}

func (sp *Super) retryLogCheck(pane, id string, baseline *deliveryBaseline) func(context.Context) bool {
	if baseline == nil || !baseline.LogOK {
		return func(context.Context) bool { return false }
	}
	var prev promptEventCursor
	strict := baseline.Log.Generation != ""
	return func(ctx context.Context) bool {
		logCtx, cancel := context.WithTimeout(ctx, promptLogWait)
		defer cancel()
		if !strict {
			result := sp.s.promptEventsWithMode(logCtx, pane, []string{id}, prev, false)
			if result.Cursor.Generation != "" {
				prev = result.Cursor
			}
			return slices.Contains(result.Found, id)
		}
		ok, cursor := sp.checkBaselineLog(logCtx, pane, id, baseline, prev)
		if cursor.Generation == baseline.Log.Generation && cursor.Offset > prev.Offset {
			prev = cursor
		}
		return ok
	}
}

func (sp *Super) readReceiptEvidence(ctx context.Context, pane, kind string, ids []string, marks map[string]promptEventCursor, baselines map[string]*deliveryBaseline) receiptEvidence {
	text, screenOK, logAllowed := sp.receiptScreen(ctx, pane)
	found := make(map[string]bool, len(ids))
	var plainMissing, anchoredMissing []string
	for _, id := range ids {
		b := baselines[id]
		if receiptOnScreenWithBaseline(text, kind, id, b) {
			found[id] = true
			continue
		}
		if b == nil || (b.LogOK && b.Log.Generation == "") {
			plainMissing = append(plainMissing, id)
		} else if b.LogOK {
			anchoredMissing = append(anchoredMissing, id)
		}
	}
	if !logAllowed || (len(plainMissing) == 0 && len(anchoredMissing) == 0) {
		return receiptEvidence{screen: text, screenOK: screenOK, found: found}
	}

	logCtx, cancel := context.WithTimeout(ctx, promptLogWait)
	defer cancel()
	ev := receiptEvidence{screen: text, screenOK: screenOK, found: found}
	if len(plainMissing) > 0 {
		// All requested IDs must have covered the prefix before the shared mark.
		mark := marks[plainMissing[0]]
		for _, id := range plainMissing[1:] {
			prev := marks[id]
			if prev.Generation != mark.Generation {
				mark = promptEventCursor{}
				break
			}
			mark.Offset = min(mark.Offset, prev.Offset)
		}
		result := sp.s.promptEvents(logCtx, pane, plainMissing, mark)
		for _, id := range result.Found {
			found[id] = true
		}
		ev.mark, ev.legacy = result.Cursor, result.Found == nil
	}
	if len(anchoredMissing) > 0 {
		ev.idMarks = make(map[string]promptEventCursor, len(anchoredMissing))
		for _, id := range anchoredMissing {
			ok, cursor := sp.checkBaselineLog(logCtx, pane, id, baselines[id], marks[id])
			if ok {
				found[id] = true
			}
			if cursor.Generation != "" {
				ev.idMarks[id] = cursor
			}
		}
	}
	return ev
}

func (sp *Super) receiptFound(ctx context.Context, pane, id string, evidence receiptEvidence, baseline *deliveryBaseline) bool {
	return evidence.found[id] || baseline == nil && evidence.legacy && ctx.Err() == nil && sp.inLog(ctx, pane, "\n"+receiptProbe(id))
}
