package collie

import (
	"context"
	"strings"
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
	if kind != "" && !external {
		// An optional subtype filter still stays inside the internal kind.
		wantKind = searchKindKB
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return []kbSearchHit{}, nil
	}
	match, _ := buildFTSQuery(q)
	if match == "" {
		return []kbSearchHit{}, nil
	}
	rows, err := sp.db.Query(`SELECT d.doc_id, d.kind, d.title, d.body, d.meta, d.ts
		FROM search_fts JOIN search_docs d NOT INDEXED ON d.id = search_fts.rowid
		WHERE search_fts MATCH ? AND d.kind = ?
		ORDER BY (-bm25(search_fts,0.0,0.0,3.0,2.0,1.0)) DESC, d.ts DESC LIMIT ?`,
		match, wantKind, limit)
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
	low := strings.ToLower(body)
	idx := strings.Index(low, strings.ToLower(strings.Fields(query)[0]))
	start := 0
	if idx > 0 {
		start = max(0, idx-30)
	}
	end := min(len(runes), start+maxRunes)
	return string(runes[start:end])
}
