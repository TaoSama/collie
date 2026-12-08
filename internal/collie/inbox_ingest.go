package collie

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"
)

// fileIncoming commits the message, conversation and any resulting trigger
// together. The scheduler and the inbox see the new state only after commit.
func (h *extHost) fileIncoming(m *ExtManifest, in incomingMsg) (InboxConv, *Trigger, error) {
	reqAlias, aliasWord, aliasRest := h.resolveConvAlias(m, in)

	sp, store := h.sp, h.store
	sp.mu.Lock()
	defer sp.mu.Unlock()
	store.mu.Lock()
	defer store.mu.Unlock()

	id := convID(m.ID, in.Chat)
	prev := store.convs[id]
	if m.ID == larkBotID && prev != nil && prev.Kind != "" && in.ChatKind != "" && in.ChatKind != prev.Kind {
		return InboxConv{}, nil, nil
	}
	if in.Updated {
		if prev != nil && prev.On {
			if err := store.updateMsgViewLocked(id, in.ID, in.Text, in.View); err != nil {
				return InboxConv{}, nil, fmt.Errorf("update message: %w", err)
			}
		}
		return InboxConv{}, nil, nil
	}
	c := inboxConversation(m, in, prev)
	// The switch is about other people's messages: your own trigger word
	// works in any conversation.
	request, triggered := in.addressedRequest(m.ID, triggerWord(sp.st.Settings.ExtTrigger))
	deferToBot := false
	if c.Ext == larkxID && c.Kind == chatGroup {
		bot := h.setting(larkBotID)
		// A redelivery of an event from coexistence keeps its original routing
		// even after the bot stops, including events from closed inbox chats.
		coexist := bot.Enabled || in.At.Before(bot.EnabledAt)
		deferToBot = coexist && (in.OtherMention == nil || *in.OtherMention ||
			(!in.fromYou() && (in.HumanSender == nil || !*in.HumanSender)))
	}
	if deferToBot {
		triggered = false
	}
	dedicated := c.Handler == handlerAgent
	if c.Ext == larkBotID {
		set := h.setting(larkBotID)
		route := h.larkBotRoute(c, set)
		dedicated = route.agent
		if !h.larkBotRequestAllowed(c, in, set, route) {
			triggered = false
		}
	}
	if c.Handler == handlerAgent && triggered && reqAlias != "" {
		if w, _ := splitFirstWord(request); w == aliasWord {
			request = aliasRest
		} else {
			reqAlias = ""
		}
	} else {
		reqAlias = ""
	}
	topic := ""
	if c.Kind == chatGroup {
		topic = in.Topic // a group topic with its own agent; a direct chat is one conversation
	}
	keep := c.On || (in.fromYou() && triggered)
	ours := false
	if in.Mine {
		var err error
		ours, err = h.ours(id, in.ID, in.Text, h.footerLocked())
		if err != nil {
			return InboxConv{}, nil, fmt.Errorf("check sent messages: %w", err)
		}
		if keep {
			keep = !ours // Collie's own answer is already shown as sent.
		}
	}

	var text, larkText string
	if keep && !deferToBot && (c.Ext != larkBotID || triggered) {
		if request, ok := in.triggerRequest(m, c, request, triggered); ok {
			var err error
			text, err = h.requestText(m, c, in, request)
			if err != nil {
				return InboxConv{}, nil, fmt.Errorf("read conversation context: %w", err)
			}
			larkText = request
			c.setAsk(topic, func(a *ConvAsk) { a.AskMsg, a.AskAt, a.AskBy = in.ID, time.Now(), in.SenderName })
			c.Handed = in.At
			c.markRead()
		}
	}

	tx, err := store.db.Begin()
	if err != nil {
		return InboxConv{}, nil, err
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			log.Printf("ext: roll back incoming message: %v", err)
		}
	}()
	if keep {
		added, err := putInboxMsg(tx, InboxMsg{ID: in.ID, Conv: id, At: in.At, Sender: in.Sender, SenderName: in.SenderName, Mine: in.fromYou(), AtMe: in.AtMe, Text: in.Text, View: in.View})
		if err != nil {
			return InboxConv{}, nil, fmt.Errorf("save message: %w", err)
		}
		if !added {
			return InboxConv{}, nil, nil // already committed
		}
		if err := trimInboxMsgs(tx, id); err != nil {
			return InboxConv{}, nil, fmt.Errorf("trim messages: %w", err)
		}
	}
	if err := putInboxConv(tx, &c); err != nil {
		return InboxConv{}, nil, fmt.Errorf("save conversation: %w", err)
	}

	var larkReq *larkRequest
	larkAuthorized := true
	if isLarkExtension(c.Ext) {
		larkReq = newLarkRequest(c, in)
		if c.Ext == larkBotID {
			larkReq.Sender = in.Sender
			larkReq.BindingEpoch = in.BindingEpoch
			set := h.setting(larkBotID)
			larkAuthorized = h.larkBotRequestAllowed(c, in, set, h.larkBotRoute(c, set))
		} else {
			larkAuthorized = in.fromYou() || c.larkPublic()
		}
	}

	stagedThreads := map[string]*Thread{}
	ev := IngressEvent{
		Channel:        c.Ext,
		ConvID:         c.ID,
		Chat:           c.Chat,
		ChatName:       c.Name,
		ChatKind:       c.Kind,
		Topic:          topic,
		Thread:         c.threadOf(topic),
		MsgID:          in.ID,
		MsgKey:         c.ID + ":" + in.ID,
		Sender:         in.Sender,
		SenderName:     in.SenderName,
		Text:           in.Text,
		Quote:          in.Quote,
		Preview:        in.Preview,
		AtMe:           in.AtMe,
		FromYou:        in.fromYou(),
		Ours:           ours,
		Live:           in.Live,
		At:             in.At,
		InboxHref:      buildInboxHrefForEvent(c.Ext, c.Chat, topic),
		LarkReq:        larkReq,
		LarkAuthorized: larkAuthorized,
	}
	evalRes, err := sp.evalIngressInTxLocked(tx, ev, sp.now(), text != "", stagedThreads)
	if err != nil {
		return InboxConv{}, nil, fmt.Errorf("evaluate watch rules: %w", err)
	}
	if evalRes.suppressLegacy {
		text = ""
	}

	var t *Trigger
	var th *Thread
	if text != "" {
		from := in.SenderName
		if in.fromYou() {
			from = "you"
		} else if isLarkExtension(c.Ext) && from == "you" {
			from = "" // "you" in source policies means the authenticated account
		}
		t, th = sp.prepareTriggerLocked("ext:"+c.Ext, c.threadOf(topic), from, text, "ext:"+c.ID+":"+in.ID, "", in.ID)
		if t != nil {
			if isLarkExtension(c.Ext) {
				t.LarkRequest = newLarkRequest(c, in)
				if c.Ext == larkBotID {
					t.LarkRequest.Sender = in.Sender
					t.LarkRequest.BindingEpoch = in.BindingEpoch
				}
				t.LarkText = larkText
			}
			t.Alias = reqAlias
			h.prepareConvDeliveryLocked(c, topic, t, dedicated)
			if err := sp.persistTriggerLocked(tx, t, th); err != nil {
				return InboxConv{}, nil, fmt.Errorf("save message trigger: %w", err)
			}
		}
	}
	if err := persistStagedWatchThreads(tx, stagedThreads); err != nil {
		return InboxConv{}, nil, fmt.Errorf("save watch threads: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return InboxConv{}, nil, err
	}
	store.convs[id] = &c
	sp.publishTriggerLocked(t, th)
	sp.applyIngressEvalLocked(evalRes)
	return c, t, nil
}
