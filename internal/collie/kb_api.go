package collie

import (
	"net/http"
	"strings"
)

// kbRoutes registers the knowledge-base experiment endpoints. The settings
// endpoint deliberately stays outside kbOnly, otherwise the experiment could
// never be switched back on; every resource endpoint is gated.
func (s *Server) kbRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/super/kb/settings", s.auth(http.HandlerFunc(s.saveKBSettings)))
	mux.Handle("GET /api/super/kb/settings", s.auth(http.HandlerFunc(s.getKBSettings)))
	mux.Handle("GET /api/super/kb/rules", s.auth(http.HandlerFunc(s.getKBRules)))
	mux.Handle("POST /api/super/kb/rules", s.auth(http.HandlerFunc(s.putKBRules)))

	api := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.auth(s.kbOnly(h))) }
	api("GET /api/kb/overview", s.kbOverview)
	api("GET /api/kb/entries", s.kbEntries)
	api("GET /api/kb/entries/{id}", s.kbEntryDetail)
	s.kbAgentRoutes(mux)
	s.kbCorrectRoutes(mux)
}

const kbOffText = "知识库未开启：在「自动化 → 设置 → 实验性功能」里打开它"

// kbOnly answers 409 while the experiment is off or still starting, so no
// archive content is ever reachable through a closed switch.
func (s *Server) kbOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.sup.kbOn() {
			writeJSON(w, http.StatusConflict, map[string]string{"error": kbOffText})
			return
		}
		h(w, r)
	}
}

func (s *Server) getKBSettings(w http.ResponseWriter, _ *http.Request) {
	sp := s.sup
	sp.mu.Lock()
	settings := sp.kb.settings
	sp.mu.Unlock()
	_, status, lastErr, rev := sp.kbStateView()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": settings, "status": status, "status_error": lastErr, "rev": rev,
	})
}

func (s *Server) saveKBSettings(w http.ResponseWriter, r *http.Request) {
	if !s.humanLeaderAction(w, r) {
		return
	}
	var in kbSettings
	if !decode(w, r, &in) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	if sp.kb == nil {
		sp.mu.Unlock()
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "知识库尚未就绪"})
		return
	}
	current := sp.kb.settings
	if in.Version != current.Version {
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": "知识库设置已更新，请重试", "kb_settings": current})
		return
	}
	next := in
	next.Version = current.Version + 1
	if err := kbPutKV(sp.db, kbSettingsKey, next); err != nil {
		sp.mu.Unlock()
		queuedWriteError(w, err)
		return
	}
	sp.kb.settings = next
	turningOn := next.Enabled && !current.Enabled
	turningOff := !next.Enabled && current.Enabled
	kb := sp.kb
	sp.mu.Unlock()

	if turningOn {
		kb.start()
		go sp.refreshKBRouterFiles()
	} else if turningOff {
		kb.stop()
		go sp.refreshKBRouterFiles()
	}

	s.getKBSettings(w, r)
}

func (sp *Super) refreshKBRouterFiles() {
	// With no router machine known yet, writeRouterFiles would only run an
	// ensureMemory writer that races a test home's teardown; the manuals are
	// regenerated on the next handover once a router target exists.
	sp.mu.Lock()
	machine := sp.routerOnLocked()
	sp.mu.Unlock()
	if machine == "" {
		return
	}
	if err := sp.writeRouterFiles(); err != nil {
		// Router manuals are regenerated on the next handover; record only.
		_ = err
	}
}

func (s *Server) getKBRules(w http.ResponseWriter, _ *http.Request) {
	sp := s.sup
	sp.mu.Lock()
	rules := sp.kb.rules
	sp.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"kb_rules": rules})
}

func (s *Server) putKBRules(w http.ResponseWriter, r *http.Request) {
	if !s.humanLeaderAction(w, r) {
		return
	}
	var body struct {
		Version int64   `json:"version"`
		Rules   kbRules `json:"kb_rules"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := validateKBRules(body.Rules); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}
	sp := s.sup
	sp.mu.Lock()
	if sp.kb == nil {
		sp.mu.Unlock()
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "知识库尚未就绪"})
		return
	}
	if body.Version != sp.kb.rules.Version {
		current := sp.kb.rules
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": "知识库规则已更新，请重试", "kb_rules": current})
		return
	}
	next := body.Rules
	next.Version = sp.kb.rules.Version + 1
	if err := kbPutKV(sp.db, kbRulesKey, next); err != nil {
		sp.mu.Unlock()
		queuedWriteError(w, err)
		return
	}
	sp.kb.rules = next
	sp.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"kb_rules": next})
}

// kbOverview is the quiet header-line data: counts and last run status.
func (s *Server) kbOverview(w http.ResponseWriter, _ *http.Request) {
	store := &kbObjectStore{db: s.sup.db}
	all, _ := store.list(nil, 200)
	_, status, lastErr, rev := s.sup.kbStateView()
	projects, topics, fading := 0, 0, 0
	for _, o := range all {
		switch o.Kind {
		case kbKindProject:
			projects++
		case kbKindTopic:
			topics++
		}
		if o.Status == kbObjectFading {
			fading++
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"status": status, "status_error": lastErr, "rev": rev,
		"projects": projects, "topics": topics, "fading": fading, "last_run_at": nil,
	})
}

// kbEntries is the browser archive list with optional kind/tag filters.
func (s *Server) kbEntries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var kinds []string
	if k := q.Get("kind"); k != "" {
		kinds = []string{k}
	}
	objs, err := (&kbObjectStore{db: s.sup.db}).list(kinds, kbSearchDefaultLimit)
	if err != nil {
		fail(w, err)
		return
	}
	if tag := q.Get("q"); tag != "" {
		needle := strings.ToLower(tag)
		filtered := objs[:0]
		for _, o := range objs {
			if strings.Contains(strings.ToLower(o.Title), needle) {
				filtered = append(filtered, o)
			}
		}
		objs = filtered
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"entries": objs})
}

func (s *Server) kbEntryDetail(w http.ResponseWriter, r *http.Request) {
	store := &kbObjectStore{db: s.sup.db}
	obj, err := store.get(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	prov, _ := store.provenance(obj.ID)
	links, _ := (&kbCorrect{db: s.sup.db}).links(obj.ID, "")
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"entry": obj, "provenance": prov, "links": links})
}
