package collie

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

// Collie's own session grows with every event it handles. Before it fills up,
// Collie hands over: it writes what matters into memory/, then the hub
// starts it again in a fresh session that begins by reading it. The
// old session stays readable from the handover line in chat.

// What a session reads up front from memory/. upFrontBudget covers the files
// Collie writes (instructions.md, notes/index.md, open tasks) and is the number
// every prompt and the memory page judge against (10 KB fits ~3K tokens of
// 3-byte UTF-8 Chinese); messages.md is written by the hub and shown separately.
const upFrontBudget = 10 << 10

type handover struct {
	at         time.Time
	kind       string
	session    string
	pct        int
	machine    string // where the router runs, "" for the hub
	worked     bool
	target     *routerSelection
	completion uint64
}

func (sp *Super) handingOver() bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.handover != nil
}

// rotateAtLocked is the usage (percent) that triggers a handover; 0 = never.
func (sp *Super) rotateAtLocked() int {
	switch p := sp.st.Settings.RotatePct; {
	case p < 0:
		return 0
	case p == 0:
		return 60
	default:
		return p
	}
}

// claudeWindow is the context window Claude Code compacts against. Its logs
// don't record it: a setup can say so (CLAUDE_CODE_AUTO_COMPACT_WINDOW, or
// CLAUDE_CODE_MAX_CONTEXT_TOKENS, in settings.json's env); otherwise 1M for a
// "[1m]" model, 200k for the rest.
func (s *Server) claudeWindow(args []string) int {
	model, _ := launchModel("claude", args)
	return s.claudeWindowFor(model)
}

// claudeWindowFor is claudeWindow for a session known to run model ("" =
// the one settings.json or the environment names).
func (s *Server) claudeWindowFor(model string) int {
	cfg := s.readClaudeSettings()
	for _, k := range []string{"CLAUDE_CODE_AUTO_COMPACT_WINDOW", "CLAUDE_CODE_MAX_CONTEXT_TOKENS"} {
		if n, err := strconv.Atoi(strings.TrimSpace(cfg.env(k))); err == nil && n >= 8000 {
			return n
		}
	}
	model = cmp.Or(model, cfg.Model, os.Getenv("ANTHROPIC_MODEL"))
	if strings.Contains(strings.ToLower(model), "[1m]") {
		return 1000000
	}
	return 200000
}

