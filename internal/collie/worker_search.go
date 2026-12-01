package collie

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// WorkerSearchHit points to an open pane or a remembered transcript. Only
// snippets for this query go over the wire.
type WorkerSearchHit struct {
	Name      string    `json:"name"`
	Title     string    `json:"title"`
	Snippet   string    `json:"snippet"`
	At        time.Time `json:"at"`
	PaneID    string    `json:"pane_id,omitempty"`
	Session   string    `json:"session,omitempty"`
	HistoryID string    `json:"history_id,omitempty"`
}

type workerSessionKey struct{ machine, kind, session string }

func (w *Worker) searchableTask() bool {
	return w.Conv == "" && (w.Thread == mainThread || w.Thread == "")
}

func (s *Server) searchWorkerTasks(q string) []WorkerSearchHit {
	s.sup.mu.Lock()
	var candidates []Worker
	for _, worker := range s.sup.st.Workers {
		if worker.searchableTask() {
			candidates = append(candidates, *worker)
		}
	}
	s.sup.mu.Unlock()

	history.Lock()
	s.loadHistory()
	ended := append([]*Ended(nil), history.list...)
	history.Unlock()
	bySession := make(map[workerSessionKey]*Ended, len(ended))
	for _, h := range s.withoutArchived(ended) {
		if h.Session != "" && !h.isRouter() {
			bySession[workerSessionKey{h.Machine, kinds[h.Kind], h.Session}] = h
		}
	}

	var terms [][]rune
	for _, term := range strings.Fields(q) {
		terms = append(terms, toLowerRunes(term))
	}
	hits := make([]WorkerSearchHit, 0)
	for _, w := range candidates {
		hit := WorkerSearchHit{Name: w.Name, Title: w.Name, At: w.CreatedAt, Session: w.Session}
		switch {
		case w.Ended:
			h := bySession[workerSessionKey{w.Machine, kinds[w.Kind], w.Session}]
			if h == nil || h.Ended.Before(w.CreatedAt) {
				continue
			}
			hit.Title, hit.HistoryID = cmp.Or(h.Title, w.Name), h.ID
		case w.PaneID != "":
			hit.Title, hit.PaneID = cmp.Or(workerSearchTitle(w), w.Name), w.PaneID
		default:
			continue
		}
		brief := oneLine(w.Task)
		if hit.Title != w.Name {
			brief = strings.Join([]string{w.Name, brief}, " · ")
		}
		snippet, matched := matchTermsSnippet(brief, terms)
		if !matched {
			snippet, matched = matchTermsSnippet(hit.Title+" "+brief, terms)
			if matched && brief != "" {
				// The title is already shown above the snippet.
				snippet = clip(brief, searchSnippetRunes)
			}
		}
		if matched {
			hit.Snippet = snippet
			hits = append(hits, hit)
		}
	}
	slices.SortFunc(hits, func(a, b WorkerSearchHit) int {
		if order := b.At.Compare(a.At); order != 0 {
			return order
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return hits[:min(len(hits), maxSearchLimit)]
}

// Reuse titles seen by the pane list without asking all machines to refresh
// for every keystroke.
func workerSearchTitle(w Worker) string {
	pane, machine := split(w.PaneID)
	titles.Lock()
	defer titles.Unlock()
	if cache := titles.by[machine]; cache != nil {
		session := cache.m[pane]
		if w.Session == "" || session.Session == "" || w.Session == session.Session {
			return session.Title
		}
	}
	return ""
}
