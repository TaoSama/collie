package collie

import (
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"time"
)

func (s *Server) leaderDecisionSay(w http.ResponseWriter, r *http.Request, entry, text, clientID string) bool {
	if entry == "" {
		return false
	}
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	e, _ := sp.entryLocked(entry)
	if e == nil || e.Tone != "leader-decision" {
		return false
	}
	if !s.humanLeaderAction(w, r) {
		return true
	}
	if clientID != "" {
		var id string
		err := sp.db.QueryRow(`SELECT id FROM entries WHERE data->>'client_id'=? AND data->'re'->>'entry'=?`, clientID, entry).Scan(&id)
		switch err {
		case nil:
			writeJSON(w, http.StatusOK, map[string]string{"entry": id})
			return true
		case sql.ErrNoRows:
		default:
			queuedWriteError(w, err)
			return true
		}
	}
	run, ok := sp.leaders.runs[e.Ref]
	if !ok || run.Decision != entry || run.State != "waiting_human" {
		leaderHTTPError(w, http.StatusConflict, "这条确认已经处理")
		return true
	}
	text = strings.TrimSpace(text)
	if !slices.Contains(e.Options, text) {
		leaderHTTPError(w, http.StatusUnprocessableEntity, "请从卡片上选择一项")
		return true
	}
	now := time.Now()
	mine := &Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: text, At: now, Re: sp.sayQuoteLocked(entry), ClientID: clientID}
	op := &leaderOp{Actor: run.ID, Request: entry, Action: "decision", State: "prepared", Target: run.ID, Text: "主聊对「" + clip(e.Text, 1000) + "」的确认：" + text}
	run.Decision, run.DecisionType, run.State = "", "", run.DecisionFrom
	run.DecisionFrom = ""
	if run.State == "" {
		run.State = "running"
	}
	switch text {
	case leaderStop:
		run.State = "stopping"
		op.Action, op.Target = "stop", ""
	case leaderExtend:
		run.Deadline = now.Add(leaderReviewWindow)
		if run.Pane == "" {
			op.State, op.Target = "confirmed", ""
		}
	}
	if err := sp.saveLeaderLocked(&run, op, mine); err != nil {
		queuedWriteError(w, err)
	} else {
		writeJSON(w, http.StatusOK, map[string]string{"entry": mine.ID})
	}
	return true
}

func (sp *Super) leaderDecisionPendingLocked(e *Entry) bool {
	run := sp.leaders.runs[e.Ref]
	return run.State == "waiting_human" && run.Decision == e.ID
}
