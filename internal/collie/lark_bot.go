package collie

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

const (
	larkBotID     = "lark-bot"
	larkBotSource = extThreadPrefix + larkBotID
)

func isLarkExtension(id string) bool  { return id == larkxID || id == larkBotID }
func isLarkSource(source string) bool { return source == larkSource || source == larkBotSource }

func (in incomingMsg) addressedRequest(ext, word string) (string, bool) {
	request, triggered := afterTrigger(in.Text, word)
	if ext == larkBotID {
		if !triggered {
			request = strings.TrimSpace(in.Text)
		}
		return request, (triggered || request != "") && (in.ChatKind == "dm" || in.Addressed)
	}
	if !triggered && in.Mention && in.fromYou() {
		return strings.TrimSpace(in.Text), true
	}
	return request, triggered
}

func (r *extRun) larkBotBinding(ctx context.Context) (extproto.ChannelBinding, error) {
	var st extproto.Status
	if r.h.run(larkBotID) != r {
		return extproto.ChannelBinding{}, extproto.Errorf(extproto.ErrNotRunning, "bot instance is no longer active")
	}
	if err := r.call(ctx, extproto.MStatus, r.contribution(), &st); err != nil {
		return extproto.ChannelBinding{}, err
	}
	r.mu.Lock()
	r.status, r.statusAt = st, time.Now()
	r.mu.Unlock()
	if st.State != extproto.StateOK || st.Binding == nil || st.Binding.ID == "" || st.Binding.Owner == "" {
		return extproto.ChannelBinding{}, extproto.Errorf(extproto.ErrNotSignedIn, "bot has no verified owner binding")
	}
	return *st.Binding, nil
}

func (h *extHost) larkBotRequestAllowed(c InboxConv, in incomingMsg) bool {
	if !in.Owner || in.Sender == "" || !c.On || in.ChatKind != c.Kind {
		return false
	}
	set := h.setting(larkBotID)
	return set.Enabled && in.BindingEpoch == set.BindingEpoch &&
		!in.At.Before(set.EnabledAt) && !in.At.Before(c.BotOpenedAt) &&
		(c.Kind == "dm" || h.sp.larkBotGroupWorkerLocked(c, set))
}

func (sp *Super) larkBotGroupWorkerLocked(c InboxConv, set ExtSetting) bool {
	return c.Kind == chatGroup && c.Handler == handlerAgent && set.Chosen && set.Machine != "" && set.Machine != sp.routerOnLocked()
}

func (sp *Super) larkBotDeliveryLocked(t *Trigger) (larkDelivery, bool) {
	d := larkDelivery{actor: larkOwner, mode: larkRestricted}
	ext, id, ok := channelOf(t.Thread)
	req := t.LarkRequest
	if !ok || ext != larkBotID || req == nil || req.Actor != larkOwner || req.Sender == "" || sp.s == nil || sp.s.ext == nil {
		return d, false
	}
	h := sp.s.ext
	c, ok := h.store.conv(id)
	set := h.setting(larkBotID)
	if !ok || !c.On || req.PublicEpoch != c.LarkPublicEpoch || !set.Enabled ||
		set.BindingEpoch != req.BindingEpoch || t.At.Before(set.EnabledAt) {
		return d, false
	}
	if binding := h.larkBindingSnapshot(); binding != nil &&
		(req.Sender != binding.Owner || !strings.HasPrefix(c.Chat, binding.ID+"/")) {
		return d, false
	}
	if c.Kind == "dm" {
		d.mode = larkOwner
		return d, true
	}
	return d, sp.larkBotGroupWorkerLocked(c, set) && t.WaitForConvWorker
}

func (sp *Super) larkBotTargetLocked(t *Trigger, target string) bool {
	if !t.WaitForConvWorker {
		return target == routerName
	}
	_, id, _ := channelOf(t.Thread)
	c, ok := sp.s.ext.store.conv(id)
	w := sp.st.Workers[target]
	return ok && w != nil && w.Conv == c.convKey(topicOf(t.Thread)) &&
		w.Thread == t.Thread && w.Machine == sp.s.ext.convMachine(larkBotID) && (c.Kind != chatGroup || w.hasRestrictedLaunch())
}

func (m *ExtManifest) hostCapabilities() []string {
	if m.hasManagedWebhook() {
		return []string{extproto.CapManagedWebhook}
	}
	if m.ID == larkBotID && m.has(capReceive) && m.has(capSend) && m.has(extproto.CapDecisionRespond) {
		return []string{extproto.CapDecisionRespond}
	}
	return nil
}

// A queued automatic reply keeps the authorization of its original request.
func (h *extHost) currentLarkReply(o *OutboxItem, binding extproto.ChannelBinding) bool {
	if o.Trigger == "" {
		return true // an explicit inbox send
	}
	sp := h.sp
	sp.mu.Lock()
	defer sp.mu.Unlock()
	t, err := sp.deliveryTriggerLocked(o.Trigger)
	if err != nil {
		log.Printf("lark-bot: read reply request: %v", err)
		return false
	}
	if t == nil {
		return false
	}
	_, id, _ := channelOf(t.Thread)
	if id != o.Conv {
		return false
	}
	if t.Source == "timer" {
		return o.Kind == extproto.KindResult || o.Kind == extproto.KindProgress
	}
	if t.Source != larkBotSource || t.LarkRequest == nil || t.LarkRequest.Sender != binding.Owner {
		return false
	}
	_, allowed := sp.larkDeliveryLocked(t)
	return allowed
}

func (h *extHost) larkBindingSnapshot() *extproto.ChannelBinding {
	r := h.run(larkBotID)
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.peer == nil || r.status.State != extproto.StateOK {
		return nil
	}
	return r.status.Binding
}
