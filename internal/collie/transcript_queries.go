package collie

import (
	"context"
	"net/http"
)

// transcriptQuery is a lightweight pointer to a user turn outside the loaded view.
type transcriptQuery struct {
	At   int64  `json:"at"`
	Text string `json:"text"`
}

type transcriptQueryPage struct {
	Queries    []transcriptQuery `json:"queries"`
	Generation string            `json:"generation"`
}

func compactQueryPreview(text string) string {
	text = oneLine(text)
	const limit = 160
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit-1]) + "…"
}

func readEarlierQueries(ctx context.Context, path, format string, before int64, ordinary bool, cwd ...string) ([]transcriptQuery, error) {
	msgs, _, err := readEarlier(ctx, path, format, before, earlierPage, ordinary, cwd...)
	if err != nil {
		return nil, err
	}
	queries := make([]transcriptQuery, 0)
	for _, msg := range msgs {
		if msg.Kind != "user" || msg.compact {
			continue
		}
		text := compactQueryPreview(msg.Text)
		if text != "" {
			queries = append(queries, transcriptQuery{At: msg.at, Text: text})
		}
	}
	return queries, nil
}

func writeQueryEarlier(w http.ResponseWriter, r *http.Request, path, format string, before int64, ordinary bool, generation string, cwd ...string) {
	queries, err := readEarlierQueries(r.Context(), path, format, before, ordinary, cwd...)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "读取更早的消息失败"})
		return
	}
	if sourceGeneration(path, format) != generation {
		writeJSON(w, 409, map[string]string{"error": "会话记录已变化"})
		return
	}
	writeJSON(w, 200, transcriptQueryPage{Queries: queries, Generation: generation})
}

func hasInitialUserTurns(msgs []*Message) bool {
	users := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Kind == "user" && !msgs[i].compact && !msgs[i].wbHidden {
			users++
			if users == minInitialUserTurns {
				return true
			}
		}
	}
	return false
}
