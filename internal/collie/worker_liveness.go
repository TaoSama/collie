package collie

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// nameTakenCandidate is one parsed entry from herdr's `agent_name_taken`
// error message (e.g. "foo is already used; candidates: terminal_id=... pane_id=...").
type nameTakenCandidate struct {
	TerminalID  string `json:"terminal_id,omitempty"`
	PaneID      string `json:"pane_id,omitempty"`
	WorkspaceID string `json:"workspace_id,omitempty"`
	TabID       string `json:"tab_id,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
	Status      string `json:"status,omitempty"`
}

// startAgentAnchor carries a worker's prior pane/workspace/session anchor into
// launch so `agent_name_taken` can distinguish a still-alive original pane
// (safe to re-bind) from a dead binding or an unrelated live agent.
type startAgentAnchor struct {
	paneID    string
	wsID      string
	sessionID string
	resume    bool
}

var nameTakenKeyRe = regexp.MustCompile(`(?i)\b(terminal_id|pane_id|workspace_id|tab_id|cwd|status)=`)

func isActiveAgentStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "working", "idle", "done", "blocked", "waiting":
		return true
	}
	return false
}

func canonicalKind(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if canon := kinds[k]; canon != "" {
		return canon
	}
	return k
}

// agentTitleTokens lists program names that identify a live agent TUI title.
func agentTitleTokens(workerKind string) []string {
	canon := canonicalKind(workerKind)
	raw := strings.ToLower(strings.TrimSpace(workerKind))
	var out []string
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || shellNamesSet[s] {
			return
		}
		for _, prev := range out {
			if prev == s {
				return
			}
		}
		out = append(out, s)
	}
	switch canon {
	case "agy":
		add("agy")
		add("antigravity")
	case "claude":
		add("claude")
	case "codex":
		add("codex")
	default:
		add(canon)
	}
	add(raw)
	return out
}

// titleLooksLikeAgent reports whether a pane's terminal title still reflects
// an active agent TUI or command (rather than a bare shell prompt title like
// "user@host:/path").
func titleLooksLikeAgent(title, workerKind string) bool {
	t := strings.TrimSpace(title)
	if t == "" {
		return false
	}
	if hasWorkingSpinnerTitle(t) {
		return true
	}
	// Strip common static agent title prefixes (e.g. Claude's "✳ Claude Code").
	trimmed := strings.TrimSpace(strings.TrimLeft(t, "✳✻✽✢✶✺✹✸✷✦◆●• "))
	if trimmed == "" {
		return false
	}
	low := strings.ToLower(trimmed)
	for _, prefix := range []string{"claude code", "antigravity", "openai codex", "codex cli"} {
		if strings.HasPrefix(low, prefix) {
			return true
		}
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return false
	}
	first := fields[0]
	// Standard shell titles like "user@host:/dir" are never agent commands.
	if strings.Contains(first, "@") && strings.Contains(first, ":") {
		return false
	}
	base := strings.TrimLeft(strings.ToLower(filepath.Base(first)), "-")
	if shellNamesSet[base] {
		return false
	}
	for _, want := range agentTitleTokens(workerKind) {
		if base == want {
			return true
		}
	}
	return false
}

func fileModTimeWithFull(path string) (time.Time, bool) {
	var latest time.Time
	var ok bool
	check := func(p string) {
		if p == "" {
			return
		}
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			if !ok || fi.ModTime().After(latest) {
				latest = fi.ModTime()
				ok = true
			}
		}
	}
	check(path)
	if strings.HasSuffix(path, "transcript.jsonl") {
		check(strings.TrimSuffix(path, "transcript.jsonl") + "transcript_full.jsonl")
	}
	return latest, ok
}

// workerTranscriptModTime returns the latest modification time of a local
// worker's bound transcript, located by its explicit session ID. Remote
// workers and unknown sessions return false because their files are not on
// this machine.
func (s *Server) workerTranscriptModTime(kind, session, paneID, cwd string) (time.Time, bool) {
	if s == nil || machineOf(paneID) != "" || session == "" {
		return time.Time{}, false
	}
	canon := canonicalKind(kind)
	path, _ := s.findTranscript(canon, "id", session, "", cwd)
	if path == "" {
		localPane, _ := split(paneID)
		if localPane != "" {
			path, _ = s.findTranscript(canon, "", session, localPane, cwd)
		}
	}
	if path == "" {
		return time.Time{}, false
	}
	return fileModTimeWithFull(path)
}

// panesOnMachine lists panes on one machine. An empty machine means the
// hub's local herdr.
func (h *Herdr) panesOnMachine(ctx context.Context, machine string) ([]Pane, error) {
	panes, err := h.Panes(ctx)
	if err != nil {
		return nil, err
	}
	if machine == "" {
		return panes, nil
	}
	var out []Pane
	for _, p := range panes {
		if machineOf(p.ID) == machine {
			out = append(out, p)
		}
	}
	return out, nil
}

// checkPaneLiveness performs a lightweight cross-check before treating a
// herdr agent=null pane as dead/failed:
//  1. pane.list confirms the pane still exists and checks agent/status/title;
//  2. pane.read checks for active/idle agent TUI cues vs a bare shell prompt;
//  3. the local bound transcript mtime checks whether the session is writing.
func (s *Server) checkPaneLiveness(ctx context.Context, paneID, kind, session, cwd, fallbackTitle string, transcriptSince time.Time) (bool, string) {
	if s == nil || s.herdr == nil || paneID == "" {
		return false, ""
	}
	machine := machineOf(paneID)
	title := strings.TrimSpace(fallbackTitle)
	if panes, err := s.herdr.panesOnMachine(ctx, machine); err == nil {
		for _, p := range panes {
			if p.ID != paneID {
				continue
			}
			if ag := deref(p.Agent); ag != "" {
				return true, "pane.agent=" + ag
			}
			if dag := deref(p.DisplayAgent); dag != "" {
				return true, "pane.display_agent=" + dag
			}
			if isActiveAgentStatus(p.AgentStatus) {
				return true, "pane.status=" + p.AgentStatus
			}
			if pt := strings.TrimSpace(deref(p.Title)); pt != "" {
				title = pt
			}
			break
		}
		// An empty aggregated list (common for a restarting remote node) is
		// not proof of death: fall through to point reads below.
	}
	var screen string
	if rr, err := s.herdr.Read(ctx, paneID, "detection", "text", 0); err == nil {
		screen = rr.Text
		if ok, why := screenHasAgentUI(screen); ok {
			return true, why
		}
	} else if notFound(err) {
		return false, ""
	}
	if !transcriptSince.IsZero() {
		if mtime, ok := s.workerTranscriptModTime(kind, session, paneID, cwd); ok && mtime.After(transcriptSince) {
			return true, "transcript.mtime"
		}
	}
	if titleLooksLikeAgent(title, kind) && !screenLooksLikeBareShell(screen) {
		return true, "pane.title"
	}
	return false, ""
}

// parseNameTakenCandidates parses candidate metadata from herdr's
// `agent_name_taken` error text. Remote IDs are suffixed with "@machine".
func parseNameTakenCandidates(msg, machine string) []nameTakenCandidate {
	if msg == "" {
		return nil
	}
	sub := msg
	if idx := strings.Index(strings.ToLower(sub), "candidates:"); idx >= 0 {
		sub = sub[idx+len("candidates:"):]
	}
	locs := nameTakenKeyRe.FindAllStringSubmatchIndex(sub, -1)
	if len(locs) == 0 {
		return nil
	}
	var out []nameTakenCandidate
	seenKeys := map[string]bool{}
	var cur nameTakenCandidate
	hasField := false
	flush := func() {
		if !hasField {
			return
		}
		if cur.PaneID != "" && machine != "" && !strings.Contains(cur.PaneID, "@") {
			cur.PaneID = join(cur.PaneID, machine)
		}
		if cur.WorkspaceID != "" && machine != "" && !strings.Contains(cur.WorkspaceID, "@") {
			cur.WorkspaceID = join(cur.WorkspaceID, machine)
		}
		if cur.TabID != "" && machine != "" && !strings.Contains(cur.TabID, "@") {
			cur.TabID = join(cur.TabID, machine)
		}
		dup := false
		for _, prev := range out {
			if prev.PaneID == cur.PaneID && prev.WorkspaceID == cur.WorkspaceID && prev.TerminalID == cur.TerminalID {
				dup = true
				break
			}
		}
		if !dup && (cur.PaneID != "" || cur.WorkspaceID != "" || cur.TabID != "") {
			out = append(out, cur)
		}
		cur = nameTakenCandidate{}
		seenKeys = map[string]bool{}
		hasField = false
	}
	for i, loc := range locs {
		key := strings.ToLower(sub[loc[2]:loc[3]])
		valStart := loc[1]
		valEnd := len(sub)
		if i+1 < len(locs) {
			valEnd = locs[i+1][0]
		}
		val := strings.TrimSpace(sub[valStart:valEnd])
		val = strings.TrimRight(val, ",;| \t\r\n")
		val = strings.TrimSpace(val)
		if seenKeys[key] {
			flush()
		}
		seenKeys[key] = true
		hasField = true
		switch key {
		case "terminal_id":
			cur.TerminalID = val
		case "pane_id":
			cur.PaneID = val
		case "workspace_id":
			cur.WorkspaceID = val
		case "tab_id":
			cur.TabID = val
		case "cwd":
			cur.Cwd = val
		case "status":
			cur.Status = val
		}
	}
	flush()
	return out
}

func appendUniqueWorkspace(list []string, wsIDs ...string) []string {
	out := append([]string(nil), list...)
	for _, ws := range wsIDs {
		ws = strings.TrimSpace(ws)
		if ws == "" {
			continue
		}
		exists := false
		for _, prev := range out {
			if prev == ws {
				exists = true
				break
			}
		}
		if !exists {
			out = append(out, ws)
		}
	}
	return out
}

func sameCleanPath(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func candidateMatchesAnchor(cand nameTakenCandidate, candKind, candSession, wantKind, wantCwd string, anchor startAgentAnchor) bool {
	if cand.PaneID == "" {
		return false
	}
	if anchor.sessionID != "" && candSession != "" && anchor.sessionID != candSession {
		return false
	}
	if candKind != "" && wantKind != "" && canonicalKind(candKind) != canonicalKind(wantKind) {
		return false
	}
	if anchor.paneID != "" && cand.PaneID == anchor.paneID {
		return true
	}
	if anchor.sessionID != "" && candSession != "" && candSession == anchor.sessionID {
		return true
	}
	if anchor.resume && (cand.Cwd == "" || wantCwd == "" || sameCleanPath(cand.Cwd, wantCwd)) {
		return true
	}
	return false
}

// resolveAgentNameTaken inspects `agent_name_taken` candidates returned by
// herdr. If a candidate points to the still-alive original pane / same
// session, it signals a lossless re-bind (skipping duplicate agent.start). If
// all candidates are dead stale bindings (e.g. status=Unknown after process
// exit), it closes those workspaces to release the name so the caller can
// retry once. Unrelated live agents are never hijacked or killed.
func (s *Server) resolveAgentNameTaken(ctx context.Context, machine, herdrKind, name, cwd, newPaneID, newWSID string, anchor startAgentAnchor, he *HerdrError) (rebindPane, rebindWS string, rebound bool, retryStart bool) {
	if s == nil || s.herdr == nil || he == nil {
		return "", "", false, false
	}
	candidates := parseNameTakenCandidates(he.Message, machine)
	agents, _ := s.herdr.Agents(ctx)
	agentByPane := make(map[string]Agent, len(agents))
	for _, a := range agents {
		if a.PaneID != "" {
			agentByPane[a.PaneID] = a
		}
		if len(candidates) == 0 && a.Name != nil && *a.Name == name && machineOf(a.PaneID) == machine {
			if a.PaneID == newPaneID || a.WorkspaceID == newWSID {
				continue
			}
			candidates = append(candidates, nameTakenCandidate{
				PaneID:      a.PaneID,
				WorkspaceID: a.WorkspaceID,
				Cwd:         deref(a.Cwd),
				Status:      a.AgentStatus,
			})
		}
	}
	if len(candidates) == 0 {
		return "", "", false, false
	}

	paneByID := map[string]Pane{}
	panesListed := false
	if panes, err := s.herdr.panesOnMachine(ctx, machine); err == nil {
		panesListed = true
		for _, p := range panes {
			paneByID[p.ID] = p
		}
	}

	now := time.Now()
	var deadWS []string
	var hasUnrelatedLive bool
	for _, c := range candidates {
		if (c.PaneID != "" && c.PaneID == newPaneID) || (c.WorkspaceID != "" && c.WorkspaceID == newWSID) {
			continue
		}
		var candKind, candSession, candTitle string
		if ag, ok := agentByPane[c.PaneID]; ok {
			if c.WorkspaceID == "" {
				c.WorkspaceID = ag.WorkspaceID
			}
			if c.Cwd == "" {
				c.Cwd = deref(ag.Cwd)
			}
			candKind = deref(ag.Agent)
			if ag.Session != nil {
				candSession = sessionID(ag.Session.Kind, ag.Session.Value)
			}
			candTitle = ag.TerminalTitle
		}
		paneExists := true
		_, knownAgent := agentByPane[c.PaneID]
		// The authoritative agent list already proves a pane exists, even when
		// a machine's aggregated pane list comes back empty (a remote-node
		// topology where Panes omits that machine).
		if !knownAgent && panesListed && c.PaneID == "" && c.WorkspaceID != "" {
			for _, p := range paneByID {
				if p.WorkspaceID == c.WorkspaceID {
					c.PaneID = p.ID
					break
				}
			}
		}
		if panesListed && c.PaneID != "" {
			if p, ok := paneByID[c.PaneID]; ok {
				if c.WorkspaceID == "" {
					c.WorkspaceID = p.WorkspaceID
				}
				if c.Cwd == "" {
					c.Cwd = deref(p.Cwd)
				}
				if candKind == "" {
					candKind = deref(p.Agent)
				}
				if pt := strings.TrimSpace(deref(p.Title)); pt != "" {
					candTitle = pt
				}
			} else if !knownAgent {
				// The pane list omitted a pane the agent list did not mention
				// either: confirm with a point lookup before declaring it gone,
				// since aggregated lists can miss a restarting machine.
				if _, perr := s.herdr.Pane(ctx, c.PaneID); perr != nil {
					paneExists = false
				}
			}
		}

		alive := false
		if paneExists && c.PaneID != "" {
			// The agent list is authoritative: when it binds a recognized agent
			// to this pane with an active status, the pane is alive even if the
			// terminal has no distinctive TUI content yet (or the aggregated
			// pane list is empty on a restarting remote node).
			if ag, known := agentByPane[c.PaneID]; known && candKind != "" && isActiveAgentStatus(ag.AgentStatus) {
				alive = true
			} else if isActiveAgentStatus(c.Status) && candKind != "" {
				alive = true
			} else {
				checkSess := candSession
				if checkSess == "" && (anchor.paneID == "" || c.PaneID == anchor.paneID) {
					checkSess = anchor.sessionID
				}
				alive, _ = s.checkPaneLiveness(ctx, c.PaneID, firstNonEmpty(candKind, herdrKind), checkSess, firstNonEmpty(c.Cwd, cwd), candTitle, now.Add(-60*time.Second))
			}
		}
		if alive {
			if candidateMatchesAnchor(c, candKind, candSession, herdrKind, cwd, anchor) {
				return c.PaneID, c.WorkspaceID, true, false
			}
			hasUnrelatedLive = true
			continue
		}
		if c.WorkspaceID != "" && c.WorkspaceID != newWSID {
			deadWS = appendUniqueWorkspace(deadWS, c.WorkspaceID)
		}
	}
	if hasUnrelatedLive || len(deadWS) == 0 {
		return "", "", false, false
	}

	closedAny := false
	for _, ws := range deadWS {
		closeCtx, closeCancel := context.WithTimeout(ctx, 5*time.Second)
		cerr := s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": ws}, nil)
		closeCancel()
		if cerr == nil || notFound(cerr) {
			closedAny = true
			log.Printf("startAgent %s: closed stale agent_name_taken workspace %s", name, ws)
		} else {
			log.Printf("startAgent %s: failed to close stale workspace %s: %v", name, ws, cerr)
		}
	}
	if closedAny {
		for _, c := range candidates {
			if c.PaneID != "" {
				s.herdr.forgetRememberedName(c.PaneID, name)
			}
		}
	}
	return "", "", false, closedAny
}

// clearWorkerHardeningStateLocked drops every per-worker runtime map owned by
// the liveness/bypass/post-report hardening when a worker is stopped or
// deleted, so stale keys never accumulate across worker generations.
func (sp *Super) clearWorkerHardeningStateLocked(name string) {
	if sp == nil || name == "" {
		return
	}
	delete(sp.workerMissed, name)
	delete(sp.workerMissingSince, name)
	delete(sp.workerSeenLive, name)
	delete(sp.workerNeedsBypassRelaunch, name)
	delete(sp.bypassRelaunching, name)
	delete(sp.bypassRelaunchAt, name)
	delete(sp.postReportScreen, name)
}

// reconcileNameTakenLaunch responds to an agent_name_taken launch failure.
// It either rebinds to the still-alive original pane/session, clears dead
// stale bindings and retries the start once, or returns ok=false when the
// name is held by an unrelated live agent (the caller then suggests another
// name). On a retry, a returned agent_not_ready error is a normal outcome:
// the agent is up and sitting on a dialog.
func (sp *Super) reconcileNameTakenLaunch(ctx context.Context, machine, kind, name, cwd string, alias *LauncherAlias, args []string, resume, failedPane, failedWS string, he *HerdrError) (paneID, wsID string, ok bool, err error) {
	anchor := startAgentAnchor{paneID: failedPane, wsID: failedWS, sessionID: resume, resume: resume != ""}
	rebindPane, rebindWS, rebound, retryStart := sp.s.resolveAgentNameTaken(ctx, machine, kinds[kind], name, cwd, failedPane, failedWS, anchor, he)
	if rebound {
		if failedWS != "" && failedWS != rebindWS {
			closeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_ = sp.closeWorkspace(closeCtx, failedWS)
			cancel()
		}
		sp.s.herdr.Remember(rebindPane, name)
		return rebindPane, rebindWS, true, nil
	}
	if !retryStart {
		return failedPane, failedWS, false, he
	}
	if failedWS != "" {
		closeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = sp.closeWorkspace(closeCtx, failedWS)
		cancel()
	}
	newPane, newWS, retryErr := sp.s.startAgentAs(ctx, machine, kinds[kind], name, cwd, name, alias, args)
	return newPane, newWS, true, retryErr
}
