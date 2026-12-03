package collie

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	convReplyRetries = 3
	convReplyWait    = 500 * time.Millisecond
)

func (sp *Super) notifyConvError(w *Worker, text string) {
	log.Printf("worker %s: %s", w.Name, text)
	sp.mu.Lock()
	sp.addEntryLocked("event", mainThread, text, w.Name, "error")
	sp.mu.Unlock()
}

// convLastReply reads a dedicated worker's last message, retrying briefly
// when the transcript isn't indexed yet (e.g. Codex writing session_index.jsonl
// right after task_complete).
func (sp *Super) convLastReply(ctx context.Context, w *Worker, trigger string) string {
	for i := 0; ; i++ {
		if text := sp.lastReply(ctx, w, 0, false, trigger); text != "" {
			return text
		}
		if i >= convReplyRetries || sp.workerAgentError(ctx, w, "") != "" {
			return ""
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(convReplyWait):
		}
	}
}

func (sp *Super) lastAssistant(ctx context.Context, w *Worker) string {
	return sp.lastReply(ctx, w, 1200, true, "")
}

// lastReply is w's last message, clipped to most runes (0: all of it). With
// screen, the bottom of its screen stands in when its transcript can't be
// found; without, that is "".
func (sp *Super) lastReply(ctx context.Context, w *Worker, most int, screen bool, trigger string) string {
	cut := func(s string) string {
		if most > 0 {
			return clip(s, most)
		}
		return s
	}
	if pane, machine := split(w.PaneID); machine != "" {
		// Its transcript lives on that computer: ask its node.
		if c, err := sp.s.herdr.Client(machine); err == nil {
			q := url.Values{}
			if !screen {
				q.Set("screen", "0")
			}
			if w.Session != "" {
				q.Set("session", w.Session)
			}
			if trigger != "" {
				q.Set("trigger", trigger)
			}
			u := "http://node/api/panes/" + url.PathEscape(pane) + "/last"
			if encoded := q.Encode(); encoded != "" {
				u += "?" + encoded
			}
			req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
			if resp, err := c.Do(req); err == nil {
				var out struct {
					Text    string          `json:"text"`
					Trigger json.RawMessage `json:"trigger"`
				}
				decodeErr := json.NewDecoder(resp.Body).Decode(&out)
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK && decodeErr == nil && out.Text != "" {
					if trigger == "" {
						return cut(out.Text)
					}
					if out.Trigger == nil {
						if w.Conv != "" && strings.HasPrefix(w.Thread, larkSource+":doc:") {
							return ""
						}
						log.Printf("worker %s: node %s returned a legacy reply without request verification", w.Name, machine)
						return cut(out.Text)
					}
					var confirmed string
					if err := json.Unmarshal(out.Trigger, &confirmed); err == nil && confirmed == trigger {
						return cut(out.Text)
					}
				}
			}
		}
	} else if w.PaneID != "" {
		var info struct {
			Agent agentDetail `json:"agent"`
		}
		if sp.s.herdr.Call(ctx, "agent.get", map[string]any{"target": w.PaneID}, &info) == nil {
			if info.Agent.Session == nil && w.Session != "" {
				info.Agent.Session = &agentSession{Kind: "id", Value: w.Session}
			}
			if tr := sp.s.transcriptFor(w.Name, w.PaneID, info.Agent, sp.transcripts); tr != nil {
				tr.update()
				if trigger != "" {
					return cut(tr.replyForTrigger(trigger))
				}
				return cut(latestAssistant(tr.view()))
			}
		}
		if !screen {
			return ""
		}
		if res, err := sp.s.herdr.Read(ctx, w.PaneID, "detection", "text", 0); err == nil {
			return tailLines(res.Text, 14)
		}
	}
	if !screen {
		return ""
	}
	return "(no output captured)"
}
