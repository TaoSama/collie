package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type promptEventCursor struct {
	Generation string `json:"generation"`
	Offset     int64  `json:"offset"`
}

type promptEventResult struct {
	Cursor promptEventCursor `json:"cursor"`
	Found  []string          `json:"found_events"` // nil only on a reply from a node without batch support
}

func (s *Server) promptEvents(ctx context.Context, pane string, ids []string, mark promptEventCursor) promptEventResult {
	if local, machine := split(pane); machine != "" {
		c, err := s.herdr.Client(machine)
		if err != nil {
			return promptEventResult{Found: []string{}}
		}
		q := url.Values{
			"event": ids, "generation": {mark.Generation}, "since": {strconv.FormatInt(mark.Offset, 10)},
		}
		path := "/api/panes/" + url.PathEscape(local) + "/logged?" + q.Encode()
		var out promptEventResult
		if nodeJSON(ctx, c, "GET", path, nil, &out) != nil {
			return promptEventResult{Found: []string{}}
		}
		return out
	}
	return logPromptEvents(s.promptLogPath(ctx, pane), ids, mark)
}

func (s *Server) promptEventBaseline(ctx context.Context, pane, id string) (promptEventCursor, bool) {
	ctx, cancel := context.WithTimeout(ctx, promptLogWait)
	defer cancel()
	if local, machine := split(pane); machine != "" {
		c, err := s.herdr.Client(machine)
		if err != nil {
			return promptEventCursor{}, false
		}
		q := url.Values{"event": {id}, "generation": {""}, "since": {"0"}}
		path := "/api/panes/" + url.PathEscape(local) + "/logged?" + q.Encode()
		var out promptEventResult
		if nodeJSON(ctx, c, "GET", path, nil, &out) != nil || out.Found == nil {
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
	path := s.promptLogPathFor(ctx, pane, info.Agent)
	if path == "" {
		return promptEventCursor{}, true
	}
	res := logPromptEvents(path, []string{id}, promptEventCursor{})
	if res.Cursor.Generation != "" {
		return res.Cursor, true
	}
	fi, err := os.Stat(path)
	return promptEventCursor{}, err == nil && fi.Size() == 0
}

// logPromptEvents reads one tail for all requested IDs. The next read resumes
// at the last complete line unless the log changed or shrank.
func logPromptEvents(path string, ids []string, mark promptEventCursor) promptEventResult {
	result := promptEventResult{Found: []string{}}
	if path == "" {
		return result
	}
	f, err := os.Open(path)
	if err != nil {
		return result
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return result
	}
	generation := transcriptGeneration(path, f, info)
	since := mark.Offset
	if generation == "" || generation != mark.Generation || since < max(0, info.Size()-promptLogTail) || since > info.Size() {
		since = -promptLogTail
	}
	b, since, err := readPromptLog(f, info.Size(), since)
	if err != nil {
		return result
	}
	end := bytes.LastIndexByte(b, '\n') + 1
	if end > 0 || since == 0 {
		result.Cursor = promptEventCursor{generation, since + int64(end)}
	}

	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	for line := range bytes.SplitSeq(b, []byte{'\n'}) {
		if !bytes.Contains(line, []byte(`\n#t`)) {
			continue
		}
		_, text, _ := strings.Cut(eventLogText(line), "\n#")
		for part := range strings.SplitSeq(text, "\n#") {
			if id, _, ok := strings.Cut(part, " · "); ok && want[id] {
				result.Found = append(result.Found, id)
				delete(want, id)
			}
		}
		if len(want) == 0 {
			break
		}
	}
	return result
}
