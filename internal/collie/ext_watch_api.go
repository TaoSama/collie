package collie

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

const watchPaneHeader = "X-Collie-Pane"

// watchCaller resolves the trusted watch/trigger-rule authority for a request.
// Allowed callers:
//   - Hub master token (local CLI / hub operator / hub-hosted Router), except
//     when X-Collie-Pane identifies a worker pane or an external turn.
//   - Paired browser device (owner UI).
//   - Paired machine ONLY when X-Collie-Pane resolves to the live Router pane
//     on the Router's assigned machine and the Router is NOT handling an
//     external/restricted turn.
func (s *Server) watchCaller(r *http.Request) (owner string, status int) {
	master, d := s.identity(r)
	pane := strings.TrimSpace(r.Header.Get(watchPaneHeader))
	if master {
		if pane != "" && s.sup != nil {
			who, external, worker := s.classifyPaneCaller(r, pane, true)
			if worker || external {
				return "", http.StatusForbidden
			}
			if who == routerName {
				return routerName, http.StatusOK
			}
		}
		return "hub", http.StatusOK
	}
	if d == nil {
		return "", http.StatusUnauthorized
	}
	if d.Kind == "browser" {
		return "browser:" + d.ID, http.StatusOK
	}
	if d.Kind == "machine" && pane != "" && s.sup != nil && d.ID == s.sup.routerOn() {
		who, external, worker := s.classifyPaneCaller(r, pane, true)
		if who == routerName && !worker && !external {
			return routerName, http.StatusOK
		}
	}
	return "", http.StatusForbidden
}

func (s *Server) authorizeWatch(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, status := s.watchCaller(r)
	if status == http.StatusOK {
		return owner, true
	}
	if status == http.StatusUnauthorized {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
	} else {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden: watch access requires hub, browser, or router authority"})
	}
	return "", false
}

func (s *Server) superWatchRoutes(api func(string, http.HandlerFunc)) {
	api("GET /api/super/watches", s.superWatches)
	api("POST /api/super/watches", s.superAddWatch)
	api("POST /api/super/watches/{id}", s.superUpdateWatch)
	api("POST /api/super/watches/{id}/delete", s.superDeleteWatch)
	api("GET /api/super/watches/{id}/hits", s.superWatchHits)
}

func (s *Server) superWatches(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeWatch(w, r); !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	includeAll := q.Get("all") == "1" || q.Get("all") == "true"
	win := normalizeStatsWindow(q.Get("window"))
	watches := s.sup.listWatches(includeAll, strings.TrimSpace(q.Get("channel")), strings.TrimSpace(q.Get("kind")))
	ids := make([]string, 0, len(watches))
	for _, rw := range watches {
		ids = append(ids, rw.ID)
	}
	perRule, total, err := s.sup.watchStatsByWindow(ids, win)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"watches":     watches,
		"wake_timers": []*Timer{},
		"window":      win,
		"stats":       perRule,
		"total_stats": total,
	})
}

func (s *Server) superAddWatch(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.authorizeWatch(w, r)
	if !ok {
		return
	}
	var body WatchCreateSpec
	if !decode(w, r, &body) {
		return
	}
	body.Owner = owner
	rule, err := s.sup.addWatch(body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"watch": rule})
}

func (s *Server) superUpdateWatch(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeWatch(w, r); !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "watch id is required"})
		return
	}
	var body WatchUpdateSpec
	if !decode(w, r, &body) {
		return
	}
	rule, err := s.sup.updateWatch(id, body)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, sql.ErrNoRows) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"watch": rule})
}

func (s *Server) superDeleteWatch(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeWatch(w, r); !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "watch id is required"})
		return
	}
	deleted, err := s.sup.deleteWatch(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if !deleted {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "找不到这条规则"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) superWatchHits(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeWatch(w, r); !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "watch id is required"})
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	hits, err := s.sup.listWatchHits(id, q.Get("verdict"), limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rule_id": id, "hits": hits})
}
