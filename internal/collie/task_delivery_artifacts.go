package collie

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const maxDeliveryArtifacts = 50

type deliveryArtifact struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type deliveryArtifactCall struct {
	cwd, tool string
	paths     []string
	started   time.Time
}

type deliveryArtifacts struct {
	server *Server
	calls  map[string]deliveryArtifactCall
	seen   map[string]bool
	items  []deliveryArtifact
}

var deliveryFileLink = regexp.MustCompile(`\[[^\]\n]+\]\((<[^>\n]+>|[^)\n]+)\)`)
var deliveryInlinePath = regexp.MustCompile("\x60((?:file://|~/|/)[^\x60\n]+)\x60")
var deliveryFileLocation = regexp.MustCompile(`(?::[0-9]+(?::[0-9]+)?|#L[0-9]+(?:-L?[0-9]+)?)$`)

func (a *deliveryArtifacts) add(cwd, path string) {
	a.addFile(cwd, path, time.Time{})
}

func (a *deliveryArtifacts) addFile(cwd, path string, writtenAfter time.Time) {
	path = strings.Trim(strings.TrimSpace(path), "<>\"`")
	if strings.HasPrefix(path, "file://") {
		u, err := url.Parse(path)
		if err != nil || (u.Host != "" && u.Host != "localhost") || u.User != nil {
			return
		}
		path = u.Path
	} else {
		if strings.Contains(path, "://") {
			return
		}
		path = deliveryFileLocation.ReplaceAllString(path, "")
		if decoded, err := url.PathUnescape(path); err == nil {
			path = decoded
		}
	}
	if path == "" || strings.ContainsAny(path, "\x00\r\n") || strings.HasPrefix(path, "#") {
		return
	}
	if strings.HasPrefix(path, "~/") {
		path = a.server.expand(path)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil || a.seen[path] || !filepath.IsAbs(path) {
		return
	}
	// References are rendered automatically on the task panel. Keep private
	// configuration and the Workbench Router's files out of its file list.
	for dir := filepath.Dir(path); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if a.server.isWorkbenchRouterDir(dir) {
			return
		}
		switch filepath.Base(dir) {
		case ".git", ".ssh", ".credentials", ".secrets":
			return
		}
	}
	name := filepath.Base(path)
	if name == ".env" || strings.HasPrefix(name, ".env.") {
		return
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.ModTime().Before(writtenAfter) {
		return
	}
	kind := "file"
	switch {
	case isHTMLPath(path):
		kind = "html"
	case isImagePath(path):
		kind = "image"
	case strings.EqualFold(filepath.Ext(path), ".md"):
		kind = "document"
	}
	a.seen[path] = true
	a.items = append(a.items, deliveryArtifact{path, name, kind})
	if len(a.items) > maxDeliveryArtifacts {
		delete(a.seen, a.items[0].Path)
		a.items = a.items[1:]
	}
}

func (a *deliveryArtifacts) references(cwd, text string) {
	for _, match := range deliveryFileLink.FindAllStringSubmatch(text, maxDeliveryArtifacts) {
		a.add(cwd, match[1])
	}
	for _, match := range deliveryInlinePath.FindAllStringSubmatch(text, maxDeliveryArtifacts) {
		a.add(cwd, match[1])
	}
}

func (a *deliveryArtifacts) completed(call deliveryArtifactCall, output string) {
	for _, path := range call.paths {
		a.addFile(call.cwd, path, call.started)
	}
	switch call.tool {
	case "apply_patch":
		_, changed, ok := strings.Cut(output, "Success. Updated the following files:")
		if !ok {
			return
		}
		for _, line := range strings.Split(changed, "\n") {
			line = strings.TrimSpace(line)
			if len(line) > 2 && (line[:2] == "A " || line[:2] == "M ") {
				a.add(call.cwd, line[2:])
			}
		}
	case "screenshot", "upload":
		a.references(call.cwd, output)
		var file struct {
			Path     string `json:"path"`
			FilePath string `json:"file_path"`
		}
		if json.Unmarshal([]byte(output), &file) == nil {
			a.add(call.cwd, file.Path)
			a.add(call.cwd, file.FilePath)
		}
	}
}

// A simple literal redirect is an explicit write target. The node checks
// its modification time after the shell reports success.
func deliveryShellArtifact(cwd, command string, started time.Time) deliveryArtifactCall {
	firstLine, _, _ := strings.Cut(strings.TrimSpace(command), "\n")
	words, err := shellSplit(firstLine)
	if err != nil || len(words) < 3 || started.IsZero() {
		return deliveryArtifactCall{}
	}
	switch words[0].text {
	case "cat", "echo", "printf", "tee":
	default:
		return deliveryArtifactCall{}
	}
	if slices.ContainsFunc(words, func(word shWord) bool { return word.op }) {
		return deliveryArtifactCall{}
	}
	var paths []string
	for i, word := range words[:len(words)-1] {
		if word.text == ">" || word.text == ">>" {
			path := words[i+1].text
			if path != "" && !strings.ContainsAny(path, "$`<>*?[") {
				paths = append(paths, path)
			}
		}
	}
	if len(paths) == 0 {
		return deliveryArtifactCall{}
	}
	return deliveryArtifactCall{cwd: cwd, tool: "shell", paths: paths, started: started.Truncate(time.Second)}
}

func (a *deliveryArtifacts) read(row []byte, format, cwd string) {
	var entry struct {
		Type    string    `json:"type"`
		At      time.Time `json:"timestamp"`
		Cwd     string    `json:"cwd"`
		Private bool      `json:"isSidechain"`
		Compact bool      `json:"isCompactSummary"`
		Meta    struct {
			Compaction bool `json:"compaction_output"`
		} `json:"metadata"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Attachment struct {
			Type     string `json:"type"`
			Path     string `json:"path"`
			FilePath string `json:"filePath"`
		} `json:"attachment"`
		Payload struct {
			Type, Role, Name, Phase string
			ID                      string          `json:"call_id"`
			Content                 json.RawMessage `json:"content"`
			Arguments               string          `json:"arguments"`
			Output                  json.RawMessage `json:"output"`
		} `json:"payload"`
	}
	if json.Unmarshal(row, &entry) != nil || entry.Private || entry.Compact || entry.Meta.Compaction {
		return
	}
	if filepath.IsAbs(entry.Cwd) {
		cwd = entry.Cwd
	}
	if format == "codex" {
		if entry.Type != "response_item" {
			return
		}
		p := entry.Payload
		switch p.Type {
		case "message":
			if p.Role == "assistant" && p.Phase != "commentary" {
				a.references(cwd, textOf(p.Content))
			}
		case "custom_tool_call", "function_call":
			tool := p.Name
			for _, name := range []string{"screenshot", "upload"} {
				if strings.HasSuffix(tool, "__"+name) || strings.HasSuffix(tool, "_"+name) {
					tool = name
				}
			}
			if p.ID != "" && tool == "exec_command" {
				var input deliveryShellArgs
				if json.Unmarshal([]byte(p.Arguments), &input) == nil {
					if filepath.IsAbs(input.Workdir) {
						cwd = input.Workdir
					}
					if call := deliveryShellArtifact(cwd, input.Cmd, entry.At); len(call.paths) != 0 {
						a.calls[p.ID] = call
					}
				}
			}
			if p.ID != "" && (tool == "apply_patch" || tool == "screenshot" || tool == "upload") {
				var input deliveryShellArgs
				if json.Unmarshal([]byte(p.Arguments), &input) == nil && filepath.IsAbs(input.Workdir) {
					cwd = input.Workdir
				}
				a.calls[p.ID] = deliveryArtifactCall{cwd: cwd, tool: tool}
			}
		case "custom_tool_call_output", "function_call_output":
			call, ok := a.calls[p.ID]
			delete(a.calls, p.ID)
			output := textOf(p.Output)
			if ok && (call.tool != "shell" || deliveryExitSuccess.MatchString(output)) {
				a.completed(call, output)
			}
		}
		return
	}
	if entry.Type == "attachment" {
		switch entry.Attachment.Type {
		case "file", "image", "screenshot":
			a.add(cwd, entry.Attachment.Path)
			a.add(cwd, entry.Attachment.FilePath)
		}
		return
	}
	if entry.Type != "assistant" && entry.Type != "user" {
		return
	}
	var blocks []struct {
		Type, ID, Name, Text string
		CallID               string          `json:"tool_use_id"`
		Error                bool            `json:"is_error"`
		Content              json.RawMessage `json:"content"`
		Input                struct {
			Path    string `json:"file_path"`
			Command string `json:"command"`
		} `json:"input"`
	}
	if json.Unmarshal(entry.Message.Content, &blocks) != nil {
		if entry.Type == "assistant" {
			a.references(cwd, textOf(entry.Message.Content))
		}
		return
	}
	for _, block := range blocks {
		switch {
		case entry.Type == "assistant" && block.Type == "text":
			a.references(cwd, block.Text)
		case entry.Type == "assistant" && block.Type == "tool_use":
			switch block.Name {
			case "Bash":
				if call := deliveryShellArtifact(cwd, block.Input.Command, entry.At); block.ID != "" && len(call.paths) != 0 {
					a.calls[block.ID] = call
				}
			case "Write", "Edit", "MultiEdit", "NotebookEdit":
				if block.ID != "" {
					a.calls[block.ID] = deliveryArtifactCall{cwd: cwd, paths: []string{block.Input.Path}}
				}
			}
		case entry.Type == "user" && block.Type == "tool_result":
			call, ok := a.calls[block.CallID]
			delete(a.calls, block.CallID)
			if ok && !block.Error {
				a.completed(call, textOf(block.Content))
			}
		}
	}
}
