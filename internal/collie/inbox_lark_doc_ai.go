package collie

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

const (
	capLarkDocAI    = "lark_doc_ai"
	docPollInterval = 45 * time.Second
	docPushInterval = 5 * time.Second
	docPromptLimit  = 4500
)

type larkDocWatch struct {
	Target extproto.LarkDocTarget `json:"target"`
	Since  time.Time              `json:"since"`
}

type larkDocReplyRoute struct {
	Source  extproto.LarkDocSource `json:"source"`
	Watch   larkDocWatch           `json:"watch"`
	Comment string                 `json:"comment"`
	Reply   string                 `json:"reply"`
}

func (w larkDocWatch) matches(other larkDocWatch) bool {
	return w.Target == other.Target && w.Since.Equal(other.Since)
}

func (w larkDocWatch) key(account string) string {
	return larkDocChat(extproto.LarkDocSource{Account: account, Type: w.Target.Type, Token: w.Target.Token})
}

func larkDocPreview(raw string) string {
	u, err := url.Parse(larkDocURL(raw))
	if err != nil {
		return ""
	}
	value := u.Query().Get("preview_comment_id")
	if value == "" {
		fragment := u.Fragment
		if _, query, found := strings.Cut(fragment, "?"); found {
			fragment = query
		}
		if params, err := url.ParseQuery(fragment); err == nil {
			value = params.Get("preview_comment_id")
		}
	}
	if larkInboxID.MatchString(value) {
		return value
	}
	return ""
}

func (h *extHost) receiveLarkDocNotice(m extproto.Message) error {
	if err := h.store.receiveLarkDoc(m); err != nil {
		return err
	}
	if m.Doc != nil && m.Doc.Live {
		st := h.store
		st.mu.Lock()
		defer st.mu.Unlock()
		id := convID(larkxID, m.ChatID)
		if c := st.convs[id]; c != nil && c.DocAI != nil {
			if st.docWake == nil {
				st.docWake = make(map[string]string)
			}
			hint := m.Doc.Notice.CommentID
			if !larkInboxID.MatchString(hint) {
				hint = larkDocPreview(m.Doc.Source.URL)
			}
			if hint != "" || st.docWake[id] == "" {
				st.docWake[id] = hint
			}
		}
	}
	return nil
}

func (h *extHost) docAIAccount() string {
	r := h.run(larkxID)
	if r == nil || !r.man.has(capLarkDocAI) {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.proc.State != extRunning {
		return ""
	}
	return r.status.AccountID
}

func (st *extStore) docAIGranted(id string, route *larkDocReplyRoute) bool {
	c, ok := st.conv(id)
	return ok && c.DocAI != nil && c.DocAI.matches(route.Watch) && c.Doc != nil && c.Doc.Account == route.Source.Account
}

func (h *extHost) docAICurrent(id string, route *larkDocReplyRoute) bool {
	return h.store.docAIGranted(id, route) && h.docAIAccount() == route.Source.Account
}

func (h *extHost) runDocAI(ctx context.Context) {
	started := time.Now()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	type schedule struct {
		last, due time.Time
		since     time.Time
		failures  int
	}
	schedules := map[string]schedule{}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			account := h.docAIAccount()
			if account == "" || h.s == nil {
				continue
			}
			c, hint := h.store.nextDocWatch(account, now, func(c InboxConv, wake bool) (time.Time, bool) {
				s := schedules[c.ID]
				if !s.since.Equal(c.DocAI.Since) {
					return time.Time{}, wake
				}
				urgent := wake && s.failures == 0 && s.last.Add(docPushInterval).Before(now)
				return s.due, urgent
			})
			if c.DocAI == nil {
				continue
			}
			s := schedules[c.ID]
			if !s.since.Equal(c.DocAI.Since) {
				s = schedule{since: c.DocAI.Since}
			}
			result, err := h.s.callLarkDoc(ctx, c, extproto.LarkDocRequest{Action: "snapshot"})
			if err == nil {
				err = h.fileDocSnapshot(c, result, started, hint, false)
			}
			s.last = time.Now()
			if err != nil {
				s.failures = min(s.failures+1, 4)
				s.due = s.last.Add(docPollInterval * time.Duration(1<<s.failures))
				log.Printf("larkx: refresh followed document %s: %v", c.ID, err)
			} else {
				s.failures = 0
				s.due = s.last.Add(docPollInterval)
			}
			schedules[c.ID] = s
		}
	}
}

