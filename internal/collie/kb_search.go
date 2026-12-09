package collie

import (
	"context"
	"strings"
	"unicode/utf8"
)

// kbSearchHit is one sanitized search result handed to a browser or agent.
type kbSearchHit struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Snippet   string `json:"snippet"`
	Source    string `json:"source,omitempty"`
	UpdatedAt int64  `json:"updated_at"`
}

// kbSearch runs a full-text query against the KB index. Internal callers read
// the kb kind; external callers are forced onto the sanitized kb_public kind,
// so a word that only exists in private raw material can never match.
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
	// The optional object-kind filter is carried in the route JSON at index
	// time and applies inside whichever index (internal or sanitized) the
	// caller is allowed to reach.
	sqlQ := `SELECT d.doc_id, d.kind, d.title, d.body, d.meta, d.ts
		FROM search_fts JOIN search_docs d NOT INDEXED ON d.id = search_fts.rowid
		WHERE search_fts MATCH ? AND d.kind = ?
		AND NOT EXISTS (
			SELECT 1 FROM kb_objects o WHERE o.status=?
			AND (d.doc_id LIKE '%:' || o.object_id OR d.doc_id LIKE '%:' || o.object_id || ':m:%')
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
	for rows.Next() {
		var docID, docKind, title, body, meta string
		var ts int64
		if err := rows.Scan(&docID, &docKind, &title, &body, &meta, &ts); err != nil {
			return nil, err
		}
		out = append(out, kbSearchHit{
			ID:        strings.TrimPrefix(strings.TrimPrefix(docID, "kbpub:"), "kb:"),
			Kind:      docKind,
			Title:     title,
			Snippet:   kbSnippet(body, q),
			Source:    meta,
			UpdatedAt: ts,
		})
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
