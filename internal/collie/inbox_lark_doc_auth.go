package collie

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

const larkDocAuthPath = "/api/inbox/lark-doc-auth"

func (s *Server) larkDocOAuthHost(host string) bool {
	for _, raw := range s.publicURLs {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, host) && u.User == nil {
			return true
		}
	}
	return false
}

func (s *Server) inboxLarkDocAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	query := r.URL.Query()
	state, code := query.Get("state"), query.Get("code")
	if !larkInboxID.MatchString(state) || len(code) > 2048 || !s.larkDocOAuthHost(r.Host) {
		docError(w, http.StatusBadRequest, "飞书授权回调无效", "")
		return
	}
	run := s.ext.run(larkxID)
	if run == nil || !run.running() || !run.man.has(capLarkDoc) {
		docError(w, http.StatusServiceUnavailable, "飞书扩展暂不可用", "")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	var result extproto.LarkDocResult
	err := run.call(ctx, extproto.MInboxLarkDoc, extproto.LarkDocRequest{Action: "oauth_callback", Ref: state, Text: code}, &result)
	if err != nil {
		s.writeLarkDocFailure(w, "authorize", err)
		return
	}
	c, ok := s.ext.store.conv(convID(larkxID, result.Chat))
	if !ok || !s.ext.showLarkDoc(c) {
		http.Redirect(w, r, "/#/auto", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/#/inbox/larkx/"+url.QueryEscape(c.Chat), http.StatusSeeOther)
}
