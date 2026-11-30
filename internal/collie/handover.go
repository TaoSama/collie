package collie

import (
	"cmp"
	"context"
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

func (sp *Super) checkHandover(ctx context.Context, live map[string]liveAgent, queued bool) {
	a, alive := live[routerName]
	sp.mu.Lock()
	h, target := sp.handover, sp.routerSwitch
	if !alive || sp.dream != nil {
		if !alive && target != nil {
			sp.cancelAgentSwitchLocked("原会话已离线或退出，请检查设备连接后再试。")
		}
		sp.routerUsage = ctxUsage{}
		sp.mu.Unlock()
		return
	}
	window := sp.s.claudeWindow(sp.routerArgsLocked())
	machine := sp.routerOnLocked()
	at := sp.rotateAtLocked()
	paused := sp.st.Settings.Paused
	launched, asked := sp.routerLaunchAt, sp.routerAskedAt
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
		if h.target != nil && (wait > 5*time.Minute || a.Session != h.session) {
			sp.mu.Lock()
			sp.cancelAgentSwitchLocked("没有等到原会话完成记忆交接，请查看终端后重试。")
			sp.mu.Unlock()
			return
		}
		autoExpired := h.target == nil && ((!worked && idle && wait > 90*time.Second) || wait > 5*time.Minute)
		if (worked && idle && wait > 5*time.Second) || autoExpired {
			sp.finishHandover(ctx, h)
		}
		return
	}
	// Only between conversations: nothing queued, the last batch answered, and
	// not right after a (re)start.
	if paused || !idle || queued || !asked.IsZero() || a.Session == "" {
		return
	}
	if target == nil && (at <= 0 || u.Pct() < at || time.Since(launched) < 5*time.Minute) {
		return
	}
	prompt := fmt.Sprintf(`[collie] Handover. Your context window is %d%% full, so Collie will restart you in a fresh session as soon as you finish this. Nothing from this conversation carries over except memory/ (layout in ROUTER.md), so bring it up to date now:
- instructions.md: every standing instruction or preference the human gave; merge duplicates.
- tasks/: one file per piece of open work, saying where it stands and the next step. Move finished ones to tasks/done/.
- notes/: what you learned that will matter later; keep notes/index.md in step.
Keep the up-front files (instructions, notes/index.md, open tasks) under ~%d KB together.%s
This turn is for the files alone: edit them, then stop. Your next session handles the human and the workers.`, u.Pct(), upFrontBudget/1024, func() string {
		if sp.legacyMemory() {
			return "\n" + migrateNote
		}
		return ""
	}())
	if target != nil {
		prompt = strings.Replace(prompt, fmt.Sprintf("Your context window is %d%% full, so Collie will restart you", u.Pct()), "The human changed the agent launch settings. Collie will start a new session", 1)
	}
	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router files: %v", err)
	}
	if err := sp.s.herdr.Prompt(ctx, sp.routerAgent(), prompt); err != nil {
		log.Printf("handover prompt: %v", err)
		if target != nil {
			sp.mu.Lock()
			sp.cancelAgentSwitchLocked("无法把交接请求送到原会话，请查看终端后重试。")
			sp.mu.Unlock()
		}
		return
	}
	sp.mu.Lock()
	sp.handover = &handover{at: time.Now(), kind: kind, session: a.Session, pct: u.Pct(), machine: machine, target: target, completion: a.CompletionSeq}
	msg := fmt.Sprintf("Collie 的上下文用了 %d%%，正在把要记住的事写进记忆，马上换一个新会话", u.Pct())
	if target != nil {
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
	sp.s.rememberRouter(e)
	if h.target != nil {
		sp.mu.Lock()
		if h.target.Machine != sp.routerMachineLocked() {
			sp.cancelAgentSwitchLocked("运行电脑的设置刚改过，请重新选择 Agent。")
			sp.mu.Unlock()
			return
		}
		sp.selectAgentLocked(*h.target)
		sp.routerSwitch = nil
		sp.mu.Unlock()
	}
	if err := sp.RestartRouter(ctx); err != nil {
		log.Printf("handover restart: %v", err)
	}
	sp.mu.Lock()
	sp.handover = nil
	sp.routerUsage = ctxUsage{}
	sp.addEntryLocked("event", mainThread, "Collie 换了一个新会话，记忆已交接，点此翻看之前的对话", "h:"+e.ID, "info")
	sp.mu.Unlock()
}