func (sp *Super) checkHandover(ctx context.Context, live map[string]liveAgent, answered map[string]bool, queued bool) {
	a, alive := live[routerName]
	sp.mu.Lock()
	pending := sp.routerSwitch != nil
	sp.expireAgentSwitchLocked(time.Now())
	h, target := sp.handover, sp.routerSwitch
	if pending && target == nil {
		sp.mu.Unlock()
		return
	}
	if target != nil && target.awaitSource {
		machine := target.source.Machine
		if !answered[machine] && sp.routerSourceOfflineLocked(machine) {
			if !answered[target.Machine] {
				sp.cancelAgentSwitchLocked("目标电脑未响应，请检查设备连接后重试。")
				sp.mu.Unlock()
				return
			}
			next := *target
			next.sourceOffline, next.skipHandover = true, true
			sp.mu.Unlock()
			sp.finishHandover(ctx, &handover{at: time.Now(), machine: machine, target: &next})
			return
		}
		if !answered[machine] || sp.routerCwd(machine) == "" {
			sp.mu.Unlock()
			return
		}
		// The source came back. Bind the handover to the session now visible.
		target.awaitSource = false
		target.pane, target.session = a.Pane, a.Session
		target.skipHandover = alive && sp.skipRouterHandoverLocked(a)
	}
	// A stopped source can still sync.
	if target != nil && !alive && answered[target.source.Machine] {
		next := *target
		next.pane, next.skipHandover = "", true
		sp.mu.Unlock()
		sp.finishHandover(ctx, &handover{at: time.Now(), machine: target.source.Machine, target: &next})
		return
	}
	if !alive || sp.dream != nil {
		if target == nil || answered[sp.routerOnLocked()] {
			sp.routerUsage = ctxUsage{}
		}
		sp.mu.Unlock()
		return
	}
	if target != nil && (a.Pane != target.pane || a.Session != target.session || !sp.routerSwitchSourceLocked(*target)) {
		sp.cancelAgentSwitchLocked("原会话或启动设置已变更，请重试。")
		sp.mu.Unlock()
		return
	}
	window := sp.s.claudeWindow(sp.routerArgsLocked())
	machine := sp.routerOnLocked()
	at := sp.rotateAtLocked()
	paused := sp.st.Settings.Paused
	if target != nil && target.skipHandover {
		sp.mu.Unlock()
		sp.finishHandover(ctx, &handover{at: time.Now(), kind: a.Kind, session: a.Session, machine: target.source.Machine, target: target})
		return
	}
	launched, unsettled := sp.routerLaunchAt, sp.routerTurn != nil
	sp.mu.Unlock()

	kind := a.Kind
	if kind == "antigravity" {
		kind = "agy"
	}
	var u ctxUsage
	if a.Session != "" || kind == "agy" {
		u = sp.routerContext(ctx, machine, kind, a.Session, a.Pane, window)
	}
	if kind == "claude" && u.Model != "" {
		// Its log names the model it runs; an alias may have picked a [1m] one.
		u.Window = sp.s.claudeWindowFor(u.Model)
	}
	sp.mu.Lock()
	sp.routerUsage = u
	sp.mu.Unlock()

	idle := a.Status == "idle" || a.Status == "done"
	if h != nil {
		sp.mu.Lock()
		if a.Status == "working" || (h.target != nil && a.CompletionSeq > h.completion) {
			h.worked = true
		}
		worked := h.worked
		sp.mu.Unlock()
		wait := time.Since(h.at)
		autoExpired := h.target == nil && ((!worked && idle && wait > 90*time.Second) || wait > 5*time.Minute)
		if (worked && idle && wait > 5*time.Second) || autoExpired {
			sp.finishHandover(ctx, h)
		}
		return
	}
	// Only between conversations: nothing queued, the last batch answered, and
	// not right after a (re)start.
	if paused || !idle || (queued && target == nil) || unsettled || a.Session == "" {
		return
	}
	if target == nil && (at <= 0 || u.Pct() < at || time.Since(launched) < 5*time.Minute) {
		return
	}
	prompt := fmt.Sprintf(`[collie] Handover. Your context window is %d%% full, so Collie will restart you in a fresh session as soon as you finish this. Nothing from this conversation carries over except memory/ (layout in ROUTER.md), so bring it up to date now:
- instructions.md: every standing instruction or preference the human gave; merge duplicates.
- tasks/: one file per piece of open work, saying where it stands and the next step. Move finished ones to tasks/done/.
- notes/: what you learned that will matter later; keep notes/index.md in step.
Leave private Workbench questions, source data, and answers out of all memory files.
Keep the up-front files (instructions, notes/index.md, open tasks) under ~%d KB together.%s
This turn is for the files alone: edit them, then stop. Your next session handles the human and the workers.`, u.Pct(), upFrontBudget/1024, func() string {
		if sp.legacyMemory() {
			return "\n" + migrateNote
		}
		return ""
	}())
	if target != nil {
		intro := "The human changed the agent launch settings. Collie will start a new session"
		if target.restart {
			intro = "The human requested a fresh session. Collie will restart you"
		}
		prompt = strings.Replace(prompt, fmt.Sprintf("Your context window is %d%% full, so Collie will restart you", u.Pct()), intro, 1)
	}
	// Reserve the handover before prompting, in case a restart is requested
	// while this tick is reading the session's context.
	sp.mu.Lock()
	if sp.routerSwitch != target || sp.st.Settings.Paused || sp.routerTurn != nil || sp.routerRestarting || sp.routerBusySendingLocked() {
		sp.mu.Unlock()
		return
	}
	if target != nil && !sp.routerSwitchSourceLocked(*target) {
		sp.cancelAgentSwitchLocked("启动设置已变更，请重试。")
		sp.mu.Unlock()
		return
	}
	sp.handover = &handover{at: time.Now(), kind: kind, session: a.Session, pct: u.Pct(), machine: machine, target: target, completion: a.CompletionSeq}
	sp.changed()
	sp.mu.Unlock()
	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router files: %v", err)
	}
	if err := sp.s.herdr.Prompt(ctx, a.Pane, prompt); err != nil {
		log.Printf("handover prompt: %v", err)
		sp.mu.Lock()
		if target != nil {
			sp.cancelAgentSwitchLocked("无法把交接请求送到原会话，请查看终端后重试。")
		} else {
			sp.handover = nil
			sp.changed()
		}
		sp.mu.Unlock()
		return
	}
	sp.mu.Lock()
	msg := fmt.Sprintf("Collie 的上下文用了 %d%%，正在把要记住的事写进记忆，马上换一个新会话", u.Pct())
	if target != nil && target.restart {
		msg = "Collie 正在写入记忆，交接后重启"
	} else if target != nil {
		msg = "Collie 正在写入记忆，交接后切换到 " + agentNames[kinds[target.Kind]]
		if target.Alias != "" {
			msg += " · " + target.Alias
		}
	}
	sp.addEntryLocked("event", mainThread, msg, "", "info")
	sp.mu.Unlock()
}

