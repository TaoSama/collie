package collie

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// The node side of running Collie on this computer (router_remote.go).

func nodeRouterDir() string { return filepath.Join(collieDir(), "router") }

// getRouterFiles is the node side of syncRouter: the folder as it is here.
func (s *Server) getRouterFiles(w http.ResponseWriter, r *http.Request) {
	if !s.node {
		http.NotFound(w, r)
		return
	}
	dir := nodeRouterDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	files, err := readRouterFiles(dir)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, routerFiles{Dir: dir, Files: files})
}

// putRouterFiles applies the hub's side of a sync here.
func (s *Server) putRouterFiles(w http.ResponseWriter, r *http.Request) {
	if !s.node {
		http.NotFound(w, r)
		return
	}
	var c routerChanges
	if !decode(w, r, &c) {
		return
	}
	if err := applyRouterChanges(nodeRouterDir(), c); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// getContextUsage: how full a session's context window is, from its log on
// this computer (the hub asks for Collie's when Collie runs here).
func (s *Server) getContextUsage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind, session := q.Get("kind"), q.Get("session")
	if strings.ContainsAny(session, "/\\*?[") {
		writeJSON(w, 400, map[string]any{"error": "bad session"})
		return
	}
	var window int
	fmt.Sscan(q.Get("window"), &window)
	writeJSON(w, 200, s.contextFor(r.Context(), kind, session, q.Get("pane"), s.expand(q.Get("cwd")), window))
}

func (s *Server) contextFor(ctx context.Context, kind, session, pane, cwd string, window int) ctxUsage {
	if kind == "codex" && session == "" && pane != "" {
		var info struct {
			Agent agentDetail `json:"agent"`
		}
		if err := s.herdr.Call(ctx, "agent.get", map[string]any{"target": pane}, &info); err == nil && deref(info.Agent.Agent) == kind {
			if tr := s.transcriptFor("context:"+pane, pane, info.Agent, map[string]*transcript{}); tr != nil {
				return s.usageFromLaunch(tr.path, tr.format, cwd, window, s.paneLaunch(ctx, pane, kind))
			}
		}
		return ctxUsage{}
	}
	_, u := s.paneContext(ctx, kind, session, pane, cwd, window)
	return u
}

func (s *Server) paneContext(ctx context.Context, kind, session, pane, cwd string, window int) (string, ctxUsage) {
	launch := s.paneLaunch(ctx, pane, kind)
	var path string
	if launch != nil && kind == "claude" && launch.env["CLAUDE_CONFIG_DIR"] != "" && session != "" {
		path = claudeSessionLog(launch.env["CLAUDE_CONFIG_DIR"], session)
	}
	if launch != nil && kind == "codex" && launch.env["CODEX_HOME"] != "" && session != "" {
		path = codexSessionLog(launch.env["CODEX_HOME"], session)
	}
	if path == "" {
		if session != "" {
			path = s.sessionLog(kind, session)
		} else if kind == "agy" && pane != "" {
			path, _ = s.agyPaneSession(ctx, pane, cwd, "", "")
		}
	}
	if path == "" {
		return "", ctxUsage{}
	}
	return path, s.usageFromLaunch(path, kind, cwd, window, launch)
}

func (s *Server) paneLaunch(ctx context.Context, pane, kind string) *procLaunch {
	if pane == "" || (kind != "claude" && kind != "codex") {
		return nil
	}
	pid, args, err := s.agentForeground(ctx, pane, kind)
	if err != nil || pid == 0 {
		return nil
	}
	if launch := readLaunch(pid); launch != nil {
		if len(launch.args) == 0 {
			launch.args = args
		}
		return launch
	}
	return &procLaunch{args: args}
}
