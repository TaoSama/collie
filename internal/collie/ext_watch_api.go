package collie

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

func (s *Server) superWatches(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	includeAll := q.Get("all") == "1" || q.Get("all") == "true"
	watches, wakeTimers := s.sup.listWatches(includeAll, q.Get("channel"), q.Get("kind"))
	if watches == nil {
		watches = []*ExtWatchRule{}
	}
	if wakeTimers == nil {
		wakeTimers = []*Timer{}
	}
	writeJSON(w, 200, map[string]any{"watches": watches, "wake_timers": wakeTimers})
}

func (s *Server) superAddWatch(w http.ResponseWriter, r *http.Request) {
	var body watchCreateSpec
	if !decode(w, r, &body) {
		return
	}
	rule, timer, err := s.sup.addWatch(body)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	resp := map[string]any{"watch": rule}
	if timer != nil {
		resp["timer"] = timer
	}
	writeJSON(w, 200, resp)
}

func (s *Server) superUpdateWatch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body watchUpdateSpec
	if !decode(w, r, &body) {
		return
	}
	rule, found, err := s.sup.updateWatch(id, body)
	if !found {
		writeJSON(w, 404, map[string]any{"error": "no watch " + id})
		return
	}
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"watch": rule})
}

func (s *Server) superDeleteWatch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	deletedTimer, found, err := s.sup.deleteWatch(id)
	if !found {
		writeJSON(w, 404, map[string]any{"error": "no watch " + id})
		return
	}
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	resp := map[string]any{"ok": true}
	if deletedTimer != "" {
		resp["deleted_timer"] = deletedTimer
	}
	writeJSON(w, 200, resp)
}

// addTimerDurable persists a timer atomically to SQLite and appends it to sp.st.Timers.
func (sp *Super) addTimerDurable(spec, thread, target, text, owner, zoneID string, next time.Time, wakeOn *WatchFilter, wakeRe *regexp.Regexp) (*Timer, error) {
	now := sp.now()
	if thread == "" {
		thread = mainThread
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	t := &Timer{
		ID:        sp.st.nextID("m"),
		Spec:      spec,
		Thread:    thread,
		Target:    target,
		Text:      text,
		NextRun:   next,
		Enabled:   true,
		Owner:     owner,
		Timezone:  zoneID,
		CreatedAt: now,
		WakeOn:    wakeOn,
		wakeOnRe:  wakeRe,
	}
	tx, err := sp.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := writeStateSeq(tx, sp.st.Seq); err != nil {
		return nil, err
	}
	if err := writeTimerRow(tx, t); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	sp.st.Timers = append(sp.st.Timers, t)
	sp.changed()
	out := *t
	if t.WakeOn != nil {
		wo := t.WakeOn.clone()
		out.WakeOn = &wo
	}
	return &out, nil
}

type replyWakePlan struct {
	spec     string
	next     time.Time
	zoneID   string
	thread   string
	target   string
	text     string
	wakeOn   WatchFilter
	wakeOnRe *regexp.Regexp
}

func prepareReplyWakePlan(extThread, timeoutRaw string, senders, keywords []string, regex, note, target, targetThread string, now time.Time) (*replyWakePlan, error) {
	hasExtra := len(senders) > 0 || len(keywords) > 0 || strings.TrimSpace(regex) != "" ||
		strings.TrimSpace(note) != "" || strings.TrimSpace(target) != "" || strings.TrimSpace(targetThread) != ""
	timeoutRaw = strings.TrimSpace(timeoutRaw)
	if timeoutRaw == "" {
		if hasExtra {
			return nil, fmt.Errorf("wake_timeout is required with wake_* options")
		}
		return nil, nil
	}
	if _, _, ok := channelOf(extThread); !ok {
		return nil, fmt.Errorf("wake_timeout only applies to extension conversations")
	}
	normSpec, err := normalizeOneShotSchedule(timeoutRaw)
	if err != nil {
		return nil, err
	}
	spec, next, zoneID, err := parseTimerSchedule(normSpec, "", "", nil, now)
	if err != nil {
		return nil, err
	}
	f := WatchFilter{
		Thread:   extThread,
		Senders:  senders,
		Keywords: keywords,
		Regex:    regex,
	}
	normFilter, re, err := normalizeWatchFilter(f)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(note)
	if text == "" {
		text = "等待外部回复超时（" + extThread + "）"
	}
	wakeThread := strings.TrimSpace(targetThread)
	if wakeThread == "" {
		wakeThread = mainThread
	}
	return &replyWakePlan{
		spec:     spec,
		next:     next,
		zoneID:   zoneID,
		thread:   wakeThread,
		target:   strings.TrimSpace(target),
		text:     text,
		wakeOn:   normFilter,
		wakeOnRe: re,
	}, nil
}
