package collie

import (
	"encoding/json"
	"log"
	"slices"
	"strings"
)

// kbMentionAllMarkers are the rendered @all mention markers the chat
// adapters preserve in message text. The extension protocol only exposes a
// conflated AtMe flag, so message content is the available source of truth
// for distinguishing an @all broadcast from a direct @-mention.
var kbMentionAllMarkers = []string{"@所有人", "@all", "@channel", "@everyone"}

func kbDetectMentionAll(text string) bool {
	lower := strings.ToLower(text)
	for _, marker := range kbMentionAllMarkers {
		if strings.Contains(lower, strings.ToLower(marker)) {
			return true
		}
	}
	return false
}

// kbNearMine scans the already-committed inbox window for the conversation:
// if one of the most recent messages (the mine-rule context size) was sent
// by the human, an incoming non-own message sits inside the mine context.
func (sp *Super) kbNearMine(convID string, contextWindow int) bool {
	if contextWindow <= 0 || convID == "" {
		return false
	}
	rows, err := sp.db.Query(`SELECT data FROM ext_msgs WHERE conv=? ORDER BY at DESC LIMIT ?`, convID, contextWindow)
	if err != nil {
		log.Printf("knowledge-base: near-mine window: %v", err)
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return false
		}
		var msg InboxMsg
		if err := json.Unmarshal([]byte(raw), &msg); err != nil {
			continue
		}
		if msg.Mine {
			return true
		}
	}
	return false
}

// kbEnqueueFromIngress maps a normalized extension event into the KB pipeline.
// It is called only after the origin event has committed and its locks
// released, and it never surfaces an error to the originating flow.
func (sp *Super) kbEnqueueFromIngress(ev IngressEvent) {
	if !sp.kbOn() {
		return
	}
	kind := ev.ChatKind
	if ev.BotDedicated || slices.Contains(ev.ChatTags, "bot") {
		kind = "bot"
	}
	rules := sp.kb.currentRules()
	contextWindow := rules.ChatRules[kbRuleMine].Context
	kbEv := kbEvent{
		Source:    "ext:" + ev.Channel,
		Ref:       ev.ConvID,
		MsgID:     ev.MsgID,
		Sender:    ev.SenderName,
		Mine:      ev.FromYou,
		Muted:     ev.ChatMuted,
		Collapsed: ev.ChatFolded,
		ChatKind:  kind,
		Mentioned: ev.AtMe,
		// Real mention-type fact derived from the rendered message content:
		// include_all=false can now actually exclude an @all broadcast.
		MentionAll: kbDetectMentionAll(ev.Text),
		// Real sliding-window fact over the committed inbox messages.
		NearMine: !ev.FromYou && sp.kbNearMine(ev.ConvID, contextWindow),
		Text:     ev.Text,
	}
	if err := sp.kb.ingest.enqueue(kbEv); err != nil {
		log.Printf("knowledge-base: enqueue: %v", err)
	}
}
