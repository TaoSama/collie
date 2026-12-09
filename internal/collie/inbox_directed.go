package collie

import (
	"strings"
	"unicode"

	"github.com/TaoSama/collie/internal/extproto"
)

const (
	defaultOtherTrigger = "/aiq"
	mentionTargetSelf   = "self"
	mentionTargetOther  = "other"
	mentionTargetAll    = "all"
	mentionPartPerson   = "person"
)

func (h *extHost) triggerSettings() Settings {
	h.sp.mu.Lock()
	defer h.sp.mu.Unlock()
	return h.sp.st.Settings
}

func (s Settings) triggerWords() (main, other string) {
	main = triggerWord(s.ExtTrigger)
	return main, otherTriggerWord(s.ExtOtherTrigger, main)
}

// otherTriggerWord returns "" for an unsafe configured value. In particular,
// another hub running the main trigger must not consume the directed prefix.
func otherTriggerWord(raw, main string) string {
	word := strings.TrimSpace(raw)
	if word == "" {
		word = defaultOtherTrigger
	}
	if triggerWord(word) != word {
		return ""
	}
	if _, swallowed := afterTrigger(word, triggerWord(main)); swallowed {
		return ""
	}
	return word
}

// requestWithSettings applies directed Feishu triggers without changing the
// legacy path for other extensions or for the switch being off.
func (in incomingMsg) requestWithSettings(ext string, set Settings) (string, bool) {
	main, other := set.triggerWords()
	if ext != larkxID || !set.ExtOtherTriggerEnabled {
		return in.addressedRequest(ext, main)
	}
	if in.fromYou() {
		request, triggered := in.addressedRequest(ext, main)
		if triggered && mentionAfterTrigger(in.Text, in.Mentions, main, mentionTargetOther) {
			return "", false
		}
		return request, triggered
	}
	if in.ChatKind != chatGroup {
		if other == "" {
			return "", false
		}
		return afterTrigger(in.Text, other)
	}
	return directedMentionRequest(in.Text, in.Mentions, main, other)
}

// directedMentionRequest accepts @me+trigger and trigger+@me in either order.
// The two parts may touch or be separated by whitespace and either colon.
func directedMentionRequest(text string, mentions []extproto.MessageMention, main, other string) (string, bool) {
	for _, mention := range mentions {
		if mention.Target != mentionTargetSelf {
			continue
		}
		before, after, ok := textAroundMention(text, mention)
		if !ok {
			continue
		}
		for _, word := range []string{main, other} {
			if word == "" {
				continue
			}
			if onlyDirectedSeparators(before) {
				if request, triggered := afterTrigger(strings.TrimLeftFunc(after, isTriggerSeparator), word); triggered {
					return request, true
				}
			}
			if triggerBeforeMention(before, word) {
				return strings.TrimSpace(strings.TrimLeftFunc(after, isTriggerSeparator)), true
			}
		}
	}
	return "", false
}

// mentionAfterTrigger reports a real, immediately following mention. A mention
// later in the sentence must not change the sender's own request routing.
func mentionAfterTrigger(text string, mentions []extproto.MessageMention, word, target string) bool {
	for _, mention := range mentions {
		if mention.Target != target {
			continue
		}
		before, _, ok := textAroundMention(text, mention)
		if ok && triggerBeforeMention(before, word) {
			return true
		}
	}
	return false
}

func textAroundMention(text string, mention extproto.MessageMention) (before, after string, ok bool) {
	runes := []rune(text)
	if mention.Start < 0 || mention.End <= mention.Start || mention.End > len(runes) {
		return "", "", false
	}
	return string(runes[:mention.Start]), string(runes[mention.End:]), true
}

func triggerBeforeMention(before, word string) bool {
	before = strings.TrimLeftFunc(before, unicode.IsSpace)
	if len(before) < len(word) || !strings.EqualFold(before[:len(word)], word) {
		return false
	}
	return onlyDirectedSeparators(before[len(word):])
}

func onlyDirectedSeparators(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return !isTriggerSeparator(r) })
}

func isTriggerSeparator(r rune) bool {
	return unicode.IsSpace(r) || r == ':' || r == '：'
}

// docReplyMentions carries the document's structured parts into the same
// matcher. A mismatched snapshot is treated as having no usable positions.
func docReplyMentions(reply extproto.LarkDocReply) []extproto.MessageMention {
	if len(reply.Parts) == 0 {
		return nil
	}
	var text strings.Builder
	var mentions []extproto.MessageMention
	pos := 0
	for _, part := range reply.Parts {
		text.WriteString(part.Text)
		length := len([]rune(part.Text))
		target := ""
		switch part.Mention {
		case mentionTargetSelf:
			target = mentionTargetSelf
		case mentionPartPerson:
			target = mentionTargetOther
		case mentionTargetAll:
			target = mentionTargetAll
		}
		if target != "" && length > 0 {
			mentions = append(mentions, extproto.MessageMention{Target: target, Start: pos, End: pos + length})
		}
		pos += length
	}
	if text.String() != reply.Text {
		return nil
	}
	return mentions
}
