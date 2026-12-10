package collie

import (
	"net/http"
	"strings"
)

// Manual topic close endpoints. The close itself and its undo are committed
// synchronously, so the browser's five-second undo is a real persisted
// rollback rather than a front-end-only state flip.

func (s *Server) superTopicClose(w http.ResponseWriter, r *http.Request) {
	name, ok := topicNameFromBody(w, r)
	if !ok {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	err := sp.closeTopicLocked(name)
	if err == nil {
		sp.notifySubscribersLocked()
	}
	sp.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) superTopicReopen(w http.ResponseWriter, r *http.Request) {
	name, ok := topicNameFromBody(w, r)
	if !ok {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	changed, err := sp.reopenTopicLocked(name)
	if err == nil && changed {
		sp.notifySubscribersLocked()
	}
	sp.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "changed": changed})
}

func (s *Server) superTopicUndoClose(w http.ResponseWriter, r *http.Request) {
	name, ok := topicNameFromBody(w, r)
	if !ok {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	changed, err := sp.undoCloseTopicLocked(name)
	if err == nil && changed {
		sp.notifySubscribersLocked()
	}
	sp.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "changed": changed})
}

func topicNameFromBody(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &body) {
		return "", false
	}
	name := cleanTopic(strings.TrimSpace(body.Name))
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "name is required"})
		return "", false
	}
	return name, true
}
