package collie

import (
	"database/sql"
	"encoding/xml"
	"github.com/TaoSama/collie/internal/extproto"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

// ---------------------------------------------------------------- conversation

func (s *Server) superSay(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text     string  `json:"text"`
		ClientID string  `json:"client_id"`
		Machine  string  `json:"machine"` // where to dispatch this time, "" = the default
		Kind     string  `json:"kind"`
		Model    string  `json:"model"`
		Effort   string  `json:"effort"`
		Alias    *string `json:"alias"` // absent: the default; "": none
		Re       string  `json:"re"`    // a message of Collie's (or the human's own) this answers
	}
	if !decode(w, r, &body) || strings.TrimSpace(body.Text) == "" {
		if strings.TrimSpace(body.Text) == "" {
			writeJSON(w, 400, map[string]any{"error": "empty message"})
		}
		return
	}
	if s.leaderDecisionSay(w, r, body.Re, body.Text, clip(body.ClientID, 80)) {
		return
	}
	if primitive, task := leaderPrimitive(body.Text); primitive != "" {
		s.leaderSay(w, r, body.Text, body.Machine, body.Re, clip(body.ClientID, 80), primitive, task)
		return
	}
	sp := s.sup
	sp.mu.Lock()
	clientID := clip(body.ClientID, 80)
	if clientID != "" {
		var entry, trigger string
		err := sp.db.QueryRow(`SELECT id, COALESCE(data->>'trigger_id', '') FROM entries
            WHERE data->>'client_id' = ? AND thread = ? AND data->>'role' = 'user'
            ORDER BY n LIMIT 1`, clientID, mainThread).Scan(&entry, &trigger)
		if err != sql.ErrNoRows {
			sp.mu.Unlock()
			if err != nil {
				queuedWriteError(w, err)
			} else {
				writeJSON(w, 200, map[string]any{"entry": entry, "trigger": trigger})
			}
			return
		}
	}
	// The composer's "派到" chip: a one-off choice the router should honour.
	st := sp.st.Settings
	var hint []string
	if m := s.machineByName(body.Machine); m != "" || body.Machine == "local" {
		if m != st.WorkerMachine {
			name := "hub"
			if m != "" {
				name = m
			}
			hint = append(hint, "--machine "+name)
		}
	}
	if body.Kind == "agy" { // the composer's name for it
		body.Kind = "antigravity"
	}
	_, known := kinds[body.Kind]
	if known && kinds[body.Kind] != kinds[st.WorkerKind] {
		hint = append(hint, "--kind "+body.Kind)
	}
	// Model and alias choices only differ from the defaults for the default kind.
	defModel, defEffort, defAlias := "", "", ""
	if !known || kinds[body.Kind] == kinds[st.WorkerKind] {
		defModel, defEffort, defAlias = st.WorkerModel, st.WorkerEffort, st.WorkerAlias
	}
	alias := defAlias
	if body.Alias != nil {
		alias = *body.Alias
	}
	// An alias runs its own model: only the effort goes with one.
	if m := strings.TrimSpace(body.Model); m != "" && m != defModel && alias == "" && modelNameRe.MatchString(m) {
		hint = append(hint, "--model "+m)
	}
	if e := strings.TrimSpace(body.Effort); e != "" && e != defEffort && modelNameRe.MatchString(e) {
		hint = append(hint, "--effort "+e)
	}
	if a := body.Alias; a != nil && *a != defAlias && (*a == "" || aliasNameRe.MatchString(*a)) {
		if *a == "" {
			hint = append(hint, "--no-alias")
		} else {
			hint = append(hint, "--alias "+*a)
		}
	}
	note := ""
	if len(hint) > 0 {
		note = "[The human picked where this runs: spawn with " + strings.Join(hint, " ") + "]"
	}
	e, t, err := sp.sayLocked(body.Text, body.Re, note, clientID)
	sp.mu.Unlock()
	if err != nil {
		queuedWriteError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"entry": e.ID, "trigger": t.ID})
}

