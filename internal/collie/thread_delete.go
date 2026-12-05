package collie

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

const threadDeletePath = "/api/super/threads/delete"

type threadDeleteRequest struct {
	IDs []string `json:"ids"`
}

type threadDeleteResult struct {
	Deleted []string `json:"deleted"`
	Missing []string `json:"missing"`
}

var errThreadInUse = errors.New("thread is in use")

func (s *Server) superDeleteThreads(w http.ResponseWriter, r *http.Request) {
	var body threadDeleteRequest
	if !decode(w, r, &body) {
		return
	}
	ids := make([]string, 0, len(body.IDs))
	seen := map[string]bool{}
	if len(body.IDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "at least one thread ID is required"})
		return
	}
	for _, id := range body.IDs {
		if id == "" || strings.TrimSpace(id) != id || id == mainThread {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("cannot delete thread %q", id)})
			return
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}

	result, err := s.sup.deleteThreads(ids)
	switch {
	case errors.Is(err, errThreadInUse):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case err != nil:
		log.Printf("delete event threads: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete event threads"})
	default:
		writeJSON(w, http.StatusOK, result)
	}
}

func (sp *Super) deleteThreads(ids []string) (threadDeleteResult, error) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	result := threadDeleteResult{Deleted: []string{}, Missing: []string{}}
	if err := sp.flushLocked(); err != nil {
		return result, err
	}
	var store *extStore
	if sp.s != nil && sp.s.ext != nil {
		store = sp.s.ext.store
		store.mu.Lock()
		defer store.mu.Unlock()
	}
	tx, err := sp.db.Begin()
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	threads := map[string]bool{}
	for _, id := range ids {
		var found bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM threads WHERE id = ? UNION ALL
			SELECT 1 FROM triggers WHERE thread = ? UNION ALL SELECT 1 FROM entries WHERE thread = ?)`, id, id, id).Scan(&found)
		if err != nil {
			return result, err
		}
		if found {
			threads[id] = true
			result.Deleted = append(result.Deleted, id)
		} else {
			result.Missing = append(result.Missing, id)
		}
	}
	if len(threads) == 0 {
		return result, nil
	}

	workers := map[string]bool{}
	for name, worker := range sp.st.Workers {
		if !threads[worker.Thread] {
			continue
		}
		if !worker.Ended || worker.launching || worker.stopping || worker.resumeSending || worker.BotAgentRetiring {
			return result, fmt.Errorf("%w: %s has worker %s; stop it first", errThreadInUse, worker.Thread, name)
		}
		workers[name] = true
	}
	for _, task := range sp.st.TaskFollowups {
		if task.ClosedAt.IsZero() && workers[task.Worker] {
			return result, fmt.Errorf("%w: worker %s belongs to open task %s", errThreadInUse, task.Worker, task.Path)
		}
	}
	for _, timer := range sp.st.Timers {
		if !threads[timer.Thread] && workers[timer.Target] {
			return result, fmt.Errorf("%w: worker %s is targeted by timer %s on another thread", errThreadInUse, timer.Target, timer.ID)
		}
	}
	for _, trigger := range sp.st.Triggers {
		if !threads[trigger.Thread] {
			if trigger.Status == "queued" && slices.ContainsFunc(trigger.Targets, func(name string) bool { return workers[name] }) {
				return result, fmt.Errorf("%w: event %s on another thread targets a worker being removed", errThreadInUse, trigger.ID)
			}
			continue
		}
		if trigger.Status == "queued" && len(trigger.Deliveries) > 0 {
			return result, fmt.Errorf("%w: %s has event %s being delivered", errThreadInUse, trigger.Thread, trigger.ID)
		}
	}
	if turn := sp.routerTurn; turn != nil {
		for _, id := range slices.Concat(turn.Triggers, turn.Rejected) {
			var thread string
			err := tx.QueryRow("SELECT thread FROM triggers WHERE id = ?", id).Scan(&thread)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return result, err
			}
			if threads[thread] {
				return result, fmt.Errorf("%w: %s has an unfinished Router turn", errThreadInUse, thread)
			}
		}
	}

	entryIDs := map[string]bool{}
	var removedOutbox []OutboxItem
	for _, id := range result.Deleted {
		if store != nil {
			if _, conv, isExternal := channelOf(id); isExternal {
				if c := store.conversationLocked(conv); c != nil {
					if _, starting := sp.s.ext.starting.Load(c.convKey(topicOf(id))); starting {
						return result, fmt.Errorf("%w: %s is starting an external worker", errThreadInUse, id)
					}
				}
			}
		}
		entries, outbox, err := deleteThreadRows(tx, id)
		if err != nil {
			return result, err
		}
		removedOutbox = append(removedOutbox, outbox...)
		for _, entryID := range entries {
			entryIDs[entryID] = true
		}
	}
	if err := removeDeletedWorkerLinks(tx, workers); err != nil {
		return result, err
	}
	if err := sp.deleteEntryMarkers(tx, entryIDs); err != nil {
		return result, err
	}
	conversations, err := removeThreadConversationLinks(tx, store, threads, workers)
	if err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}

	for _, conv := range conversations {
		store.convs[conv.ID] = conv
	}
	maps.DeleteFunc(sp.st.Threads, func(id string, th *Thread) bool {
		th.Subscribers = slices.DeleteFunc(th.Subscribers, func(name string) bool { return workers[name] })
		return threads[id]
	})
	sp.st.Triggers = slices.DeleteFunc(sp.st.Triggers, func(t *Trigger) bool {
		if !threads[t.Thread] {
			return false
		}
		// A scheduler batch may already hold this pointer before it claims delivery.
		if t.Status == "queued" {
			t.Status = "ignored"
		}
		return true
	})
	sp.lateReceipts = slices.DeleteFunc(sp.lateReceipts, func(t *Trigger) bool { return threads[t.Thread] })
	sp.st.Entries = slices.DeleteFunc(sp.st.Entries, func(e *Entry) bool { return threads[e.Thread] })
	sp.st.Timers = slices.DeleteFunc(sp.st.Timers, func(timer *Timer) bool { return threads[timer.Thread] })
	for name := range workers {
		delete(sp.st.Workers, name)
		delete(sp.noAgent, name)
	}
	for _, task := range sp.st.TaskFollowups {
		if workers[task.Worker] {
			task.Worker, task.WorkerCreated = "", time.Time{}
		}
	}
	for id := range entryIDs {
		delete(sp.st.Dismissed, id)
		delete(sp.heldCache, id)
		delete(sp.pinnedCache, id)
	}
	isRemoved := func(id string) bool { return entryIDs[id] }
	sp.st.Held = slices.DeleteFunc(sp.st.Held, isRemoved)
	sp.st.Pinned = slices.DeleteFunc(sp.st.Pinned, isRemoved)
	sp.notifySubscribersLocked()
	for _, out := range removedOutbox {
		dropOutboxFiles(out.Files)
	}
	return result, nil
}
