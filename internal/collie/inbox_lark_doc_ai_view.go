package collie

import (
	"encoding/json"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

type docAIStatus struct {
	Reply     string `json:"reply"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
	Text      string `json:"text,omitempty"`
	MessageID string `json:"message_id,omitempty"`
}

type docAIView struct {
	Workers        map[string]string        `json:"workers,omitempty"`
	All            bool                     `json:"all"`
	Anyone         bool                     `json:"anyone"`
	AllowDangerous bool                     `json:"allow_dangerous"`
	Handler        string                   `json:"handler"`
	Available      bool                     `json:"available"`
	Enabled        bool                     `json:"enabled"`
	Trigger        string                   `json:"trigger"`
	Threads        map[string][]docAIStatus `json:"threads,omitempty"`
}

func (h *extHost) docAIView(c InboxConv, supported bool) (docAIView, error) {
	view := docAIView{Enabled: c.DocAI != nil, Trigger: h.trigger(), All: c.DocAIAll, Anyone: c.Anyone,
		AllowDangerous: c.AllowDangerous, Handler: docAIHandler(c)}
	view.Available = view.Enabled || supported && c.Doc != nil && h.docAIAccount() == c.Doc.Account
	view.Workers = map[string]string{}
	if c.DocAI != nil && c.Handler == handlerAgent {
		h.sp.mu.Lock()
		for id, ask := range c.Topics {
			if worker := h.sp.st.Workers[ask.Worker]; worker != nil && !worker.Ended {
				view.Workers[id] = worker.Name
			}
		}
		h.sp.mu.Unlock()
	}
	view.Threads = map[string][]docAIStatus{}
	rows, err := h.store.db.Query(`SELECT json_extract(t.data,'$.ref'), json_extract(t.data,'$.status'),
		json_extract(t.data,'$.lark_request.doc.comment'), COALESCE(o.data,'')
		FROM triggers t LEFT JOIN ext_outbox o ON o.ref='doc-' || t.id
		WHERE t.at>=? AND t.source=? AND instr(t.thread,?)=1 AND json_type(t.data,'$.lark_request.doc')='object'
		ORDER BY t.n`, time.Now().Add(-outboxKeep).Unix(), larkSource, c.thread()+extTopicSep)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	for rows.Next() {
		var status docAIStatus
		var comment, triggerStatus, raw string
		if err := rows.Scan(&status.Reply, &triggerStatus, &comment, &raw); err != nil {
			return view, err
		}
		switch {
		case raw != "":
			var o OutboxItem
			if err := json.Unmarshal([]byte(raw), &o); err != nil {
				return view, err
			}
			status.State, status.Reason, status.Text, status.MessageID = o.State, o.Reason, o.Text, o.MessageID
		case triggerStatus == "ignored":
			status.State, status.Reason = extproto.DeliveryFailed, "来源策略或文档授权已停止处理"
		case triggerStatus == "failed":
			status.State, status.Reason = extproto.DeliveryFailed, "未能处理，请在 Collie 查看任务"
		default:
			status.State = "working"
		}
		view.Threads[comment] = append(view.Threads[comment], status)
	}
	return view, rows.Err()
}
