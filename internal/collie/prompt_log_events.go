package collie

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type promptEventCursor struct {
	Generation string `json:"generation"`
	Offset     int64  `json:"offset"`
	Anchor     string `json:"anchor,omitempty"`
	Nonce      string `json:"nonce,omitempty"`
}

type promptEventResult struct {
	Cursor promptEventCursor `json:"cursor"`
	Found  []string          `json:"found_events"` // nil only on a reply from a node without batch support
	Strict bool              `json:"strict,omitempty"`
	Broken bool              `json:"broken,omitempty"`
}

func retryNonce() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func retryMarker(nonce string) string {
	if nonce == "" {
		return ""
	}
	return "[retry:" + nonce + "]"
}

func withRetryNonce(text, id, nonce string) string {
	if nonce == "" || id == "" {
		return text
	}
	prefix := "\n#" + id + " · "
	at := strings.Index(text, prefix)
	if at < 0 {
		return text
	}
	end := strings.IndexByte(text[at+len(prefix):], '\n')
	if end < 0 {
		return text + " · " + retryMarker(nonce)
	}
	cut := at + len(prefix) + end
	return text[:cut] + " · " + retryMarker(nonce) + text[cut:]
}

func (s *Server) promptEvents(ctx context.Context, pane string, ids []string, mark promptEventCursor) promptEventResult {
	return s.promptEventsWithMode(ctx, pane, ids, mark, false)
}

func (s *Server) promptEventsWithMode(ctx context.Context, pane string, ids []string, mark promptEventCursor, strict bool) promptEventResult {
	if local, machine := split(pane); machine != "" {
		c, err := s.herdr.Client(machine)
		if err != nil {
			return promptEventResult{Found: []string{}}
		}
		q := url.Values{
			"event": ids, "generation": {mark.Generation}, "since": {strconv.FormatInt(mark.Offset, 10)},
		}
		if mark.Anchor != "" {
			q.Set("anchor", mark.Anchor)
		}
		if mark.Nonce != "" {
			q.Set("nonce", mark.Nonce)
		}
		if strict {
			q.Set("strict", "1")
		}
		path := "/api/panes/" + url.PathEscape(local) + "/logged?" + q.Encode()
		var out promptEventResult
		if nodeJSON(ctx, c, "GET", path, nil, &out) != nil {
			return promptEventResult{Found: []string{}}
		}
		if strict && !out.Strict {
			return promptEventResult{Found: []string{}}
		}
		return out
	}
	if strict {
		var info struct {
			Agent agentDetail `json:"agent"`
		}
		raw, err := s.herdr.local.conn.call(ctx, "agent.get", map[string]any{"target": pane})
		if err != nil || json.Unmarshal(raw, &info) != nil {
			return promptEventResult{Found: []string{}}
		}
		return logPromptEventsWithMode(s.promptLogPathFor(ctx, pane, info.Agent), ids, mark, true)
	}
	return logPromptEventsWithMode(s.promptLogPath(ctx, pane), ids, mark, false)
}

func (s *Server) promptEventBaseline(ctx context.Context, pane, id string) (promptEventCursor, bool) {
	ctx, cancel := context.WithTimeout(ctx, promptLogWait)
	defer cancel()
	if local, machine := split(pane); machine != "" {
		c, err := s.herdr.Client(machine)
		if err != nil {
			return promptEventCursor{}, false
		}
		q := url.Values{"event": {id}, "baseline": {"1"}}
		path := "/api/panes/" + url.PathEscape(local) + "/logged?" + q.Encode()
		var out struct {
			Cursor promptEventCursor `json:"cursor"`
			OK     bool              `json:"baseline_ok"`
		}
		if nodeJSON(ctx, c, "GET", path, nil, &out) != nil || !out.OK {
			return promptEventCursor{}, false
		}
		return out.Cursor, true
	}
	var info struct {
		Agent agentDetail `json:"agent"`
	}
	raw, err := s.herdr.local.conn.call(ctx, "agent.get", map[string]any{"target": pane})
	if err != nil || json.Unmarshal(raw, &info) != nil {
		return promptEventCursor{}, false
	}
	return promptLogBaseline(s.promptLogPathFor(ctx, pane, info.Agent))
}

