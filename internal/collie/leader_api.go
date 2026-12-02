package collie

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

func (s *Server) leaderRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/leader/{action}", s.leaderCLI)
	mux.Handle("POST /api/super/leader-mode", s.auth(http.HandlerFunc(s.saveLeaderSetting)))
	mux.Handle("POST /api/super/leaders/{id}/stop", s.auth(http.HandlerFunc(s.stopLeader)))
}

func (s *Server) humanLeaderAction(w http.ResponseWriter, r *http.Request) bool {
	master, d := s.identity(r)
	if master || d != nil && d.Kind == "browser" {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "请在 Collie 页面操作"})
	return false
}

func (s *Server) saveLeaderSetting(w http.ResponseWriter, r *http.Request) {
	if !s.humanLeaderAction(w, r) {
		return
	}
	var b leaderSettings
	if !decode(w, r, &b) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if b.Version != sp.leaders.settings.Version {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "Leader 模式设置已更新，请重试", "leader_mode": sp.leaders.settings})
		return
	}
	b.Version++
	data, err := json.Marshal(b)
	if err == nil {
		_, err = sp.db.Exec(`INSERT INTO kv VALUES ('experimental_leader_mode',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(data))
	}
	if err != nil {
		queuedWriteError(w, err)
		return
	}
	sp.leaders.settings = b
	sp.notifySubscribersLocked()
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) leaderSay(w http.ResponseWriter, r *http.Request, text, machine, re, clientID, primitive, body string) {
	if !s.humanLeaderAction(w, r) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	config, st := sp.leaders.settings, sp.st.Settings
	sp.mu.Unlock()
	var run leaderRun
	var resolveErr error
	if config.Enabled {
		run, resolveErr = s.resolveLeader(r.Context(), st, primitive, body, machine, text)
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()
	if clientID != "" {
		var prior string
		if err := sp.db.QueryRow(`SELECT id FROM entries WHERE data->>'client_id'=? AND thread=? ORDER BY n LIMIT 1`, clientID, mainThread).Scan(&prior); err == nil {
			writeJSON(w, http.StatusOK, map[string]string{"entry": prior})
			return
		} else if err != sql.ErrNoRows {
			queuedWriteError(w, err)
			return
		}
	}
	now := time.Now()
	mine := &Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: text, At: now, Re: sp.sayQuoteLocked(re), ClientID: clientID}
	card := &Entry{ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread, At: now}
	var err error
	switch {
	case !sp.leaders.settings.Enabled:
		card.Text, card.Tone, card.Ref = "实验性「Leader 模式」未开启。", "leader-off", mine.ID
		err = sp.saveLeaderLocked(nil, nil, mine, card)
	case config.Version != sp.leaders.settings.Version:
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Leader 模式设置已更新，请重试"})
		return
	case resolveErr != nil:
		card.Text = resolveErr.Error()
		err = sp.saveLeaderLocked(nil, nil, mine, card)
	default:
		run.ID = randomToken()[:24]
		run.RootID, run.Role, run.Deadline = run.ID, "leader", now.Add(leaderReviewWindow)
		run.Name, run.Card, run.State, run.Created = "leader-"+run.ID, card.ID, "creating", now
		card.Ref, card.Tone = run.ID, "leader"
		card.Text = run.Title
		err = sp.saveLeaderLocked(&run, &leaderOp{Actor: run.ID, Request: "launch", Action: "launch", State: "prepared"}, mine, card)
	}
	if err != nil {
		queuedWriteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"entry": mine.ID})
}

func (s *Server) stopLeader(w http.ResponseWriter, r *http.Request) {
	if !s.humanLeaderAction(w, r) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	run, ok := sp.leaders.runs[r.PathValue("id")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if run.State != "stopped" && run.State != "stopping" {
		run.State = "stopping"
		if err := sp.saveLeaderLocked(&run, &leaderOp{Actor: run.ID, Request: "stop", Action: "stop", State: "prepared"}); err != nil {
			queuedWriteError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"state": run.State})
}

type leaderView struct {
	Parent      string `json:"parent,omitempty"`
	Label       string `json:"label,omitempty"`
	Decision    string `json:"decision,omitempty"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Primitive   string `json:"primitive"`
	Alias       string `json:"alias,omitempty"`
	MachineName string `json:"machine_name"`
	Pane        string `json:"pane,omitempty"`
	State       string `json:"state"`
	Note        string `json:"note,omitempty"`
	Evidence    string `json:"evidence,omitempty"`
	Card        string `json:"card,omitempty"`
}

func (sp *Super) leaderViewsLocked() []leaderView {
	runs := make([]leaderRun, 0, len(sp.leaders.runs))
	for _, run := range sp.leaders.runs {
		runs = append(runs, run)
	}
	sort.Slice(runs, func(i, j int) bool {
		return runs[i].Created.After(runs[j].Created) || runs[i].Created.Equal(runs[j].Created) && runs[i].ID < runs[j].ID
	})
	views := make([]leaderView, 0, len(runs))
	for _, run := range runs {
		views = append(views, leaderView{
			Parent: run.Parent, Label: run.Label, Decision: run.Decision,
			ID: run.ID, Title: clip(run.Title, 300), Primitive: run.Primitive, Alias: run.Alias, MachineName: run.MachineName,
			Pane: run.Pane, State: run.State, Note: run.Note, Evidence: clip(cmp.Or(run.Report, run.Evidence), 800), Card: run.Card,
		})
	}
	return views
}

func leaderLaunchError(err error) string {
	return fmt.Sprintf("会话启动失败：%s", clip(strings.TrimSpace(err.Error()), 200))
}