// sayLocked is your message to Collie, answering its message reID if set;
// note goes to Collie only.
func (sp *Super) sayLocked(text, reID, note, clientID string) (*Entry, *Trigger, error) {
	re := sp.sayQuoteLocked(reID)
	e := &Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: text, At: time.Now(), Re: re}
	prompt := text
	if re != nil { // which message they mean: Collie need not guess
		said := "you said"
		if re.Who == "你" {
			said = "the human said"
		}
		prompt = "[In reply to what " + said + " earlier: \"" + clip(re.Text, 300) + "\"]\n" + prompt
	}
	t, th := sp.prepareTriggerLocked("chat", mainThread, "you", prompt, "", routerName, e.ID)
	t.PromptNote = strings.TrimSpace(note)
	e.ClientID = clientID
	trackReceipt(e, t, routerName, sp.routerOnLocked())
	if err := sp.commitTriggerLocked(t, th, e, nil); err != nil {
		return nil, nil, err
	}
	return e, t, nil
}

func (s *Server) superReply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text     string     `json:"text"`
		Thread   string     `json:"thread"`
		Re       string     `json:"re"`
		Options  []string   `json:"options"`
		Check    bool       `json:"check"`
		To       string     `json:"to"`
		Progress bool       `json:"progress"`
		Files    []sendFile `json:"files"`
		Paths    []string   `json:"file_paths"`
		Inbox    string     `json:"inbox"`
		Draft    string     `json:"draft"`
	}
	if !decode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Text) == "" && !larkImageReply(body.Thread, body.To, len(body.Files)) {
		writeJSON(w, 400, map[string]any{"error": "empty reply"})
		return
	}
	ref := strings.TrimPrefix(strings.TrimSpace(body.Re), "#")
	if strings.HasPrefix(ref, wbAskReplyPrefix) {
		if (body.Thread != "" && body.Thread != mainThread) || body.To != "" || body.Check || len(body.Options) > 0 ||
			body.Progress || body.Inbox != "" || body.Draft != "" || len(body.Files)+len(body.Paths) > 0 {
			writeJSON(w, 400, map[string]any{"error": "工作台私有问答仅支持直接回复"})
			return
		}
		s.wbAskReply(w, ref, strings.TrimSpace(body.Text))
		return
	}
	private, err := s.sup.wbAskPublicRef(ref)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "无法核对回复引用"})
		return
	}
	if private || strings.HasPrefix(ref, wbAskIDPrefix) || body.Thread == wbAskThread {
		writeJSON(w, 400, map[string]any{"error": "请用 Collie 投递时提供的私有引用回复工作台问题"})
		return
	}
	if err := validateInboxReminder(body.Inbox, body.Draft, body.Thread, body.To, body.Progress, len(body.Files)+len(body.Paths)); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	if len(body.Paths) > 0 && (!isReplyFileThread(body.Thread) || body.To != "" || body.Progress || len(body.Files) > 0) {
		writeJSON(w, 400, map[string]string{"error": "file paths are only supported in chat threads"})
		return
	}
	if body.To != "" {
		if s.ext == nil {
			writeJSON(w, 400, map[string]any{"error": "extensions run on the hub"})
			return
		}
		c, ok := s.ext.homeConv(r.Context(), body.To)
		if !ok {
			writeJSON(w, 400, map[string]any{"error": "no chat of " + body.To + " with the human yet (is the extension on and signed in?)"})
			return
		}
		body.Thread = c.thread()
	}
	if draftID, ok := strings.CutPrefix(body.Thread, draftThreadPrefix); ok && s.ext != nil {
		if !s.ext.completeDraft(draftID, body.Text, "") {
			writeJSON(w, 404, map[string]any{"error": "draft not found or already finished"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "draft": draftID})
		return
	}
	if ext, _, ok := channelOf(body.Thread); ok && s.ext != nil {
		kind := s.ext.replyKind(body.Thread, body.To != "", body.Progress)
		if ext == larkBotID && (kind == extproto.KindAnswer || kind == extproto.KindProgress) && ref == "" {
			writeJSON(w, 400, map[string]any{"error": "请用 --re 指定这条回复对应的事件编号"})
			return
		}
		sent, err := s.ext.sendOutMessage(body.Thread, body.Text, kind, runInfo{}, ref, body.Files, func() runInfo {
			return s.sup.routerReplyRunInfo(r.Context())
		})
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "sent": sent.Ref})
		return
	}
	if len(body.Files) > 0 {
		writeJSON(w, 400, map[string]any{"error": "--file only goes to an extension conversation (ext:… thread or --to)"})
		return
	}
	origin := s.replyOrigin(r)
	files, err := s.replyFiles(origin, body.Paths)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	var reminder *inboxReminder
	if body.Inbox != "" {
		reminder = &inboxReminder{Href: body.Inbox, Draft: strings.TrimSpace(body.Draft)}
	}
	e, warn := s.sup.reply(body.Thread, body.Text, body.Re, body.Options, body.Check, reminder, files, origin)
	res := map[string]any{"ok": true, "entry": e.ID}
	if warn != "" {
		res["warning"] = warn
	}
	writeJSON(w, 200, res)
}

