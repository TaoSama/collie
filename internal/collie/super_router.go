package collie

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (sp *Super) routerDir() string { return filepath.Join(sp.dir, "router") }

func (sp *Super) ensureRouter(ctx context.Context) {
	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.ensureRouterLocked(false, false)
}

func (sp *Super) ensureRouterLocked(explicit, sourceOffline bool) {
	if sp.routerSwitch != nil || sp.routerRestarting || sp.routerLaunching || time.Since(sp.routerLaunchAt) < 45*time.Second ||
		sp.closingRetiredRouters[sp.routerMachineLocked()] != nil {
		return
	}
	sp.routerLaunching, sp.routerLaunchAt = true, time.Now()
	kind := sp.st.Settings.RouterKind
	model, effort := sp.st.Settings.RouterModel, sp.st.Settings.RouterEffort
	machine := sp.routerMachineLocked()
	args := sp.routerArgsLocked()
	aliasName := sp.st.Settings.RouterAlias
	auditHandover := sp.handover != nil && sp.handover.target == nil
	prevRun, prevLaunch := sp.routerRunLocked(), sp.routerLaunchLocked()
	sp.setRouterRun([2]string{model, effort})
	strictAlias := aliasName != "" && (explicit || (prevLaunch.StrictAlias && prevLaunch.Machine == machine && prevLaunch.Alias == aliasName))
	sp.saveRouterLaunchLocked(routerLaunch{Machine: machine, Alias: aliasName, Name: prevLaunch.Name, StrictAlias: strictAlias, Options: routerOptions(sp.st.Settings)})
	// keep: no new Router started; the record goes back to the running one's.
	keep := func(name string) {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		sp.routerLaunchOKLocked()
		if prevRun != nil {
			sp.setRouterRun(*prevRun)
		}
		prevLaunch.Name = name
		sp.saveRouterLaunchLocked(prevLaunch)
	}

	go func() {
		defer func() { sp.mu.Lock(); sp.routerLaunching = false; sp.mu.Unlock() }()
		lctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if sourceOffline {
			lctx = context.WithValue(lctx, skipListMachine{}, prevLaunch.Machine)
		}
		// Another computer's paths go into ROUTER.md: learn them before writing it.
		err := sp.syncRouter(lctx)
		if auditHandover {
			if err != nil {
				log.Printf("handover memory audit uses the hub copy: %v", err)
			}
			log.Printf("handover memory audit: %s", sp.memoryBudgetAudit())
		}
		if err == nil {
			if err = sp.writeRouterFiles(); err != nil {
				log.Printf("router files: %v", err)
			}
			sp.routerReadsFresh()
			err = sp.syncRouter(lctx)
		}
		// The tick that sent us here may have listed agents while the Router's
		// computer was still reconnecting (a hub restart, a node update): a
		// sync went through, so it answers now. Is the Router there after all?
		if err == nil {
			if live, ok := sp.liveAgents(lctx); ok {
				if a, alive := live[routerName]; alive {
					log.Printf("router: %s is running after all; keeping it", a.Pane)
					keep(prevLaunch.Name)
					return
				}
			}
		}
		var name string // the herdr name the new Router got, if it started
		kept := false
		if err == nil {
			sp.closeStaleRouterWorkspaces(lctx)
			var alias *LauncherAlias
			if strictAlias {
				alias, err = sp.s.aliasOn(lctx, machine, aliasName, kinds[kind])
			} else {
				alias = sp.launchAlias(lctx, machine, aliasName, kinds[kind], routerName)
				sp.noteAliasFallback(machine, aliasName, alias)
			}
			if err == nil {
				var pane, ws string
				pane, ws, err = sp.s.startAgentAs(lctx, machine, kinds[kind], routerName, sp.routerCwd(machine), routerLabel, alias, args)
				switch {
				case nameTaken(err) && pane != "":
					name, kept, err = sp.settleNameTaken(lctx, machine, pane, ws, kinds[kind], alias, args)
				case pane != "":
					name = routerName
				}
				var he *HerdrError
				if !kept && pane != "" && (err == nil || errors.As(err, &he) && he.Code == "agent_not_ready") {
					sp.s.herdr.RememberRun(pane, aliasModel(alias, model), effort)
				}
			}
		} else {
			err = fmt.Errorf("没能把 Collie 的目录同步到 %s：%w", machine, err)
		}
		if kept {
			keep("") // the Router that had the name all along carries on
			return
		}
		sp.mu.Lock()
		defer sp.mu.Unlock()
		if name != "" {
			sp.setRouterNameLocked(name)
		}
		var he *HerdrError
		if err != nil && !(errors.As(err, &he) && he.Code == "agent_not_ready") {
			if explicit {
				sp.routerFailTold = true
				sp.routerProblem = "Collie 启动失败，请检查运行它的电脑和 Agent。"
				sp.addEntryLocked("event", mainThread, "Collie 启动失败："+err.Error(), routerName, "error")
			} else if msg := sp.routerLaunchFailedLocked(machine, err); msg != "" {
				sp.addEntryLocked("event", mainThread, msg, routerName, "error")
			}
			return
		}
		if strictAlias {
			launch := sp.routerLaunchLocked()
			launch.StrictAlias = false
			sp.saveRouterLaunchLocked(launch)
		}
		sp.routerLaunchOKLocked()
		sp.resetRouterPaneLocked("")
		sp.saveRouterProgressLocked(sp.routerTurn, true)
		sp.addEntryLocked("event", mainThread, "Collie 已唤醒（"+kind+"）", routerName, "info")
	}()
}

