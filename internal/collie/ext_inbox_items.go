package collie

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

const capInboxItems = "inbox_items"

type inboxItemChannel struct {
	Label    string          `json:"label"`
	IconURL  string          `json:"icon_url,omitempty"`
	On       bool            `json:"on"`
	Settings map[string]any  `json:"settings,omitempty"`
	View     json.RawMessage `json:"view,omitempty"`
	Error    string          `json:"error,omitempty"`
}

func (h *extHost) inboxItemChannels(ctx context.Context) map[string]inboxItemChannel {
	h.mu.Lock()
	channels := make(map[string]inboxItemChannel)
	for id, m := range h.cat {
		if m.has(capInboxItems) {
			set := h.settingLocked(id)
			channels[id] = inboxItemChannel{Label: extLabel(m), IconURL: m.IconURL, On: set.Enabled, Settings: set.Config}
		}
	}
	h.mu.Unlock()
	for id, ch := range channels {
		if !ch.On {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, time.Second)
		out, err := h.Call(callCtx, id, extproto.MInboxItems, nil)
		cancel()
		if err != nil {
			ch.Error = "正在连接扩展"
		} else {
			ch.View = out
		}
		channels[id] = ch
	}
	return channels
}

func (s *Server) inboxItemChannel(w http.ResponseWriter, r *http.Request) {
	id, op := r.PathValue("ext"), r.PathValue("op")
	h := s.ext
	m, set := h.manifest(id), h.setting(id)
	if m == nil || !m.has(capInboxItems) || !set.Enabled {
		writeJSON(w, 404, map[string]string{"error": "请先在接入开启这个扩展"})
		return
	}
	var method string
	wait := 35 * time.Second
	switch op {
	case "sync":
		method, wait = extproto.MInboxItemsSync, 125*time.Second
	case "import-issue":
		if id != managedGitHubID || !m.has(extproto.CapGitHubIssueImport) {
			writeJSON(w, 404, map[string]string{"error": "这个扩展不支持导入 GitHub Issue"})
			return
		}
		method = extproto.MGitHubIssueImport
	case "detail":
		method = extproto.MInboxItemsDetail
	case "mark":
		method = extproto.MInboxItemsMark
	case "comment":
		if set.NoWrites {
			writeJSON(w, 403, map[string]string{"error": "这个扩展的写入已在接入关闭"})
			return
		}
		method = extproto.MInboxItemsComment
	default:
		writeJSON(w, 404, map[string]string{"error": "没有这个收件箱操作"})
		return
	}
	var params json.RawMessage
	if !decode(w, r, &params) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	out, err := h.Call(ctx, id, method, params)
	if err != nil {
		status := http.StatusBadGateway
		if extproto.IsCode(err, extproto.ErrInvalidParams) {
			status = http.StatusBadRequest
		}
		if op == "comment" && inboxCommentUncertain(err) {
			writeJSON(w, status, map[string]string{"code": extproto.ErrUncertain, "error": "评论结果不明，请先到 GitHub 核对是否已发布。"})
			return
		}
		var rpcErr *extproto.Error
		if errors.As(err, &rpcErr) {
			writeJSON(w, status, map[string]string{"code": rpcErr.Code, "error": rpcErr.Message})
		} else {
			writeJSON(w, status, map[string]string{"error": err.Error()})
		}
		return
	}
	writeJSON(w, 200, out)
}

// A lost reply can leave a comment posted even though the request failed.
func inboxCommentUncertain(err error) bool {
	return extproto.IsCode(err, extproto.ErrUncertain) ||
		extproto.IsCode(err, extproto.ErrTimeout) ||
		extproto.IsCode(err, extproto.ErrClosed)
}
