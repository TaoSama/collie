package collie

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------- timers

func (s *Server) superTimers(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	writeJSON(w, 200, map[string]any{"timers": sortedTimers(sp.st.Timers)})
}

func sortedTimers(ts []*Timer) []*Timer {
	out := slices.Clone(ts)
	endAt := func(t *Timer) time.Time {
		if t.LastRun != nil && !t.LastRun.IsZero() {
			return *t.LastRun
		}
		return t.NextRun
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Enabled != b.Enabled {
			return a.Enabled
		}
		if a.Enabled {
			if a.NextRun.IsZero() != b.NextRun.IsZero() {
				return !a.NextRun.IsZero()
			}
			if !a.NextRun.Equal(b.NextRun) {
				return a.NextRun.Before(b.NextRun)
			}
			return idNum(a.ID) < idNum(b.ID)
		}
		ta, tb := endAt(a), endAt(b)
		if ta.IsZero() != tb.IsZero() {
			return !ta.IsZero()
		}
		if !ta.Equal(tb) {
			return ta.After(tb)
		}
		return idNum(a.ID) > idNum(b.ID)
	})
	return out
}

func timerLocation(tz string, offsetMin *int) (*time.Location, error) {
	tz = strings.TrimSpace(tz)
	if tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc, nil
		}
		if tz == "Z" || strings.EqualFold(tz, "UTC") {
			return time.UTC, nil
		}
		if loc, ok := parseUTCOffset(tz); ok {
			return loc, nil
		}
		if offsetMin == nil {
			return nil, fmt.Errorf("invalid timezone %q", tz)
		}
	}
	if offsetMin != nil {
		if *offsetMin < -14*60 || *offsetMin > 14*60 {
			return nil, fmt.Errorf("invalid tz_offset %d", *offsetMin)
		}
		return fixedOffsetLocation(*offsetMin), nil
	}
	return time.Local, nil
}

func parseUTCOffset(s string) (*time.Location, bool) {
	if len(s) != 6 || (s[0] != '+' && s[0] != '-') || s[3] != ':' {
		return nil, false
	}
	h, err1 := strconv.Atoi(s[1:3])
	m, err2 := strconv.Atoi(s[4:6])
	if err1 != nil || err2 != nil || h < 0 || h > 14 || m < 0 || m > 59 || h*60+m > 14*60 {
		return nil, false
	}
	min := h*60 + m
	if s[0] == '-' {
		min = -min
	}
	return fixedOffsetLocation(min), true
}

func fixedOffsetLocation(offsetMin int) *time.Location {
	sign := "+"
	abs := offsetMin
	if abs < 0 {
		sign = "-"
		abs = -abs
	}
	return time.FixedZone(fmt.Sprintf("UTC%s%02d:%02d", sign, abs/60, abs%60), offsetMin*60)
}

func shouldRecomputeTimerNext(t *Timer, spec string, next time.Time, hasExplicitTZ bool) bool {
	if spec != strings.TrimSpace(t.Spec) || !t.Enabled || t.NextRun.IsZero() {
		return true
	}
	if !hasExplicitTZ {
		return false
	}
	f := strings.Fields(spec)
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "at":
		return !next.Equal(t.NextRun)
	case "daily", "weekdays", "weekly":
		_, oldOff := t.NextRun.Zone()
		_, newOff := next.Zone()
		return oldOff != newOff
	default:
		return false
	}
}

func (s *Server) superAddTimer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Spec     string `json:"spec"`
		Text     string `json:"text"`
		Thread   string `json:"thread"`
		Target   string `json:"target"`
		Owner    string `json:"owner"`
		Timezone string `json:"timezone"`
		TZOffset *int   `json:"tz_offset"`
	}
	if !decode(w, r, &body) {
		return
	}
	loc, err := timerLocation(body.Timezone, body.TZOffset)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	next, err := parseSpec(body.Spec, time.Now().In(loc))
	if err != nil || strings.TrimSpace(body.Text) == "" {
		msg := "text is required"
		if err != nil {
			msg = err.Error()
		}
		writeJSON(w, 400, map[string]any{"error": msg})
		return
	}
	if body.Thread == "" {
		body.Thread = mainThread
	}
	sp := s.sup
	sp.mu.Lock()
	t := &Timer{ID: sp.st.nextID("m"), Spec: strings.TrimSpace(body.Spec), Thread: body.Thread, Target: body.Target,
		Text: body.Text, NextRun: next, Enabled: true, Owner: body.Owner}
	sp.st.Timers = append(sp.st.Timers, t)
	sp.changed()
	out := *t
	sp.mu.Unlock()
	writeJSON(w, 200, &out)
}