func (s *Server) superDismiss(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "id is required"})
		return
	}
	sp := s.sup
	sp.mu.Lock()
	e, _ := sp.entryLocked(id)
	if e != nil && e.Tone == "leader-decision" {
		sp.mu.Unlock()
		leaderHTTPError(w, http.StatusConflict, "请从卡片上选择一项")
		return
	}
	sp.mu.Unlock()
	sp.Dismiss(id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) superPin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		Pinned bool   `json:"pinned"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "id is required"})
		return
	}
	if err := s.sup.Pin(id, body.Pinned); err != nil {
		writeJSON(w, 404, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "pinned": body.Pinned})
}

// replyLen is a reply's length as people read it: each Chinese/Japanese/Korean
// character counts one, and so does each run of Latin text (a word).
func replyLen(s string) int {
	n, cjk := 0, 0
	for _, f := range strings.Fields(stripRichReplyBlocks(s)) {
		ascii := true
		for _, r := range f {
			if r > 0x2E80 {
				cjk++
				ascii = false
			}
		}
		if ascii {
			n++
		}
	}
	return n + cjk
}

var (
	replyMarkdownInput  = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\x00", "", "\x01", "")
	replyFenceLine      = regexp.MustCompile("^( {0,3})(`{3,}|~{3,})(.*)$")
	replyDetailsOpen    = regexp.MustCompile(`^ {0,3}<details( open)?>[ \t]*(.*?)\s*$`)
	replyDetailsSummary = regexp.MustCompile(`^ {0,3}<summary>(.*?)</summary>\s*$`)
	replyDetailsClose   = regexp.MustCompile(`^ {0,3}</details>\s*$`)
	replyMermaidNote    = regexp.MustCompile(`(?m)^\s*%%\s+@note\s+[-\pL\pM\pN_]+[ \t]+[^\n]+$`)
	replyMermaidConfig  = regexp.MustCompile(`%%\s*\{`)
	replySVGDoctype     = regexp.MustCompile(`(?i)<!DOCTYPE`)
)

// Exclude rich fences and collapsed details from the length warning. Ordinary
// code fences are opaque so examples of rich markup inside them still count.
func stripRichReplyBlocks(s string) string {
	lines := strings.Split(replyMarkdownInput.Replace(s), "\n")
	type fold struct {
		start, body, end int
		title            string
		open             bool
	}
	var stack []fold
	closed := make(map[int]fold)
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if m := replyFenceLine.FindStringSubmatch(line); m != nil && (m[2][0] != '`' || !strings.Contains(m[3], "`")) {
			end, hasClose := replyFenceEnd(lines, i, m[2])
			if hasClose && replyFenceRendersRich(m[3], len(m[1]), lines[i+1:end]) {
				clear(lines[i : end+1])
			}
			i = end
			continue
		}
		if m := replyDetailsOpen.FindStringSubmatch(line); m != nil {
			f := fold{start: i, body: i + 1, open: m[1] != ""}
			summary := m[2]
			if summary == "" && f.body < len(lines) {
				summary = lines[f.body]
				f.body++
			}
			if title := replyDetailsSummary.FindStringSubmatch(summary); title != nil {
				f.title = strings.TrimSpace(title[1])
			}
			stack = append(stack, f)
		} else if len(stack) > 0 && replyDetailsClose.MatchString(line) {
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if f.title != "" {
				f.end = i
				closed[f.start] = f
			}
		}
	}

	var visible strings.Builder
	for i := 0; i < len(lines); i++ {
		if f, ok := closed[i]; ok && (len(stack) == 0 || i < stack[0].start) {
			visible.WriteString(f.title)
			if f.open {
				lines[f.end] = ""
				i = f.body - 1
			} else {
				i = f.end
			}
		} else {
			visible.WriteString(lines[i])
		}
		visible.WriteByte('\n')
	}
	return visible.String()
}

