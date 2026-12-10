package collie

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// kbSearchHit is one sanitized search result handed to a browser or agent.
// ID is always the real kb_objects.object_id (parsed from route JSON), so the
// value can be fed straight back into `kb show`; DocID is the internal index
// id and is exposed separately for debugging only.
type kbSearchHit struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Snippet   string `json:"snippet"`
	Source    string `json:"source,omitempty"`
	DocID     string `json:"doc_id,omitempty"`
	UpdatedAt int64  `json:"updated_at"`
}

// kbDocRoute is the route payload embedded in every KB search document.
type kbDocRoute struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Source string `json:"source"`
}

// kbSearch runs a full-text query against the KB index. Internal callers read
// the kb kind; external callers are forced onto the sanitized kb_public kind,
// so a word that only exists in private raw material can never match.
// Per-message documents are deduplicated to their owning object so the caller
// always receives IDs that resolve via `kb show`.
func (sp *Super) kbSearch(_ context.Context, query, kind string, limit int, external bool) ([]kbSearchHit, error) {
	if limit <= 0 || limit > kbSearchDefaultLimit {
		limit = kbSearchDefaultLimit
	}
	wantKind := searchKindKB
	if external {
		wantKind = searchKindKBPublic
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return []kbSearchHit{}, nil
	}
	match, _ := buildFTSQuery(q)
	if match == "" {
		return []kbSearchHit{}, nil
	}
	// Object-level dedup happens inside SQL: the correlated max-ts predicate
	// keeps only the newest document per route object id, so the LIMIT counts
	// objects rather than per-message rows. A single FTS MATCH drives the query
	// and bm25 stays in its owning statement; the Go-side map remains as
	// defense in depth.
	sqlQ := `SELECT d.doc_id, d.kind, d.title, d.body, d.meta, d.ts, d.route_json
		FROM search_fts JOIN search_docs d NOT INDEXED ON d.id = search_fts.rowid
		WHERE search_fts MATCH ? AND d.kind = ?
		AND COALESCE(json_extract(d.route_json, '$.id'), '') NOT IN (
			SELECT object_id FROM kb_objects WHERE status=?
		)
		AND d.ts = (
			SELECT COALESCE(MAX(d2.ts), 0) FROM search_docs d2
			WHERE d2.kind = d.kind
			AND json_extract(d2.route_json, '$.id') = json_extract(d.route_json, '$.id')
		)`
	args := []any{match, wantKind, kbObjectTrashed}
	if kind != "" {
		sqlQ += ` AND json_extract(d.route_json, '$.kind') = ?`
		args = append(args, kind)
	}
	sqlQ += ` ORDER BY (-bm25(search_fts,0.0,0.0,3.0,2.0,1.0)) DESC, d.ts DESC LIMIT ?`
	args = append(args, limit)
	rows, err := sp.db.Query(sqlQ, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []kbSearchHit{}
	seenObjects := map[string]bool{}
	for rows.Next() {
		var docID, docKind, title, body, meta, routeJSON string
		var ts int64
		if err := rows.Scan(&docID, &docKind, &title, &body, &meta, &ts, &routeJSON); err != nil {
			return nil, err
		}
		var route kbDocRoute
		if err := json.Unmarshal([]byte(routeJSON), &route); err != nil || route.ID == "" {
			// A doc without a resolvable object cannot satisfy show; skip it
			// rather than returning an ID that 404s.
			continue
		}
		if seenObjects[route.ID] {
			continue // collapse per-message docs to one object-level hit
		}
		seenObjects[route.ID] = true
		out = append(out, kbSearchHit{
			ID:        route.ID,
			Kind:      route.Kind,
			Title:     title,
			Snippet:   kbSnippet(body, q),
			Source:    meta,
			DocID:     docID,
			UpdatedAt: ts,
		})
		if len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

// kbSnippet clips a body around the first matched term for a quiet preview.
// All positioning happens in rune space: strings.Index returns a byte offset,
// and feeding it straight into a []rune slice panics on multi-byte text.
func kbSnippet(body, query string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	const maxRunes = 140
	runes := []rune(body)
	if len(runes) <= maxRunes {
		return body
	}
	start := 0
	if fields := strings.Fields(query); len(fields) > 0 {
		low := strings.ToLower(body)
		if byteIdx := strings.Index(low, strings.ToLower(fields[0])); byteIdx >= 0 {
			runeIdx := utf8.RuneCountInString(low[:byteIdx])
			start = max(0, runeIdx-30)
		}
	}
	end := min(len(runes), start+maxRunes)
	return string(runes[start:end])
}