func (sp *Super) RestartRouter(ctx context.Context) error {
	sp.mu.Lock()
	if sp.routerSwitch != nil || sp.routerRestarting || sp.routerLaunching || sp.routerBusySendingLocked() || sp.dream != nil ||
		sp.closingRetiredRouters[sp.routerMachineLocked()] != nil {
		sp.mu.Unlock()
		return errors.New("Collie 正在交接或重启，请稍后再试")
	}
	sp.routerRestarting = true
	sp.mu.Unlock()
	pane := ""
	var closeErr error
	if live, ok := sp.liveAgents(ctx); ok {
		if a, ok := live[routerName]; ok {
			pane = a.Pane
			p, err := sp.s.herdr.Pane(ctx, pane)
			switch {
			case err != nil:
				closeErr = err
			case p.WorkspaceID == "":
				closeErr = errors.New("无法确认 Collie 的工作区")
			default:
				closeErr = sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": p.WorkspaceID}, nil)
			}
		}
	}
	sp.mu.Lock()
	sp.routerRestarting = false
	if closeErr == nil {
		sp.resetRouterPaneLocked(pane)
		sp.routerLaunchAt = time.Time{}
		if sp.s != nil && sp.s.herdr != nil {
			sp.ensureRouterLocked(false, false)
		}
	}
	sp.mu.Unlock()
	return closeErr
}

// followLocked is the soonest one-off timer Collie set itself ("in 30m",
// "at …"): a follow-up. Routines like a weekday check are not one.
func (sp *Super) followLocked() *followView {
	var f *followView
	for _, t := range sp.st.Timers {
		if t.Enabled && t.Owner != "you" && (strings.HasPrefix(t.Spec, "in ") || strings.HasPrefix(t.Spec, "at ")) && t.NextRun.After(time.Now()) {
			if f == nil || t.NextRun.Before(f.Next) {
				f = &followView{Next: t.NextRun, NextText: clip(firstLine(t.Text), 80)}
			}
		}
	}
	return f
}

// routerReadFile keeps a copy of the ROUTER.md the running Collie read.
const routerReadFile = ".router-read.md"

// routerDocChanged: ROUTER.md was just written (a new build, new settings).
// The running Collie read it when its session began; if it now says
// something else, have it read it again.
func (sp *Super) routerDocChanged(dir string, doc []byte) {
	read, err := os.ReadFile(filepath.Join(dir, routerReadFile))
	if err != nil || bytes.Equal(read, doc) {
		return // no session has read it yet, or nothing changed
	}
	os.WriteFile(filepath.Join(dir, routerReadFile), doc, 0o600)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if t := sp.rereadTrig; t != nil && t.Status == "queued" {
		return // already asked
	}
	sp.rereadTrig = sp.ingestLocked("system", mainThread, "collie", "ROUTER.md changed (a new Collie build or new settings). Re-read it now and work by it from here on. Nothing to tell the human.", "", "", "")
}

