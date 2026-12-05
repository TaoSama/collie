package collie

import (
	"log"
	"slices"
	"strings"
)

func (sp *Super) workerOnExternalLocked(w *Worker, extensionWrite bool) bool {
	var anchor *Trigger
	if extensionWrite && w.LarkRequestTrigger != "" {
		anchor = sp.callerTriggerLocked(w.LarkRequestTrigger)
		if !sp.ownerLarkRequestLocked(anchor) {
			return true
		}
	}
	ownThread := ""
	if strings.HasPrefix(w.Thread, extThreadPrefix) {
		if !extensionWrite {
			return true
		}
		request := anchor
		if w.ConvTrigger != "" {
			request = sp.callerTriggerLocked(w.ConvTrigger)
		}
		if request == nil || request.Thread != w.Thread || !sp.ownerLarkRequestLocked(request) {
			return true
		}
		if w.ConvTrigger != "" {
			ownThread = w.Thread
		}
	}
	for id, th := range sp.st.Threads {
		if id != ownThread && strings.HasPrefix(id, extThreadPrefix) && slices.Contains(th.Subscribers, w.Name) {
			return true
		}
	}
	return false
}

// An ended worker can retain its pane while it is still visible to the agent.
func (sp *Super) endedWorkerOnPaneLocked(pane string, extensionWrite bool) (matched, external bool) {
	for _, w := range sp.st.Workers {
		if w.Ended && w.PaneID == pane {
			matched = true
			if sp.workerOnExternalLocked(w, extensionWrite) {
				return true, true
			}
		}
	}
	return matched, false
}

func (sp *Super) callerTriggerLocked(id string) *Trigger {
	if id == "" {
		return nil
	}
	t, err := sp.deliveryTriggerLocked(id)
	if err != nil {
		log.Printf("check caller request %s: %v", id, err)
		return nil
	}
	return t
}

func (sp *Super) ownerLarkRequestLocked(t *Trigger) bool {
	if t == nil || !isLarkSource(t.Source) {
		return false
	}
	delivery, ok := sp.larkDeliveryLocked(t)
	return ok && delivery.mode == larkOwner
}
