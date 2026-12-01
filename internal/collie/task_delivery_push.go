package collie

import (
	"bufio"
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const deliveryTranscriptLimit = 8 << 20

type deliveryPush struct {
	Dir, Repo, Branch, Head string
	Started, Finished       time.Time
}

type deliveryPushCall struct {
	dir string
	at  time.Time
}

var deliveryPushCommand = regexp.MustCompile(`^git[ \t]+(?:-C[ \t]+(?:"([^"]+)"|'([^']+)'|([^ \t]+))[ \t]+)?push(?:[ \t]|$)`)
var deliveryPushResult = regexp.MustCompile(`^(?:[[:space:]]*\*[[:space:]]+\[new branch\]|[[:space:]+]*[0-9a-f]{7,64}\.{2,3}([0-9a-f]{7,64}))[[:space:]]+\S+[[:space:]]+->[[:space:]]+(\S+)[[:space:]]*$`)
var deliveryExitSuccess = regexp.MustCompile(`(?m)^Process exited with code 0\r?$`)

func deliveryPushDir(command, cwd string) string {
	match := deliveryPushCommand.FindStringSubmatch(strings.TrimSpace(command))
	if match == nil || !filepath.IsAbs(cwd) {
		return ""
	}
	for _, dir := range match[1:] {
		if dir != "" {
			if filepath.IsAbs(dir) {
				return filepath.Clean(dir)
			}
			return filepath.Join(cwd, dir)
		}
	}
	return filepath.Clean(cwd)
}

func deliveryResultPushes(call deliveryPushCall, finished time.Time, output string) []deliveryPush {
	if finished.Before(call.at) || call.dir == "" {
		return nil
	}
	var pushes []deliveryPush
	var repo string
	for line := range strings.SplitSeq(output, "\n") {
		if remote, ok := strings.CutPrefix(line, "To "); ok {
			repo = deliveryGitHubRepo(remote)
		} else if match := deliveryPushResult.FindStringSubmatch(line); repo != "" && match != nil {
			pushes = append(pushes, deliveryPush{call.dir, repo, match[2], match[1], call.at, finished})
		}
	}
	return pushes
}

func (s *Server) deliveryPushes(ctx context.Context, req taskDeliveryRequest, cwd string) []deliveryPush {
	if req.Since.IsZero() || req.Session == "" || (req.Kind != "claude" && req.Kind != "codex") {
		return nil
	}
	path, format := s.findTranscript(req.Kind, "id", req.Session, "", cwd)
	if path == "" {
		return nil
	}
	f, release, err := openTranscript(ctx, path, format, nil)
	if err != nil {
		return nil
	}
	defer release()
	fi, err := f.Stat()
	if err != nil {
		return nil
	}
	offset := max(0, fi.Size()-deliveryTranscriptLimit)
	if _, err := f.Seek(offset, 0); err != nil {
		return nil
	}
	lines := bufio.NewScanner(f)
	lines.Buffer(make([]byte, 64<<10), deliveryTranscriptLimit)
	if offset > 0 {
		lines.Scan() // may start within a record
	}

	// Use the conversation parser's privacy boundary before considering raw
	// tool results, which retain the shell output omitted by the display.
	tr := newTranscript(path, format)
	tr.ordinary = true
	tr.wbTurn = offset > 0
	calls := map[string]deliveryPushCall{}
	var pushes []deliveryPush
	for lines.Scan() && ctx.Err() == nil {
		line := lines.Bytes()
		tr.line(line)
		if tr.wbTurn {
			clear(calls)
			continue
		}
		pushes = append(pushes, deliveryPushLine(line, format, cwd, req.Since, calls)...)
	}
	if lines.Err() != nil || ctx.Err() != nil {
		return nil
	}
	return pushes
}

type deliveryShellArgs struct {
	Command string `json:"command"`
	Cmd     string `json:"cmd"`
	Workdir string `json:"workdir"`
}

func deliveryPushLine(line []byte, format, cwd string, since time.Time, calls map[string]deliveryPushCall) []deliveryPush {
	var entry struct {
		Type      string    `json:"type"`
		At        time.Time `json:"timestamp"`
		Cwd       string    `json:"cwd"`
		Sidechain bool      `json:"isSidechain"`
		Metadata  struct {
			Compaction bool `json:"compaction_output"`
		} `json:"metadata"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Payload struct {
			Type      string `json:"type"`
			Name      string `json:"name"`
			ID        string `json:"call_id"`
			Arguments string `json:"arguments"`
			Output    string `json:"output"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &entry) != nil || entry.At.Before(since) || entry.Sidechain || entry.Metadata.Compaction {
		return nil
	}
	if format == "codex" {
		p := entry.Payload
		if entry.Type != "response_item" || p.ID == "" {
			return nil
		}
		if p.Type == "function_call" && p.Name == "exec_command" {
			var args deliveryShellArgs
			if json.Unmarshal([]byte(p.Arguments), &args) == nil {
				if args.Workdir != "" {
					cwd = args.Workdir
				}
				if dir := deliveryPushDir(args.Cmd, cwd); dir != "" {
					calls[p.ID] = deliveryPushCall{dir, entry.At}
				}
			}
		} else if p.Type == "function_call_output" {
			call := calls[p.ID]
			delete(calls, p.ID)
			if deliveryExitSuccess.MatchString(p.Output) {
				return deliveryResultPushes(call, entry.At, p.Output)
			}
		}
		return nil
	}
	if entry.Type != "assistant" && entry.Type != "user" {
		return nil
	}
	var blocks []struct {
		Type    string            `json:"type"`
		ID      string            `json:"id"`
		CallID  string            `json:"tool_use_id"`
		Name    string            `json:"name"`
		Error   bool              `json:"is_error"`
		Input   deliveryShellArgs `json:"input"`
		Content json.RawMessage   `json:"content"`
	}
	if json.Unmarshal(entry.Message.Content, &blocks) != nil {
		return nil
	}
	if entry.Cwd != "" {
		cwd = entry.Cwd
	}
	var pushes []deliveryPush
	for _, block := range blocks {
		switch {
		case entry.Type == "assistant" && block.Type == "tool_use" && block.Name == "Bash" && block.ID != "":
			if dir := deliveryPushDir(block.Input.Command, cwd); dir != "" {
				calls[block.ID] = deliveryPushCall{dir, entry.At}
			}
		case entry.Type == "user" && block.Type == "tool_result":
			call := calls[block.CallID]
			delete(calls, block.CallID)
			if !block.Error && call.dir != "" {
				pushes = append(pushes, deliveryResultPushes(call, entry.At, textOf(block.Content))...)
			}
		}
	}
	return pushes
}