func (s *Server) superUpdateTimer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Spec     *string `json:"spec"`
		Text     *string `json:"text"`
		Thread   *string `json:"thread"`
		Target   *string `json:"target"`
		Timezone string  `json:"timezone"`
		TZOffset *int    `json:"tz_offset"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Text != nil && strings.TrimSpace(*body.Text) == "" {
		writeJSON(w, 400, map[string]any{"error": "text is required"})
		return
	}
	var (
		spec          string
		next          time.Time
		hasExplicitTZ = body.Timezone != "" || body.TZOffset != nil
	)
	if body.Spec != nil {
		loc, err := timerLocation(body.Timezone, body.TZOffset)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		spec = strings.TrimSpace(*body.Spec)
		next, err = parseSpec(spec, time.Now().In(loc))
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
	}
	sp := s.sup
	sp.mu.Lock()
	for _, t := range sp.st.Timers {
		if t.ID == id {
			if body.Spec != nil {
				if shouldRecomputeTimerNext(t, spec, next, hasExplicitTZ) {
					t.NextRun = next
				}
				t.Spec = spec
				t.Enabled = true
			}
			if body.Thread != nil {
				if *body.Thread == "" {
					t.Thread = mainThread
				} else {
					t.Thread = *body.Thread
				}
			}
			if body.Target != nil {
				t.Target = *body.Target
			}
			if body.Text != nil {
				t.Text = *body.Text
			}
			sp.changed()
			out := *t
			sp.mu.Unlock()
			writeJSON(w, 200, &out)
			return
		}
	}
	sp.mu.Unlock()
	writeJSON(w, 404, map[string]any{"error": "no timer " + id})
}

func (s *Server) superDeleteTimer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for i, t := range sp.st.Timers {
		if t.ID == id {
			sp.st.Timers = append(sp.st.Timers[:i], sp.st.Timers[i+1:]...)
			sp.deletedTimers = append(sp.deletedTimers, id)
			sp.changed()
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
	}
	writeJSON(w, 404, map[string]any{"error": "no timer " + id})
}

// ---------------------------------------------------------------- webhooks

// webhook ingests external events (GitHub, Feishu/Lark, anything that can
// POST JSON). It acknowledges the stored event; delivery happens in the inbox.
func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	want := s.hookKey()
	if subtle.ConstantTimeCompare([]byte(key), []byte(want)) != 1 && !s.authed(r) {
		writeJSON(w, 401, map[string]any{"error": "bad hook key"})
		return
	}
	src := strings.ToLower(r.PathValue("source"))
	if !nameRe.MatchString(src) {
		writeJSON(w, 400, map[string]any{"error": "bad source name"})
		return
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	var payload map[string]any
	json.Unmarshal(raw, &payload)

	// Feishu/Lark URL verification handshake.
	if payload["type"] == "url_verification" {
		writeJSON(w, 200, map[string]any{"challenge": payload["challenge"]})
		return
	}

	thread, from, text, idem := genericEvent(src, payload, raw, r)
	switch {
	case r.Header.Get("X-GitHub-Event") != "":
		thread, from, text = githubEvent(r.Header.Get("X-GitHub-Event"), payload)
		idem = r.Header.Get("X-GitHub-Delivery")
	case payload["header"] != nil && payload["event"] != nil:
		thread, from, text, idem = feishuEvent(payload)
	}
	if text == "" {
		writeJSON(w, 202, map[string]any{"ok": true, "ignored": "empty event"})
		return
	}
	s.acceptWebhook(w, src, thread, from, text, idem)
}

func (s *Server) acceptWebhook(w http.ResponseWriter, src, thread, from, text, idem string) {
	t, err := s.sup.ingestDurable("webhook:"+src, thread, from, text, idem, "", "")
	writeWebhookReceipt(w, t, err)
}

func writeWebhookReceipt(w http.ResponseWriter, t *Trigger, err error) {
	if err != nil {
		queuedWriteError(w, err)
		return
	}
	res := map[string]any{"ok": true}
	if t != nil {
		res["trigger"], res["action"] = t.ID, t.Action
	} else {
		res["duplicate"] = true
	}
	writeJSON(w, 202, res)
}

func queuedWriteError(w http.ResponseWriter, err error) {
	log.Printf("save queued event: %v", err)
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "could not save queued event", "code": "queue_write_failed"})
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return fmt.Sprintf("%.0f", x)
	}
	return ""
}

func dig(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

func genericEvent(src string, p map[string]any, raw []byte, r *http.Request) (thread, from, text, idem string) {
	thread = r.Header.Get("X-Collie-Thread")
	if thread == "" {
		thread = str(p["thread"])
	}
	if thread == "" {
		thread = src
	}
	if !strings.Contains(thread, ":") {
		thread = src + ":" + thread
	}
	from = str(p["from"])
	text = str(p["text"])
	if text == "" {
		text = clip(string(raw), 4000)
	}
	idem = r.Header.Get("X-Idempotency-Key")
	if idem == "" {
		idem = str(p["id"])
	}
	return
}

// githubEvent formats manually configured hooks. The managed route filters by
// repository, action and verified reviewer before formatting the delivery.
func githubEvent(kind string, p map[string]any) (thread, from, text string) {
	repo := str(dig(p, "repository", "full_name"))
	num := str(dig(p, "issue", "number"))
	if num == "" {
		num = str(dig(p, "pull_request", "number"))
	}
	if num == "" {
		num = str(p["number"])
	}
	thread = "github:" + repo
	if num != "" {
		thread += "#" + num
	}
	from = str(dig(p, "sender", "login"))
	title := str(dig(p, "issue", "title"))
	if title == "" {
		title = str(dig(p, "pull_request", "title"))
	}
	body := str(dig(p, "comment", "body"))
	if body == "" {
		body = str(dig(p, "review", "body"))
	}
	if body == "" {
		body = str(dig(p, "issue", "body"))
	}
	if body == "" {
		body = str(dig(p, "pull_request", "body"))
	}
	url := str(dig(p, "comment", "html_url"))
	if url == "" {
		url = str(dig(p, "issue", "html_url"))
	}
	if url == "" {
		url = str(dig(p, "pull_request", "html_url"))
	}
	if kind == "check_run" || kind == "workflow_run" || kind == "check_suite" {
		name := str(dig(p, kind, "name"))
		concl := str(dig(p, kind, "conclusion"))
		branch := str(dig(p, kind, "head_branch"))
		url = str(dig(p, kind, "html_url"))
		if concl == "" {
			return thread, from, ""
		}
		return thread, from, fmt.Sprintf("GitHub %s %q on %s: %s\n%s", kind, name, branch, concl, url)
	}
	text = fmt.Sprintf("GitHub %s/%s on %s: %s\n%s\n%s", kind, str(p["action"]), thread, title, clip(body, 2500), url)
	return thread, from, strings.TrimSpace(text)
}

func feishuEvent(p map[string]any) (thread, from, text, idem string) {
	idem = str(dig(p, "header", "event_id"))
	msg, _ := dig(p, "event", "message").(map[string]any)
	if msg == nil {
		return "feishu:events", "", clip(fmt.Sprint(p["event"]), 2000), idem
	}
	chat := str(msg["chat_id"])
	root := str(msg["root_id"])
	if root == "" {
		root = str(msg["message_id"])
	}
	thread = "feishu:" + chat + ":" + root
	from = str(dig(p, "event", "sender", "sender_id", "open_id"))
	var content struct {
		Text string `json:"text"`
	}
	json.Unmarshal([]byte(str(msg["content"])), &content)
	text = content.Text
	if text == "" {
		text = "[" + str(msg["message_type"]) + " message]"
	}
	return thread, from, "Feishu message in " + chat + ":\n" + text, idem
}

// machineByName accepts a machine id or its display name ("" or "hub" = the
// hub's own machine).
