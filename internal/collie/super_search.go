package collie

import (
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	defaultSearchLimit = 30
	maxSearchLimit     = 50
	searchSnippetRunes = 140
	searchLeadRunes    = 36

	searchScopeChat   = "chat"
	searchScopeAll    = "all"
	searchScopeWorker = "worker"
	searchScopeTopic  = "topic"
	searchScopeMemory = "memory"
	searchScopeFile   = "file"

	searchRecencyWeight   = 0.35
	searchRecencyWindowMS = int64(180 * 24 * 60 * 60 * 1000)
)

var (
	searchCodeFenceRe   = regexp.MustCompile("(?s)```[^\\n`]*\\n?(.*?)(?:```|$)")
	searchLinkKeepURLRe = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\n]+)\)`)
	searchQuoteLeadRe   = regexp.MustCompile(`^\s*[#>*•]+\s+`)
	searchBulletRe      = regexp.MustCompile(`^\s*-\s+`)
)

func toLowerRunes(s string) []rune {
	rs := []rune(s)
	out := make([]rune, len(rs))
	for i, r := range rs {
		out[i] = unicode.ToLower(r)
	}
	return out
}

func runesIndexFold(hayLow, needleLow []rune) int {
	n, m := len(hayLow), len(needleLow)
	if m == 0 {
		return 0
	}
	if m > n {
		return -1
	}
	first := needleLow[0]
	limit := n - m
	for i := 0; i <= limit; i++ {
		if hayLow[i] != first {
			continue
		}
		ok := true
		for j := 1; j < m; j++ {
			if hayLow[i+j] != needleLow[j] {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

// cleanSearchText turns raw Markdown entry text into clean single-line plain text
// while preserving code block bodies, numbers, paths, and (when includeURLs is set)
// link target URLs and quick-reply options.
func cleanSearchText(e *Entry, includeURLs bool) string {
	t := e.Text
	if e.Role == "user" {
		if i := strings.Index(t, "\n\n[The human picked"); i >= 0 {
			t = t[:i]
		}
		if i := strings.LastIndex(t, "附件：\n"); i >= 0 {
			head := strings.TrimSpace(t[:i])
			att := oneLine(t[i+len("附件：\n"):])
			if att != "" {
				t = strings.TrimSpace(head + " 📎 " + att)
			} else {
				t = head
			}
		}
	}
	t = searchCodeFenceRe.ReplaceAllString(t, " $1 ")
	if !includeURLs {
		t = pendingImgRe.ReplaceAllString(t, " ")
		t = pendingLinkRe.ReplaceAllString(t, "$1")
	} else {
		t = searchLinkKeepURLRe.ReplaceAllString(t, "$1 ($2)")
	}
	var parts []string
	for _, l := range strings.Split(t, "\n") {
		l = searchQuoteLeadRe.ReplaceAllString(l, "")
		l = searchBulletRe.ReplaceAllString(l, "")
		l = strings.TrimSpace(mdMarks.Replace(l))
		if l != "" {
			parts = append(parts, l)
		}
	}
	if includeURLs && len(e.Options) > 0 {
		parts = append(parts, strings.Join(e.Options, " / "))
	}
	out := oneLine(strings.Join(parts, " "))
	if out == "" {
		out = oneLine(e.Text)
	}
	return out
}

func matchTermsSnippet(text string, terms [][]rune) (string, bool) {
	if text == "" {
		return "", false
	}
	orig := []rune(text)
	low := make([]rune, len(orig))
	for i, r := range orig {
		low[i] = unicode.ToLower(r)
	}
	firstIdx := -1
	for ti, tr := range terms {
		idx := runesIndexFold(low, tr)
		if idx < 0 {
			return "", false
		}
		if ti == 0 {
			firstIdx = idx
		}
	}
	if len(orig) <= searchSnippetRunes {
		return text, true
	}
	start := max(0, firstIdx-searchLeadRunes)
	end := start + searchSnippetRunes
	if end > len(orig) {
		end = len(orig)
		start = max(0, end-searchSnippetRunes)
	}
	if termEnd := firstIdx + len(terms[0]); termEnd > end && termEnd <= len(orig) {
		if len(terms[0]) >= searchSnippetRunes {
			start = firstIdx
			end = min(len(orig), firstIdx+searchSnippetRunes)
		} else {
			end = termEnd
			start = max(0, end-searchSnippetRunes)
		}
	}
	out := string(orig[start:end])
	if start > 0 {
		out = "…" + strings.TrimLeft(out, " ")
	}
	if end < len(orig) {
		out = strings.TrimRight(out, " ") + "…"
	}
	return out, true
}

func normalizeSearchScope(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", searchScopeChat:
		return searchScopeChat
	case searchScopeAll, searchScopeWorker, searchScopeTopic, searchScopeMemory, searchScopeFile:
		return strings.ToLower(strings.TrimSpace(raw))
	}
	return searchScopeChat
}

func encodeSearchCursor(offset int) string {
	if offset <= 0 {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte("o:" + strconv.Itoa(offset)))
}

func decodeSearchCursor(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if b, err := base64.RawURLEncoding.DecodeString(raw); err == nil {
		if s := strings.TrimPrefix(string(b), "o:"); s != string(b) {
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				return n
			}
		}
	}
	if n, err := strconv.Atoi(raw); err == nil && n > 0 {
		return n
	}
	return 0
}

// searchRankExpr combines weighted BM25 (title=3, meta=2, body=1) with a
// bounded recency decay and the document's boost.
func searchRankExpr() string {
	return `(-bm25(search_fts,0.0,0.0,3.0,2.0,1.0) + ` +
		strconv.FormatFloat(searchRecencyWeight, 'f', 2, 64) +
		` * (1.0 - MIN(1.0, MAX(0.0, (? - d.ts) / ` + strconv.FormatInt(searchRecencyWindowMS, 10) + `.0))) + d.boost)`
}

func searchQueryTerms(q string) [][]rune {
	terms := make([][]rune, 0, 4)
	seen := map[string]bool{}
	for _, f := range strings.Fields(q) {
		f = strings.TrimRight(f, "*")
		lr := toLowerRunes(f)
		key := string(lr)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		terms = append(terms, lr)
	}
	return terms
}

// Search is the default chat-scope entry point.
func (sp *Super) Search(thread, query string, limit int) SearchResult {
	return sp.SearchScoped(thread, query, limit, searchScopeChat, "")
}

type searchRawRow struct {
	docID     string
	kind      string
	title     string
	body      string
	meta      string
	routeJSON string
	ts        int64
	boost     float64
	rank      float64
}

// SearchScoped runs one FTS5 query over search_docs. scope=chat (or empty)
// queries one conversation thread newest-first; scope=all/worker/topic/memory/file
// rank by BM25 + recency + boost. An explicit non-empty thread under scope=all
// restricts entry hits to that thread.
func (sp *Super) SearchScoped(thread, query string, limit int, scope, cursor string) SearchResult {
	scope = normalizeSearchScope(scope)
	rawThread := strings.TrimSpace(thread)
	if scope == searchScopeChat && rawThread == "" {
		rawThread = mainThread
	}
	if limit <= 0 {
		limit = defaultSearchLimit
	} else if limit > maxSearchLimit {
		limit = maxSearchLimit
	}
	q := strings.TrimSpace(query)
	out := SearchResult{Query: q, Results: []SearchHit{}, Scope: scope}
	if q == "" || sp == nil || sp.db == nil {
		return out
	}
	match, groups := buildFTSQuery(q)
	if match == "" {
		return out
	}
	terms := searchQueryTerms(q)
	sp.waitForSearchBackfill()

	if scope == searchScopeAll || scope == searchScopeMemory {
		sp.syncMemorySearchDocs()
	}
	sp.syncPendingSearchDocs()

	var where []string
	var filterArgs []any
	switch scope {
	case searchScopeChat:
		where = append(where, "d.kind = 'entry'")
		where = append(where, "json_extract(d.route_json,'$.role') IN ('user','collie')")
		if rawThread == mainThread {
			where = append(where, "(COALESCE(json_extract(d.route_json,'$.thread'),'') = ? OR COALESCE(json_extract(d.route_json,'$.thread'),'') = '')")
			filterArgs = append(filterArgs, mainThread)
		} else {
			where = append(where, "COALESCE(json_extract(d.route_json,'$.thread'),'') = ?")
			filterArgs = append(filterArgs, rawThread)
		}
	case searchScopeAll:
		where = append(where, "(d.kind != 'entry' OR json_extract(d.route_json,'$.role') IN ('user','collie'))")
		if rawThread != "" {
			if rawThread == mainThread {
				where = append(where, "(d.kind != 'entry' OR COALESCE(json_extract(d.route_json,'$.thread'),'') = ? OR COALESCE(json_extract(d.route_json,'$.thread'),'') = '')")
				filterArgs = append(filterArgs, mainThread)
			} else {
				where = append(where, "(d.kind != 'entry' OR COALESCE(json_extract(d.route_json,'$.thread'),'') = ?)")
				filterArgs = append(filterArgs, rawThread)
			}
		}
	case searchScopeWorker:
		where = append(where, "d.kind = 'worker'")
	case searchScopeTopic:
		where = append(where, "d.kind = 'topic'")
	case searchScopeMemory:
		where = append(where, "d.kind IN ('memory','dream')")
	case searchScopeFile:
		where = append(where, "d.kind = 'file'")
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " AND " + strings.Join(where, " AND ")
	}

	countSQL := `SELECT COUNT(*) FROM search_fts JOIN search_docs d NOT INDEXED ON d.id = search_fts.rowid WHERE search_fts MATCH ?` + whereSQL
	countArgs := append([]any{match}, filterArgs...)
	count := sp.searchCount(countSQL, countArgs)
	looseFallback := false
	if count == 0 {
		for _, fb := range ftsFallbackQueries(groups) {
			if fb.query == "" || fb.query == match {
				continue
			}
			countArgs = append([]any{fb.query}, filterArgs...)
			if n := sp.searchCount(countSQL, countArgs); n > 0 {
				match, count, looseFallback = fb.query, n, fb.loose
				break
			}
		}
	}
	if count == 0 {
		return out
	}

	offset := decodeSearchCursor(cursor)
	nowMS := time.Now().UnixMilli()
	useRank := scope != searchScopeChat || looseFallback
	orderSQL := "d.ts DESC, CAST(COALESCE(json_extract(d.route_json,'$.n'), 0) AS INTEGER) DESC, d.id DESC"
	baseArgs := append([]any{match}, filterArgs...)
	if useRank {
		orderSQL = searchRankExpr() + " DESC, d.ts DESC, d.id DESC"
		baseArgs = append(baseArgs, nowMS)
	}
	pageSQL := `SELECT d.doc_id,d.kind,d.title,d.body,d.meta,d.route_json,d.ts,d.boost,
		(-bm25(search_fts,0.0,0.0,3.0,2.0,1.0)) AS rank
		FROM search_fts JOIN search_docs d NOT INDEXED ON d.id = search_fts.rowid
		WHERE search_fts MATCH ?` + whereSQL + ` ORDER BY ` + orderSQL + ` LIMIT ? OFFSET ?`

	memByID := map[string]*Entry{}
	var suppressed map[string]bool
	if scope == searchScopeChat || scope == searchScopeAll {
		memByID = sp.searchMemEntries()
		suppressed = sp.suppressedQuoteEntryDocs(match, whereSQL, filterArgs, terms, memByID)
	}
	effectiveTotal := count - len(suppressed)
	if effectiveTotal <= 0 {
		return out
	}

	var hits []SearchHit
	var hitOffsets []int
	cur := offset
	target := limit + 1
	fetchSize := limit + 1
	if fetchSize < 8 {
		fetchSize = 8
	}
	for round := 0; round < 32 && len(hits) < target; round++ {
		args := append(append([]any{}, baseArgs...), fetchSize, cur)
		rows, err := sp.searchRows(pageSQL, args)
		if err != nil {
			log.Printf("search: query: %v", err)
			return out
		}
		if len(rows) == 0 {
			break
		}
		batch, srcRows := sp.hydrateSearchRows(rows, terms, memByID, suppressed)
		for i, h := range batch {
			hits = append(hits, h)
			hitOffsets = append(hitOffsets, cur+srcRows[i])
			if len(hits) >= target {
				break
			}
		}
		cur += len(rows)
		if len(rows) < fetchSize {
			break
		}
	}

	hasMore := false
	nextOffset := cur
	if len(hits) > limit {
		hasMore = true
		nextOffset = hitOffsets[limit-1] + 1
		hits = hits[:limit]
	} else if cur < count && len(hits) == limit {
		hasMore = true
		nextOffset = cur
	}
	total := effectiveTotal
	if offset == 0 && !hasMore {
		total = len(hits)
	}
	out.Results = hits
	out.Total = total
	out.HasMore = hasMore
	if hasMore {
		out.NextCursor = encodeSearchCursor(nextOffset)
	}
	return out
}

func (sp *Super) searchDocMatches(match, whereSQL string, filterArgs []any, docID string) bool {
	var one int
	qSQL := `SELECT 1 FROM search_fts JOIN search_docs d NOT INDEXED ON d.id = search_fts.rowid WHERE search_fts MATCH ?` + whereSQL + ` AND d.doc_id = ? LIMIT 1`
	args := make([]any, 0, len(filterArgs)+2)
	args = append(args, match)
	args = append(args, filterArgs...)
	args = append(args, docID)
	return sp.db.QueryRow(qSQL, args...).Scan(&one) == nil
}

// suppressedQuoteEntryDocs identifies matched entry docs that only matched via
// quoted text (Re.Text) while their quoted parent entry also matches the same
// query and filter. Computing this globally before pagination keeps hit sets,
// totals, and cursors consistent across all page sizes.
func (sp *Super) suppressedQuoteEntryDocs(match, whereSQL string, filterArgs []any, terms [][]rune, mem map[string]*Entry) map[string]bool {
	candidates := map[string]bool{}
	qSQL := `SELECT d.doc_id FROM search_fts
		JOIN search_docs d NOT INDEXED ON d.id = search_fts.rowid
		JOIN entries en ON d.kind = 'entry' AND en.id = substr(d.doc_id, 7)
		WHERE search_fts MATCH ?` + whereSQL + ` AND CASE WHEN json_valid(en.data) THEN en.data->>'$.re.entry' IS NOT NULL ELSE 0 END`
	qArgs := append([]any{match}, filterArgs...)
	if rows, err := sp.db.Query(qSQL, qArgs...); err == nil {
		for rows.Next() {
			var docID string
			if rows.Scan(&docID) == nil && strings.HasPrefix(docID, "entry:") {
				candidates[docID] = true
			}
		}
		rows.Close()
	}
	for id, e := range mem {
		if e == nil || e.Re == nil || e.Re.Entry == "" {
			continue
		}
		docID := "entry:" + id
		if candidates[docID] {
			continue
		}
		if sp.searchDocMatches(match, whereSQL, filterArgs, docID) {
			candidates[docID] = true
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	parentMatched := map[string]bool{}
	var suppressed map[string]bool
	for docID := range candidates {
		id := strings.TrimPrefix(docID, "entry:")
		e := sp.searchLoadEntry(id, mem)
		if !searchEntryIndexable(e) || e.Re == nil || e.Re.Entry == "" || entrySelfMatches(e, terms) {
			continue
		}
		parentID := e.Re.Entry
		ok, checked := parentMatched[parentID]
		if !checked {
			parent := sp.searchLoadEntry(parentID, mem)
			ok = searchEntryIndexable(parent) && entrySelfMatches(parent, terms) &&
				sp.searchDocMatches(match, whereSQL, filterArgs, "entry:"+parentID)
			parentMatched[parentID] = ok
		}
		if ok {
			if suppressed == nil {
				suppressed = map[string]bool{}
			}
			suppressed[docID] = true
		}
	}
	return suppressed
}

func (sp *Super) searchCount(query string, args []any) int {
	var n int
	if err := sp.db.QueryRow(query, args...).Scan(&n); err != nil {
		log.Printf("search: count: %v", err)
		return 0
	}
	return n
}

func (sp *Super) searchRows(query string, args []any) ([]searchRawRow, error) {
	rows, err := sp.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []searchRawRow
	for rows.Next() {
		var r searchRawRow
		if err := rows.Scan(&r.docID, &r.kind, &r.title, &r.body, &r.meta, &r.routeJSON, &r.ts, &r.boost, &r.rank); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (sp *Super) searchMemEntries() map[string]*Entry {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return map[string]*Entry{}
	}
	out := make(map[string]*Entry, len(sp.st.Entries))
	for _, e := range sp.st.Entries {
		if e == nil || e.ID == "" {
			continue
		}
		cp := *e
		out[e.ID] = &cp
	}
	return out
}

func (sp *Super) searchLoadEntry(id string, mem map[string]*Entry) *Entry {
	if e := mem[id]; e != nil {
		return e
	}
	return loadEntryByID(sp.db, id)
}

func entrySearchSnippet(e *Entry, terms [][]rune) string {
	clean := cleanSearchText(e, false)
	if snip, ok := matchTermsSnippet(clean, terms); ok {
		return snip
	}
	full := cleanSearchText(e, true)
	if full != clean {
		if snip, ok := matchTermsSnippet(full, terms); ok {
			return snip
		}
	}
	if snip, ok := matchTermsSnippet(oneLine(e.Text), terms); ok {
		return snip
	}
	return clipSearchRunes(oneLine(clean), searchSnippetRunes)
}

func entrySelfMatches(e *Entry, terms [][]rune) bool {
	candidates := []string{cleanSearchText(e, false), cleanSearchText(e, true), oneLine(e.Text), e.Topic}
	for _, f := range e.Files {
		if f.Path != "" {
			candidates = append(candidates, f.Path)
		}
		if f.Name != "" {
			candidates = append(candidates, f.Name)
		}
	}
	for _, s := range candidates {
		if s == "" {
			continue
		}
		if _, ok := matchTermsSnippet(s, terms); ok {
			return true
		}
		if termsBigramMatch(s, terms) {
			return true
		}
	}
	return false
}

func cjkRuns(rs []rune) [][]rune {
	var out [][]rune
	for i := 0; i < len(rs); {
		if !isCJKRune(rs[i]) {
			i++
			continue
		}
		j := i
		for j < len(rs) && isCJKRune(rs[j]) {
			j++
		}
		out = append(out, rs[i:j])
		i = j
	}
	return out
}

func termsBigramMatch(text string, terms [][]rune) bool {
	low := toLowerRunes(text)
	sawCJK := false
	for _, term := range terms {
		runs := cjkRuns(term)
		if len(runs) == 0 {
			continue
		}
		sawCJK = true
		matched := false
		for _, run := range runs {
			if len(run) == 1 {
				if runesIndexFold(low, run) >= 0 {
					matched = true
					break
				}
				continue
			}
			for i := 0; i+1 < len(run); i++ {
				if runesIndexFold(low, run[i:i+2]) >= 0 {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			return false
		}
	}
	return sawCJK
}

func bodySearchSnippet(body string, terms [][]rune) string {
	clean := oneLine(body)
	if snip, ok := matchTermsSnippet(clean, terms); ok {
		return snip
	}
	return clipSearchRunes(clean, searchSnippetRunes)
}

func (sp *Super) hydrateSearchRows(rows []searchRawRow, terms [][]rune, mem map[string]*Entry, suppressed map[string]bool) ([]SearchHit, []int) {
	out := make([]SearchHit, 0, len(rows))
	srcRows := make([]int, 0, len(rows))
	for rowIdx, r := range rows {
		if suppressed[r.docID] {
			continue
		}
		var route map[string]any
		_ = json.Unmarshal([]byte(r.routeJSON), &route)
		at := time.UnixMilli(r.ts)
		switch r.kind {
		case searchKindEntry:
			id := strings.TrimPrefix(r.docID, "entry:")
			e := sp.searchLoadEntry(id, mem)
			if !searchEntryIndexable(e) {
				continue
			}
			hit := SearchHit{
				ID:      e.ID,
				Role:    e.Role,
				At:      e.At,
				Snippet: entrySearchSnippet(e, terms),
				Topic:   strings.TrimSpace(e.Topic),
				Kind:    searchKindEntry,
				Title:   strings.TrimSpace(e.Topic),
				Thread:  e.Thread,
				Score:   r.rank + r.boost,
			}
			if r.routeJSON != "" && json.Valid([]byte(r.routeJSON)) {
				hit.Route = json.RawMessage(r.routeJSON)
			}
			out = append(out, hit)
			srcRows = append(srcRows, rowIdx)
		case searchKindWorker, searchKindTopic, searchKindMemory, searchKindDream, searchKindFile:
			hit := SearchHit{
				ID:      r.docID,
				At:      at,
				Snippet: bodySearchSnippet(r.body, terms),
				Kind:    r.kind,
				Title:   r.title,
				Score:   r.rank + r.boost,
			}
			if route != nil {
				if v, ok := route["worker"].(string); ok && v != "" {
					hit.ID = v
				}
				if v, ok := route["thread"].(string); ok {
					hit.Thread = v
				}
				if r.kind == searchKindTopic {
					if v, ok := route["topic"].(string); ok && v != "" {
						hit.ID = v
					} else if v, ok := route["thread"].(string); ok && v != "" {
						hit.ID = v
					}
				}
				if v, ok := route["path"].(string); ok && (r.kind == searchKindMemory || r.kind == searchKindDream || r.kind == searchKindFile) {
					hit.ID = v
					if r.kind == searchKindFile {
						hit.Snippet = bodySearchSnippet(v, terms)
					}
				}
			}
			if r.routeJSON != "" && json.Valid([]byte(r.routeJSON)) {
				hit.Route = json.RawMessage(r.routeJSON)
			}
			out = append(out, hit)
			srcRows = append(srcRows, rowIdx)
		}
	}
	return out, srcRows
}

// ---------------------------------------------------------------- access isolation

// authorizeSuperSearch enforces caller isolation on GET /api/super/search:
// browsers and local hub sessions are allowed; paired nodes must identify a
// live Router or trusted main-chat worker pane; external, restricted, ended,
// or unrecognized panes are rejected with 403.
func (s *Server) authorizeSuperSearch(w http.ResponseWriter, r *http.Request) bool {
	pane := strings.TrimSpace(r.URL.Query().Get("pane"))
	if pane == "" {
		pane = strings.TrimSpace(r.Header.Get("X-Collie-Pane"))
	}
	master, device := s.identity(r)
	if pane == "" {
		if master || (device != nil && device.Kind == "browser") {
			return true
		}
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "需要受信任的会话上下文才能检索历史与记忆"})
		return false
	}
	who, external, isWorker := s.classifyPaneCaller(r, pane, false)
	if who == "" || external {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "当前会话无权检索历史与记忆"})
		return false
	}
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if isWorker {
		if sp.workerSearchBlockedLocked(sp.st.Workers[who]) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "受限或外部会话无权检索历史与记忆"})
			return false
		}
		return true
	}
	if who == routerName && sp.routerSearchBlockedLocked() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "当前外部会话回合无权检索私人历史与记忆"})
		return false
	}
	return true
}

func (sp *Super) workerSearchBlockedLocked(w *Worker) bool {
	if w == nil || w.Ended {
		return true
	}
	if w.Restricted || w.Conv != "" || w.LarkRequestTrigger != "" || w.DraftTrigger != "" {
		return true
	}
	if strings.HasPrefix(w.Thread, extThreadPrefix) || strings.HasPrefix(w.Thread, draftThreadPrefix) {
		return true
	}
	return sp.workerOnExternalLocked(w, false)
}

func (sp *Super) routerSearchBlockedLocked() bool {
	if sp.routerOnExternalLocked(false) {
		return true
	}
	triggers := sp.routerUnsettledTriggersLocked()
	if len(triggers) == 0 {
		return false
	}
	for _, id := range triggers {
		t, err := sp.deliveryTriggerLocked(id)
		if err != nil {
			return true
		}
		if t == nil {
			continue
		}
		if strings.HasPrefix(t.Thread, draftThreadPrefix) || isLarkSource(t.Source) || t.LarkRequestTrigger != "" {
			return true
		}
	}
	return false
}
