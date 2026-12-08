package collie

import (
	"context"
	"database/sql"
	"errors"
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
		id := convID(larkxID, m.ChatID)
		c := st.convs[id]
		var docConv InboxConv
		hasConv := c != nil
		if hasConv {
			docConv = *c
		}
		if c != nil && c.DocAI != nil {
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
		st.mu.Unlock()

		// Evaluate live document comment notices through the unified ingress funnel.
		if h.sp != nil && m.ID != "" {
			at := parseAt(m.At)
			if at.IsZero() {
				at = time.Now()
			}
			chatName := m.Chat
			if chatName == "" && hasConv {
				chatName = docConv.Name
			}
			fromYou := m.Owner != nil && *m.Owner
			var larkReq *larkRequest
			if hasConv {
				larkReq = newLarkRequest(docConv, incomingMsg{Sender: m.Sender, Owner: fromYou})
			} else {
				actor := larkUnknown
				if fromYou {
					actor = larkOwner
				} else if m.Sender != "" {
					actor = larkMember
				}
				larkReq = &larkRequest{Actor: actor}
			}
			ev := IngressEvent{
				Channel:        larkxID,
				ConvID:         id,
				Chat:           m.ChatID,
				ChatName:       chatName,
				ChatKind:       "doc",
				Topic:          m.Doc.Notice.CommentID,
				Thread:         extThreadPrefix + id,
				MsgID:          m.ID,
				MsgKey:         id + ":" + m.ID,
				Sender:         m.Sender,
				SenderName:     m.SenderName,
				Text:           m.Text,
				Quote:          m.Quote,
				Preview:        m.Preview,
				AtMe:           m.AtMe,
				FromYou:        fromYou,
				Live:           true,
				At:             at,
				InboxHref:      buildInboxHrefForEvent(larkxID, m.ChatID, ""),
				LarkReq:        larkReq,
				LarkAuthorized: fromYou || (hasConv && docConv.larkPublic()),
			}
			h.sp.mu.Lock()
			tx, err := h.sp.db.Begin()
			if err != nil {
				log.Printf("lark doc watch: begin tx for %s: %v", ev.MsgKey, err)
			} else {
				staged := map[string]*Thread{}
				evalRes, evalErr := h.sp.evalIngressInTxLocked(tx, ev, h.sp.now(), false, staged)
				if evalErr == nil {
					evalErr = persistStagedWatchThreads(tx, staged)
				}
				if evalErr != nil {
					log.Printf("lark doc watch: evaluate %s: %v", ev.MsgKey, evalErr)
					if rerr := tx.Rollback(); rerr != nil && !errors.Is(rerr, sql.ErrTxDone) {
						log.Printf("lark doc watch: rollback %s: %v", ev.MsgKey, rerr)
					}
				} else if cerr := tx.Commit(); cerr != nil {
					log.Printf("lark doc watch: commit %s: %v", ev.MsgKey, cerr)
				} else {
					h.sp.applyIngressEvalLocked(evalRes)
				}
			}
			h.sp.mu.Unlock()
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

func (h *extHost) docCandidates(c InboxConv, result extproto.LarkDocResult, unseen map[docFloorKey]struct{}, cutoff time.Time, hint string) ([]docCandidate, error) {
	_, account, _ := strings.Cut(c.Doc.Account, ":")
	word, footer := h.trigger(), h.footer()
	sends, err := h.store.recentOuts(c.ID, time.Now().Add(-outboxKeep))
	if err != nil {
		return nil, err
	}
	var candidates []docCandidate
	for _, comment := range result.Comments {
		for _, reply := range comment.Replies {
			if _, fresh := unseen[docFloorKey{comment.ID, reply.ID}]; !fresh {
				continue
			}
			owner := account != "" && reply.AuthorID == account
			if (!owner && !c.Anyone) || reply.At <= cutoff.Unix() || docAIEcho(comment.ID, reply, sends, footer) {
				continue
			}
			request, triggered := afterTrigger(reply.Text, word)
			if !triggered {
				request = strings.TrimSpace(reply.Text)
				if !c.DocAIAll || request == "" {
					continue
				}
			}
			var alias string
			if triggered && c.Handler == handlerAgent && (owner || c.AllowDangerous && reply.AuthorID != "") {
				in := incomingMsg{Chat: c.Chat, ChatKind: "doc", Text: reply.Text, Owner: owner}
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
			time.Unix(floor.At, 0).Format(time.RFC3339), floor.Text))
	}
	return fmt.Sprintf("本轮评论串：%s\n本轮请求\n%s\n\n文档及评论资料\n文档：%s（%s）\n来源：%s\n批注原文：%s\n\n触发楼层（%s）\n%s\n\n此前楼层\n%s",
		comment.ID, request, clip(c.Name, 160), c.DocAI.Target.Kind, docPromptURL(c.Doc.URL), comment.Quote,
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