// routerReadsFresh: a new session is starting and reads ROUTER.md as it is.
func (sp *Super) routerReadsFresh() {
	rs := &sp.rsync
	rs.rereadMu.Lock() // a sync finishing now must not ask about an older one
	defer rs.rereadMu.Unlock()
	rs.rereadGen++
	rs.reread = nil // it reads them anyway
	dir := sp.routerDir()
	if b, err := os.ReadFile(filepath.Join(dir, "ROUTER.md")); err == nil {
		os.WriteFile(filepath.Join(dir, routerReadFile), b, 0o600)
	}
	sp.mu.Lock()
	if t := sp.rereadTrig; t != nil && t.Status == "queued" {
		t.Status = "ignored" // it reads them anyway
	}
	sp.rereadTrig = nil
	sp.mu.Unlock()
}

func (sp *Super) writeRouterFiles() error {
	dir := sp.routerDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sp.mu.Lock()
	words := sp.st.Settings.ReplyChars
	defaults := sp.st.Settings.WorkerAgentSettings
	mode := "bypass"
	if sp.st.Settings.AskPermissions {
		mode = "ask-before-tool"
	}
	machine := sp.routerOnLocked()
	topicsDoc := ""
	if sp.topicsOnLocked() {
		topicsDoc = routerTopicsDoc
	}
	sp.mu.Unlock()
	tdir, tbin := sp.routerTarget(machine)
	if tdir == "" { // that computer's folder is not known yet: the first sync writes these
		sp.ensureMemory()
		return nil
	}
	layout := "   " + strings.ReplaceAll(memoryLayout, "\n", "\n   ")
	wbDoc := ""
	if sp.s.workbenchOn() {
		wbDoc = routerWBDoc
	}
	doc := strings.NewReplacer("{{LAYOUT}}", layout, "{{BIN}}", tbin, "{{WORDS}}", fmt.Sprint(words), "{{WDEFAULTS}}", workerDefaultsText(defaults), "{{BUDGET}}", fmt.Sprint(upFrontBudget>>10), "{{PERMS}}", mode).Replace(strings.NewReplacer("{{WB}}", wbDoc, "{{TOPICS}}", topicsDoc).Replace(routerDoc))
	for _, name := range []string{"ROUTER.md", "CLAUDE.md", "AGENTS.md", "GEMINI.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(doc), 0o600); err != nil {
			return err
		}
	}
	rs := &sp.rsync
	rs.rereadMu.Lock()
	rs.rereadGen++
	if machine == "" {
		rs.reread, rs.rereadFor = nil, ""
		sp.routerDocChanged(dir, []byte(doc))
	} else { // Collie reads its computer's copy: ask once a sync has sent this one
		rs.reread, rs.rereadFor = []byte(doc), machine
	}
	rs.rereadMu.Unlock()
	// Claude Code asks before every shell command; the router's whole job is
	// running the collie CLI and keeping memory/, so allow exactly that.
	perms, _ := json.MarshalIndent(map[string]any{"permissions": map[string]any{
		"allow": collieAllow(tbin, append(memoryRules(tdir),
			// Read-only peeks at a worker's terminal.
			"Bash(herdr agent read:*)", "Bash(herdr agent list:*)", "Bash(herdr agent get:*)", "Bash(herdr pane read:*)")...),
	}}, "", "  ")
	os.MkdirAll(filepath.Join(dir, ".claude"), 0o700)
	if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), perms, 0o600); err != nil {
		return err
	}
	sp.ensureMemory()
	sp.syncRouterNow()
	return nil
}

func workerDefaultsText(st WorkerAgentSettings) string {
	st.aliasOwnsModel()
	machine, cwd := st.WorkerMachine, st.WorkerCwd
	if machine == "" {
		machine = "hub"
	}
	if cwd == "" {
		cwd = "~"
	}
	text := fmt.Sprintf("kind %q, computer %q, cwd %q", st.WorkerKind, machine, cwd)
	if st.WorkerAlias != "" {
		text += fmt.Sprintf(", alias %q (supplies the model)", st.WorkerAlias)
	} else if st.WorkerModel != "" {
		text += fmt.Sprintf(", model %q", st.WorkerModel)
	} else {
		text += ", model chosen by the agent"
	}
	if st.WorkerEffort != "" {
		text += fmt.Sprintf(", effort %q", st.WorkerEffort)
	}
	return text
}