func promptLogGeneration(path string, f *os.File, fi os.FileInfo, match string) string {
	if strings.HasPrefix(match, "file:") {
		return "file:" + sha256Hex(transcriptFileKey(path, fi))
	}
	if gen := transcriptGeneration(path, f, fi); gen != "" {
		return gen
	}
	return "file:" + sha256Hex(transcriptFileKey(path, fi))
}

// promptLogBaseline captures a verifiable file identity and boundary anchor for
// an existing log file (including an empty file) so retries never fall back to
// unanchored tail scans.
func promptLogBaseline(path string) (promptEventCursor, bool) {
	if path == "" {
		return promptEventCursor{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return promptEventCursor{}, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return promptEventCursor{}, false
	}
	gen := promptLogGeneration(path, f, fi, "")
	anchor := deliveryCursorAnchor(f, fi.Size())
	if gen == "" || anchor == "" {
		return promptEventCursor{}, false
	}
	return promptEventCursor{Generation: gen, Offset: fi.Size(), Anchor: anchor}, true
}

// logPromptEvents reads one tail for all requested IDs. The next read resumes
// at the last complete line unless the log changed or shrank.
func logPromptEvents(path string, ids []string, mark promptEventCursor) promptEventResult {
	return logPromptEventsWithMode(path, ids, mark, false)
}

// logPromptEventsWithMode restricts reads to bytes strictly past mark when
// strict is true, verifying both file identity and the boundary bytes at mark
// so retries stay uncertain if the log rotated, shrank, or was rewritten.
func logPromptEventsWithMode(path string, ids []string, mark promptEventCursor, strict bool) promptEventResult {
	result := promptEventResult{Found: []string{}, Strict: strict}
	if strict && (mark.Generation == "" || mark.Anchor == "" || mark.Nonce == "") {
		result.Broken = true
		return result
	}
	if path == "" {
		if strict {
			result.Broken = true
		}
		return result
	}
	f, err := os.Open(path)
	if err != nil {
		if strict && errors.Is(err, os.ErrNotExist) {
			result.Broken = true
		}
		return result
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return result
	}
	generation := transcriptGeneration(path, f, info)
	if strict {
		generation = promptLogGeneration(path, f, info, mark.Generation)
	}
	since := mark.Offset
	aligned := generation != "" && generation == mark.Generation && since >= max(0, info.Size()-promptLogTail) && since <= info.Size()
	if aligned && strict {
		aligned = deliveryCursorAnchor(f, since) == mark.Anchor
	}
	if !aligned {
		if strict {
			result.Broken = true
			return result
		}
		since = -promptLogTail
	}
	b, since, err := readPromptLog(f, info.Size(), since)
	if err != nil {
		return result
	}
	end := bytes.LastIndexByte(b, '\n') + 1
	if end > 0 || since == 0 {
		next := since + int64(end)
		result.Cursor = promptEventCursor{Generation: generation, Offset: next}
		if strict {
			result.Cursor.Anchor = deliveryCursorAnchor(f, next)
			result.Cursor.Nonce = mark.Nonce
		}
	} else if aligned {
		result.Cursor = promptEventCursor{Generation: generation, Offset: since}
		if strict {
			result.Cursor.Anchor = deliveryCursorAnchor(f, since)
			result.Cursor.Nonce = mark.Nonce
		}
	}

	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	marker := ""
	if strict {
		marker = retryMarker(mark.Nonce)
	}
	for line := range bytes.SplitSeq(b, []byte{'\n'}) {
		if !bytes.Contains(line, []byte(`\n#t`)) {
			continue
		}
		_, text, _ := strings.Cut(eventLogText(line), "\n#")
		for part := range strings.SplitSeq(text, "\n#") {
			id, rest, ok := strings.Cut(part, " · ")
			if !ok || !want[id] {
				continue
			}
			if marker != "" {
				header, _, _ := strings.Cut(rest, "\n")
				if !strings.Contains(header, marker) {
					continue
				}
			}
			result.Found = append(result.Found, id)
			delete(want, id)
		}
		if len(want) == 0 {
			break
		}
	}
	return result
}