func (sp *Super) finishHandover(ctx context.Context, h *handover) {
	e := &Ended{
		Kind: h.kind, Machine: h.machine, Cwd: sp.routerCwd(h.machine), Name: routerName, Session: h.session, Ended: time.Now(),
		Title: "Collie · 交接前的会话（" + h.at.Format("01-02 15:04") + "）",
	}
	if h.target != nil {
		if err := sp.moveRouter(ctx, *h.target); err != nil {
			if errors.Is(err, errRouterSourceReconnected) {
				return // the next tick can hand over normally
			}
			sp.mu.Lock()
			sp.cancelAgentSwitchLocked(err.Error())
			sp.mu.Unlock()
			return
		}
	} else if err := sp.RestartRouter(ctx); err != nil {
		log.Printf("handover restart: %v", err)
		sp.mu.Lock()
		sp.handover = nil
		sp.addEntryLocked("event", mainThread, "无法在交接后重启 Collie："+err.Error(), routerName, "error")
		sp.mu.Unlock()
		return
	}
	if e.Session != "" {
		sp.s.rememberRouter(e)
	}
	sp.mu.Lock()
	sp.handover = nil
	sp.routerUsage = ctxUsage{}
	text := "Collie 换了一个新会话，记忆已交接"
	if h.target != nil {
		if h.target.sourceOffline {
			text = "原电脑离线或未响应，已跳过原电脑的记忆交接与同步，正在用已保存的记忆启动 Collie。"
		} else if h.target.skipHandover {
			text = "Collie 正在换新会话，已同步原有记忆"
		}
	}
	ref := ""
	if e.ID != "" {
		text += "，点此翻看之前的对话"
		ref = "h:" + e.ID
	}
	sp.addEntryLocked("event", mainThread, text, ref, "info")
	sp.mu.Unlock()
}

var errRouterSourceReconnected = errors.New("Router source reconnected")

// moveRouter pulls the old session's memory before closing its pane. The
// regular launch path syncs that memory to the selected computer.
func (sp *Super) moveRouter(ctx context.Context, target routerSelection) error {
	machine := target.source.Machine
	if err := sp.s.validateRouterSelection(ctx, target); err != nil {
		return err
	}
	if machine != "" {
		// Hold the mirror lock until the old pane is closed and the new
		// location is recorded, so a trailing sync cannot race the move.
		sp.rsync.run.Lock()
		defer sp.rsync.run.Unlock()
		if !target.sourceOffline {
			if err := sp.syncRouterWith(ctx, machine); err != nil {
				return fmt.Errorf("无法同步原会话的记忆：%w", err)
			}
		}
	}
	if target.pane != "" {
		pane, err := sp.s.herdr.Pane(ctx, target.pane)
		if err != nil {
			return fmt.Errorf("无法找到原会话：%w", err)
		}
		workspace := pane.WorkspaceID
		if workspace == "" || machineOf(workspace) != machine {
			return errors.New("无法确认原会话的工作区")
		}
		sp.mu.Lock()
		unchanged := sp.routerSwitchSourceLocked(target)
		sp.mu.Unlock()
		if !unchanged {
			return errors.New("启动设置已变更，请重试")
		}
		if err := sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": workspace}, nil); err != nil {
			return fmt.Errorf("无法关闭原会话：%w", err)
		}
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if !sp.routerSwitchSourceLocked(target) {
		return errors.New("启动设置已变更，请重试")
	}
	if target.sourceOffline && !sp.routerSourceOfflineLocked(machine) {
		return errRouterSourceReconnected
	}
	settings, problem := sp.st.Settings, sp.routerProblem
	sp.selectAgentLocked(target)
	if target.sourceOffline {
		if err := sp.retireRouterLocked(machine); err != nil {
			sp.st.Settings, sp.routerProblem = settings, problem
			return err
		}
	}
	sp.resetRouterPaneLocked(target.pane)
	sp.routerSwitch = nil
	sp.routerLaunchAt = time.Time{}
	sp.ensureRouterLocked(true, target.sourceOffline)
	return nil
}