// closeStaleRouterWorkspaces removes router workspaces whose agent has exited
// or whose live agent is in this hub's router folder, leaving another Collie
// instance's live router workspace alone.
func (sp *Super) closeStaleRouterWorkspaces(ctx context.Context) {
	wss, err := sp.s.herdr.Workspaces(ctx)
	if err != nil {
		return
	}
	var cand []Workspace
	for _, ws := range wss {
		if ws.Label == routerLabel {
			cand = append(cand, ws)
		}
	}
	if len(cand) == 0 {
		return
	}
	panes, err := sp.s.herdr.Panes(ctx)
	if err != nil {
		return
	}
	byWS := map[string][]Pane{}
	for _, p := range panes {
		byWS[p.WorkspaceID] = append(byWS[p.WorkspaceID], p)
	}
	for _, ws := range cand {
		cwd := sp.routerCwd(machineOf(ws.ID))
		closeIt := true
		for _, p := range byWS[ws.ID] {
			if p.Agent != nil && (cwd == "" || deref(p.Cwd) != cwd) {
				closeIt = false
				break
			}
		}
		if closeIt {
			sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": ws.ID}, nil)
		}
	}
}

// routerArgsLocked: the extra launch flags plus the chosen model and effort.
func (sp *Super) routerArgsLocked() []string {
	st := sp.st.Settings
	args := append(append([]string{}, st.RouterArgs...), modelArgs(st.RouterKind, st.RouterModel, st.RouterEffort)...)
	return withBypass(args, st.RouterKind, st.AskPermissions)
}

// The model and effort the router was launched with, kept across hub restarts.
func (sp *Super) setRouterRun(run [2]string) {
	sp.routerRun = &run
	b, _ := json.Marshal(run)
	sp.db.Exec(`INSERT INTO kv(k,v) VALUES('router_run',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
}

// routerLaunch records where and with which options the Router last started,
// kept across hub restarts. Older hubs stored the bare machine id.
type routerLaunch struct {
	Machine     string               `json:"machine"`
	Alias       string               `json:"alias,omitempty"`
	Name        string               `json:"name,omitempty"`         // its herdr name when not routerName
	StrictAlias bool                 `json:"strict_alias,omitempty"` // a selected alias waiting for a successful launch
	Options     *routerLaunchOptions `json:"options,omitempty"`      // nil for launch records from older hubs
}

type routerLaunchOptions struct {
	Args           []string `json:"args,omitempty"`
	AskPermissions bool     `json:"ask_permissions,omitempty"`
}

func routerOptions(st Settings) *routerLaunchOptions {
	return &routerLaunchOptions{Args: st.RouterArgs, AskPermissions: st.AskPermissions}
}

// setRouterOn keeps the Router's herdr name: the running one is still known
// by it until a new launch has named its own.
func (sp *Super) setRouterOn(machine, alias string) {
	launch := sp.routerLaunchLocked()
	launch.Machine, launch.Alias, launch.StrictAlias = machine, alias, false
	sp.saveRouterLaunchLocked(launch)
}

func (sp *Super) saveRouterLaunchLocked(l routerLaunch) {
	sp.routerLaunched = &l
	if sp.db == nil {
		return
	}
	b, err := json.Marshal(sp.routerLaunched)
	if err == nil {
		_, err = sp.db.Exec(`INSERT INTO kv(k,v) VALUES('router_on',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
	}
	if err != nil {
		log.Printf("router_on: %v", err)
	}
}

func (sp *Super) routerLaunchLocked() routerLaunch {
	if sp.routerLaunched == nil {
		var l routerLaunch
		var raw string
		if sp.db != nil {
			if err := sp.db.QueryRow(`SELECT v FROM kv WHERE k='router_on'`).Scan(&raw); err != nil && !errors.Is(err, sql.ErrNoRows) {
				log.Printf("router_on: %v", err)
			}
		}
		if json.Unmarshal([]byte(raw), &l) != nil {
			l.Machine = raw
		}
		sp.routerLaunched = &l
	}
	return *sp.routerLaunched
}

func (sp *Super) routerOnLocked() string { return sp.routerLaunchLocked().Machine }

// noteAliasFallback: the alias asked for could not be used and the agent
// starts plainly; the record says so, so Collie shows as waiting for a restart.
func (sp *Super) noteAliasFallback(machine, asked string, used *LauncherAlias) {
	if asked == "" || used != nil {
		return
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.setRouterOn(machine, "")
}

func (sp *Super) routerRunLocked() *[2]string {
	if sp.routerRun == nil {
		var raw string
		var run [2]string
		if sp.db.QueryRow(`SELECT v FROM kv WHERE k='router_run'`).Scan(&raw) == nil && json.Unmarshal([]byte(raw), &run) == nil {
			sp.routerRun = &run
		}
	}
	return sp.routerRun
}
