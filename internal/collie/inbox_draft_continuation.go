package collie

import (
	"fmt"
	"log"
	"strings"
	"time"
)

type draftContinuation struct {
	Target  string
	Request *draftRequestAnchor
}

const draftResultRetryWait = time.Second

// resumeDraftRequest arms the continuation only when the action returned
// pending. A fast terminal result is returned inline and must not emit again.
func (h *extHost) resumeDraftRequest(id string) error {
	h.draftMu.Lock()
	d := h.drafts[id]
	if d == nil || d.continuation == nil {
		h.draftMu.Unlock()
		return fmt.Errorf("草稿续接不存在")
	}
	if d.resume {
		h.draftMu.Unlock()
		return nil
	}
	d.resume = true
	terminal := d.Status != "pending"
	if terminal {
		if err := h.queueDraftResultLocked(d); err != nil {
			h.retryDraftResultLaterLocked(d)
			h.draftMu.Unlock()
			return err
		}
	}
	h.draftMu.Unlock()
	if terminal {
		h.sp.wakeRouterLoop()
	}
	return nil
}

// queueDraftResultLocked persists the continuation before a terminal draft
// becomes visible. h.draftMu must be held.
func (h *extHost) queueDraftResultLocked(d *inboxDraft) error {
	if d.continuation == nil || !d.resume || d.notified {
		return nil
	}
	anchor := *d.continuation.Request
	text := fmt.Sprintf("先前 draft_message 的草稿 %s 已到终态（%s）。用 larkx get_draft 读取结果并继续原请求；草稿仍需人在收件箱确认，不要自动发送。", d.ID, d.Status)
	sp := h.sp
	sp.mu.Lock()
	t, th := sp.prepareTriggerLocked(inboxDraftResultSource, anchor.Thread, "you", text, inboxDraftResultSource+":"+d.ID, d.continuation.Target, d.ID)
	var err error
	if t != nil {
		t.Immediate = true
		t.DraftRequest = &anchor
		if original := sp.callerTriggerLocked(anchor.ID); original != nil {
			t.LarkRequest = cloneTrigger(original).LarkRequest
		}
		err = sp.commitTriggerLocked(t, th, nil, nil)
	}
	sp.mu.Unlock()
	if err != nil {
		return err
	}
	d.notified = true
	return nil
}

func (h *extHost) retryDraftResultLaterLocked(d *inboxDraft) {
	if d.timer != nil {
		d.timer.Stop()
	}
	d.timer = time.AfterFunc(draftResultRetryWait, func() { h.retryDraftResult(d.ID) })
}

func (h *extHost) retryDraftResult(id string) {
	h.draftMu.Lock()
	d := h.drafts[id]
	if d == nil || !d.resume || d.notified || d.Status == "pending" {
		h.draftMu.Unlock()
		return
	}
	if err := h.queueDraftResultLocked(d); err != nil {
		h.retryDraftResultLaterLocked(d)
		h.draftMu.Unlock()
		log.Printf("inbox draft %s: retry terminal continuation: %v", id, err)
		return
	}
	h.draftMu.Unlock()
	h.sp.wakeRouterLoop()
}

// settleDraft changes a pending draft to done/error after its continuation is
// durable. allowExpired covers the timeout itself and retries of an accepted
// result whose persistence is still pending.
func (h *extHost) settleDraft(id, text, errMsg string, allowExpired bool) (bool, error) {
	h.draftMu.Lock()
	d := h.drafts[id]
	if d == nil || d.Status != "pending" {
		h.draftMu.Unlock()
		return false, nil
	}
	if !allowExpired && time.Since(d.CreatedAt) > draftTimeout {
		h.draftMu.Unlock()
		if _, err := h.expireDraft(id); err != nil {
			return false, err
		}
		return false, nil
	}
	if errMsg != "" {
		d.Status, d.Error = "error", errMsg
	} else {
		d.Status, d.Draft = "done", strings.TrimSpace(text)
	}
	if err := h.queueDraftResultLocked(d); err != nil {
		d.Status, d.Draft, d.Error = "pending", "", ""
		if d.timer != nil {
			d.timer.Stop()
		}
		// The terminal value stays private until its event is durable. Retry the
		// accepted result even if the database recovers after the nominal timeout.
		d.timer = time.AfterFunc(draftResultRetryWait, func() { h.retryDraftSettlement(id, text, errMsg) })
		h.draftMu.Unlock()
		return false, err
	}
	if d.timer != nil {
		d.timer.Stop()
	}
	ch := d.done
	wake := d.resume && d.notified
	h.draftMu.Unlock()
	select {
	case <-ch:
	default:
		close(ch)
	}
	if wake {
		h.sp.wakeRouterLoop()
	}
	return true, nil
}

func (h *extHost) retryDraftSettlement(id, text, errMsg string) {
	if _, err := h.settleDraft(id, text, errMsg, true); err != nil {
		log.Printf("inbox draft %s: retry result continuation: %v", id, err)
	}
}

func (h *extHost) expireDraft(id string) (bool, error) {
	return h.settleDraft(id, "", draftTimeoutMessage, true)
}

func (h *extHost) stopDraftTimeouts() {
	h.draftMu.Lock()
	for _, d := range h.drafts {
		if d.timer != nil {
			d.timer.Stop()
		}
	}
	h.draftMu.Unlock()
}

func (h *extHost) timeoutDraft(id string) {
	if _, err := h.expireDraft(id); err != nil {
		log.Printf("inbox draft %s: persist timeout continuation: %v", id, err)
	}
}
