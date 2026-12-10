package collie

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"strings"
)

// kbBrowserRoutes registers the browser-facing archive routes added for the
// knowledge-base UI redo. Every route stays behind kbOnly, so while the
// experiment is off, starting or in error state they answer 409 like the
// rest of the resource surface.
func (s *Server) kbBrowserRoutes(mux *http.ServeMux) {
	api := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.auth(s.kbOnly(h))) }
	human := func(pattern string, h http.HandlerFunc) {
		mux.Handle(pattern, s.auth(s.kbOnly(func(w http.ResponseWriter, r *http.Request) {
			if !s.humanLeaderAction(w, r) {
				return
			}
			h(w, r)
		})))
	}

	human("POST /api/kb/trash", s.kbMoveToTrash)
	api("GET /api/kb/search", s.kbBrowserSearch)
	api("GET /api/kb/entries/{id}/summary", s.kbEntrySummary)
}

// kbMoveToTrash soft-deletes one archive object. The row and every materialized
// artifact stay recoverable through POST /api/kb/trash/restore.
func (s *Server) kbMoveToTrash(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ObjectID string `json:"object_id"`
	}
	if !decode(w, r, &b) {
		return
	}
	if strings.TrimSpace(b.ObjectID) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "object_id 不能为空"})
		return
	}
	if err := s.kbCorrect().moveToTrash(b.ObjectID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "没有这个档案"})
			return
		}
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// kbBrowserSearch serves the archive search box. scope=public restricts hits
// to the sanitized public index exactly like an external caller, while the
// default scope searches the internal index so private raw material stays
// reachable from the authenticated browser.
func (s *Server) kbBrowserSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	external := r.URL.Query().Get("scope") == "public"
	hits, err := s.sup.kbSearch(r.Context(), q, kind, kbSearchDefaultLimit, external)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"query":   q,
		"results": hits,
		"scope":   map[bool]string{true: "public", false: "all"}[external],
	})
}

// kbEntrySummary returns the model-generated summary materialized next to the
// object's source files. A missing summary is a normal empty response rather
// than a 404: freshly ingested objects may not have been processed yet.
func (s *Server) kbEntrySummary(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	store := &kbObjectStore{db: s.sup.db}
	obj, err := store.get(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	summary := ""
	if b, err := s.sup.kb.store.readText(summaryPathFor(obj)); err == nil {
		summary = string(b)
	} else if !errors.Is(err, os.ErrNotExist) {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"object_id": id,
		"summary":   summary,
	})
}