func replyFenceEnd(lines []string, start int, fence string) (int, bool) {
	for i := start + 1; i < len(lines); i++ {
		line := strings.TrimLeft(lines[i], " ")
		if len(lines[i])-len(line) <= 3 && strings.HasPrefix(line, fence) && strings.Trim(strings.TrimRight(line, " \t"), string(fence[0])) == "" {
			return i, true
		}
	}
	return len(lines) - 1, false
}

// Markdown trims ECMAScript whitespace, which differs from Unicode White_Space.
func replyMarkdownSpace(r rune) bool {
	return r == '\uFEFF' || (r != '\u0085' && unicode.IsSpace(r))
}

func replyFenceRendersRich(info string, indent int, lines []string) bool {
	fields := strings.FieldsFunc(info, replyMarkdownSpace)
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "kpi", "timeline":
		return replyRichRowsValid(fields[0], lines)
	case "mermaid", "svg", "html-card":
	default:
		return false
	}

	var body strings.Builder
	for i, line := range lines {
		if i > 0 {
			body.WriteByte('\n')
		}
		spaces := len(line) - len(strings.TrimLeft(line, " "))
		body.WriteString(line[min(indent, spaces):])
	}
	source := body.String()
	if strings.TrimFunc(source, replyMarkdownSpace) == "" {
		return false
	}
	const visualSourceLimit = 100000
	size := 0
	for _, r := range source {
		size += utf16.RuneLen(r)
		if size > visualSourceLimit {
			return false
		}
	}
	switch fields[0] {
	case "svg":
		var svg struct{ XMLName xml.Name }
		return !replySVGDoctype.MatchString(source) && xml.Unmarshal([]byte(source), &svg) == nil &&
			svg.XMLName.Local == "svg" && (svg.XMLName.Space == "" || svg.XMLName.Space == "http://www.w3.org/2000/svg")
	case "mermaid":
		// The browser resolves the diagram itself. Check its known header and directive restrictions here.
		diagram := replyMermaidNote.ReplaceAllString(source, "")
		kind := strings.FieldsFunc(diagram, replyMarkdownSpace)
		if len(kind) == 0 || replyMermaidConfig.MatchString(diagram) {
			return false
		}
		switch kind[0] {
		case "flowchart", "graph", "sequenceDiagram", "stateDiagram", "stateDiagram-v2":
			return true
		default:
			return false
		}
	default:
		return true // html-card renders a sanitized fragment
	}
}

func replyRichRowsValid(kind string, lines []string) bool {
	seen := false
	for _, line := range lines {
		line = strings.TrimFunc(line, replyMarkdownSpace)
		if line == "" {
			continue
		}
		seen = true
		start, columns := 0, 1
		state := ""
		for i := 0; i < len(line); i++ {
			if line[i] == '|' && (i == 0 || line[i-1] != '\\') {
				if columns == 1 {
					state = strings.TrimFunc(line[:i], replyMarkdownSpace)
				}
				columns++
				start = i + 1
			}
		}
		if kind == "kpi" {
			if columns < 2 || columns > 3 {
				return false
			}
			continue
		}
		if columns != 2 || strings.TrimFunc(line[start:], replyMarkdownSpace) == "" {
			return false
		}
		switch state {
		case "done", "running", "failed", "pending":
		default:
			return false
		}
	}
	return seen
}