func (st *extStore) nextDocWatch(account string, now time.Time, schedule func(InboxConv, bool) (time.Time, bool)) (InboxConv, string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	var chosen InboxConv
	var chosenDue time.Time
	priority := false
	for id, c := range st.convs {
		if c.DocAI == nil || c.Doc.Account != account {
			continue
		}
		_, wake := st.docWake[id]
		due, urgent := schedule(*c, wake)
		if !urgent && due.After(now) {
			continue
		}
		if chosen.ID == "" || urgent && !priority || urgent == priority && due.Before(chosenDue) {
			chosen, chosenDue, priority = *c, due, urgent
		}
	}
	hint := st.docWake[chosen.ID]
	delete(st.docWake, chosen.ID)
	return chosen, hint
}

type docCandidate struct {
	comment                extproto.LarkDocComment
	reply                  extproto.LarkDocReply
	prompt, request, alias string
	owner                  bool
}

func (h *extHost) docCandidates(c InboxConv, result extproto.LarkDocResult, cutoff time.Time, hint string) ([]docCandidate, error) {
	_, account, _ := strings.Cut(c.Doc.Account, ":")
	word, footer := h.trigger(), h.footer()
	key := c.DocAI.key(c.Doc.Account)
	sends, err := h.store.recentOuts(c.ID, time.Now().Add(-outboxKeep))
	if err != nil {
		return nil, err
	}
	var candidates []docCandidate
	for _, comment := range result.Comments {
		if !larkInboxID.MatchString(comment.ID) {
			continue
		}
		for _, reply := range comment.Replies {
			owner := account != "" && reply.AuthorID == account
			if (!owner && !c.Anyone) || reply.At <= cutoff.Unix() ||
				!larkInboxID.MatchString(reply.ID) || docAIEcho(comment.ID, reply, sends, footer) {
				continue
			}
			request, triggered := afterTrigger(reply.Text, word)
			if !triggered {
				request = strings.TrimSpace(reply.Text)
				if !c.DocAIAll || request == "" {
					continue
				}
			}
			// Resolve a machine alias only for floors we have yet to commit.
			var known int
			if err := h.store.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM lark_doc_floors WHERE doc=? AND comment=? AND reply=?)`,
				key, comment.ID, reply.ID).Scan(&known); err != nil {
				return nil, err
			}
			if known != 0 {
				continue
			}
			var alias string
			if triggered && c.Handler == handlerAgent {
				in := incomingMsg{Chat: c.Chat, Topic: comment.ID, ChatKind: "doc", Text: reply.Text, Owner: owner}
				var aliasWord, rest string
				alias, aliasWord, rest = h.resolveConvAlias(h.manifest(larkxID), in)
				if first, _ := splitFirstWord(request); alias != "" && first == aliasWord {
					request = rest
				}
			}
			candidates = append(candidates, docCandidate{comment, reply, docPrompt(c, comment, reply, request), request, alias, owner})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.comment.ID != b.comment.ID && (a.comment.ID == hint || b.comment.ID == hint) {
			return a.comment.ID == hint
		}
		return a.reply.At < b.reply.At
	})
	return candidates, nil
}

func docPrompt(c InboxConv, comment extproto.LarkDocComment, reply extproto.LarkDocReply, request string) string {
	if request == "" {
		request = "请结合这条评论串的上下文处理。"
	}
	var history []string
	for _, floor := range comment.Replies {
		if floor.ID == reply.ID {
			break
		}
		history = append(history, fmt.Sprintf("%s · %s\n%s", clip(floor.Author, 80),
			time.Unix(floor.At, 0).Format(time.RFC3339), clip(floor.Text, 400)))
	}
	if len(history) > 8 {
		history = append([]string{history[0], "（省略较早楼层）"}, history[len(history)-7:]...)
	}
	return fmt.Sprintf("本轮请求\n%s\n\n文档及评论资料\n文档：%s（%s）\n来源：%s\n批注原文：%s\n\n触发楼层（%s）\n%s\n\n此前楼层\n%s",
		request, clip(c.Name, 160), c.DocAI.Target.Kind, docPromptURL(c.Doc.URL), clip(comment.Quote, 600),
		reply.ID, reply.Text, strings.Join(history, "\n\n"))
}

func docPromptURL(raw string) string {
	u, err := url.Parse(larkDocURL(raw))
	if err != nil {
		return ""
	}
	query := u.Query()
	query.Del("preview_comment_id")
	u.RawQuery = query.Encode()
	if strings.Contains(u.Fragment, "preview_comment_id") {
		u.Fragment, u.RawFragment = "", ""
	}
	return u.String()
}

func docAIEcho(comment string, reply extproto.LarkDocReply, sends []*OutboxItem, footer string) bool {
	for _, send := range sends {
		if route := send.DocReply; route != nil && route.Comment == comment &&
			(send.MessageID == reply.ID || strings.TrimSpace(send.Text) == strings.TrimSpace(reply.Text)) {
			return true
		}
	}
	return endsInFooter(reply.Text, footer) || endsInFooter(reply.Text, docEchoMarker)
}
