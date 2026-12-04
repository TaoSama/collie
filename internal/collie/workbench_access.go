package collie

import (
	"log"
	"slices"
	"strings"
)

func (sp *Super) workerOnExternalLocked(w *Worker) bool {
	anchor := sp.callerTriggerLocked(w.LarkRequestTrigger)
	if w.LarkRequestTrigger != "" && !sp.ownerLarkRequestLocked(anchor) {
		return true
	}
	ownThread := ""
	if strings.HasPrefix(w.Thread, extThreadPrefix) {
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
