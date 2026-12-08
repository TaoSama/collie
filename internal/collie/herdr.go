package collie

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var herdrReaderPool = sync.Pool{
	New: func() any { return bufio.NewReaderSize(nil, 256*1024) },
}

// herdrConn is a minimal client for one herdr socket API: newline-delimited
// JSON requests of the form {"id","method","params"} answered by
// {"id","result"} or {"id","error":{"code","message"}}. dial reaches the socket
// either directly (this machine) or through a node tunnel (another machine).
type herdrConn struct {
	dial func(ctx context.Context) (net.Conn, error)
	seq  atomic.Uint64
}

func unixDialer(socket string) func(ctx context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		c, err := dialHerdr(ctx, socket)
		if err != nil {
			return nil, fmt.Errorf("herdr socket unavailable (is `herdr server` running?): %w", err)
		}
		return c, nil
	}
}

var startHerdrServerFn = startHerdrServer

func defaultHerdrSocket(home string) string {
	return filepath.Join(home, ".config/herdr/herdr.sock")
}

func canAutoStartHerdr(socket string) bool {
	if socket == "" || os.Getenv("COLLIE_NO_AUTO_HERDR") == "1" {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	got, ok := resolveHerdrSocketPath(socket)
	if !ok {
		return false
	}
	want, ok := resolveHerdrSocketPath(defaultHerdrSocket(home))
	if !ok {
		return false
	}
	return got == want
}

// resolveHerdrSocketPath resolves existing symlinks component-by-component
// before handling "..", so symlink aliases match the default socket while
// paths like "<home>/link/../.config/herdr/herdr.sock" are not lexically
// collapsed onto the default socket.
func resolveHerdrSocketPath(path string) (string, bool) {
	if path == "" || strings.HasSuffix(path, string(filepath.Separator)) {
		return "", false
	}
	var cur, rest string
	if filepath.IsAbs(path) {
		vol := filepath.VolumeName(path)
		cur = vol + string(filepath.Separator)
		rest = strings.TrimPrefix(path[len(vol):], string(filepath.Separator))
	} else {
		wd, err := os.Getwd()
		if err != nil {
			return "", false
		}
		if resolved, err := filepath.EvalSymlinks(wd); err == nil {
			wd = resolved
		}
		cur = wd
		rest = path
	}

	missing := false
	for _, seg := range strings.Split(rest, string(filepath.Separator)) {
		switch seg {
		case "", ".":
			continue
		case "..":
			if missing {
				return "", false
			}
			fi, err := os.Stat(cur)
			if err != nil || !fi.IsDir() {
				return "", false
			}
			cur = filepath.Dir(cur)
		default:
			next := filepath.Join(cur, seg)
			if missing {
				cur = next
				continue
			}
			if resolved, err := filepath.EvalSymlinks(next); err == nil {
				cur = resolved
			} else if errors.Is(err, os.ErrNotExist) {
				if _, lerr := os.Lstat(next); lerr == nil {
					return "", false
				}
				missing = true
				cur = next
			} else {
				return "", false
			}
		}
	}
	return filepath.Clean(cur), true
}

// dialHerdr connects to this computer's herdr. When the default socket has
// nothing listening (e.g. after a restart or logout), start herdr's server in
// the background and try again. Non-default sockets and COLLIE_NO_AUTO_HERDR=1
// return the original dial error without starting herdr.
func dialHerdr(ctx context.Context, socket string) (net.Conn, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", socket)
	// Only a socket that isn't there (or that nobody listens on) means herdr
	// isn't running; a dial that ran out of time is just late.
	if err == nil || !(errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED)) || !canAutoStartHerdr(socket) || !startHerdrServerFn() {
		return c, err
	}
	for i := 0; i < 40; i++ {
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(250 * time.Millisecond):
		}
		if c, err2 := d.DialContext(ctx, "unix", socket); err2 == nil {
			return c, nil
		}
	}
	return nil, err
}

var herdrStarted atomic.Int64 // unix seconds of the last start we made

const herdrScopeStartupWindow = 2 * time.Second

// startHerdrServer runs `herdr server` detached, at most once in 30s.
func startHerdrServer() bool {
	now := time.Now().Unix()
	last := herdrStarted.Load()
	if now-last < 30 || !herdrStarted.CompareAndSwap(last, now) {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		log.Printf("start herdr server: %v", err)
		return false
	}
	bin := findBin("herdr", home)
	if bin == "" {
		return false
	}
	return launchHerdrServer(bin, home)
}

func launchHerdrServer(bin, home string) bool {
	if runtime.GOOS == "linux" {
		// setsid alone leaves herdr in the service's cgroup.
		cmd := exec.Command("systemd-run", "--user", "--scope", "--collect", "--quiet", "--description=herdr server", "--", bin, "server")
		err := startDetachedHerdrCommand(cmd, home)
		if err == nil {
			retryUntil := time.Now().Add(herdrScopeStartupWindow)
			log.Printf("starting herdr server via systemd-run (pid %d)", cmd.Process.Pid)
			go func() {
				if herdrScopeFailedEarly(cmd, retryUntil) {
					log.Print("retrying herdr server directly")
					startHerdrDirectly(bin, home)
				}
			}()
			return true
		}
		log.Printf("start herdr server in systemd scope: %v; retrying herdr server directly", err)
	}
	return startHerdrDirectly(bin, home)
}

func herdrScopeFailedEarly(cmd *exec.Cmd, retryUntil time.Time) bool {
	if err := cmd.Wait(); err != nil {
		log.Printf("herdr server in systemd scope exited: %v", err)
		// An early failure can be a missing or unreachable user bus.
		return time.Now().Before(retryUntil)
	}
	return false
}

func startHerdrDirectly(bin, home string) bool {
	cmd := exec.Command(bin, "server")
	if err := startDetachedHerdrCommand(cmd, home); err != nil {
		log.Printf("start herdr server: %v", err)
		return false
	}
	log.Printf("herdr was not running: started `herdr server` (pid %d)", cmd.Process.Pid)
	go func() {
		if err := cmd.Wait(); err != nil {
			log.Printf("herdr server exited: %v", err)
		}
	}()
	return true
}

func startDetachedHerdrCommand(cmd *exec.Cmd, home string) error {
	cmd.Dir = home
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // outlives us, like the one a terminal starts
	return cmd.Start()
}

type HerdrError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *HerdrError) Error() string { return e.Code + ": " + e.Message }

// call sends one request on a fresh connection and returns the raw result.
func (h *herdrConn) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if params == nil {
		params = map[string]any{}
	}
	conn, err := h.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	} else {
		conn.SetDeadline(time.Now().Add(30 * time.Second))
	}

	id := "co-" + strconv.FormatUint(h.seq.Add(1), 10)
	req, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return nil, err
	}

	r := herdrReaderPool.Get().(*bufio.Reader)
	r.Reset(conn)
	defer func() {
		r.Reset(nil)
		herdrReaderPool.Put(r)
	}()
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return nil, fmt.Errorf("herdr %s: %w", method, err)
		}
		var env struct {
			ID     string          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *HerdrError     `json:"error"`
		}
		if json.Unmarshal(line, &env) != nil || env.ID != id {
			continue
		}
		if env.Error != nil {
			return nil, env.Error
		}
		return env.Result, nil
	}
}

// ---- typed views over the parts of the API Collie uses ----

type Workspace struct {
	ID          string `json:"workspace_id"`
	Label       string `json:"label"`
	Number      int    `json:"number"`
	AgentStatus string `json:"agent_status"`
	PaneCount   int    `json:"pane_count"`
	Focused     bool   `json:"focused"`
}

type Pane struct {
	ID            string      `json:"pane_id"`
	WorkspaceID   string      `json:"workspace_id"`
	TabID         string      `json:"tab_id"`
	Agent         *string     `json:"agent"`
	DisplayAgent  *string     `json:"display_agent"`
	AgentStatus   string      `json:"agent_status"`
	Cwd           *string     `json:"cwd"`
	ForegroundCwd *string     `json:"foreground_cwd"`
	Title         *string     `json:"terminal_title_stripped"`
	Revision      uint64      `json:"revision"`
	Focused       bool        `json:"focused"`
	Scroll        *PaneScroll `json:"scroll"`
}

// PaneScroll is herdr's scrollback for a pane: none (0) while a program
// draws on the alternate screen.
type PaneScroll struct {
	MaxOffset uint64 `json:"max_offset_from_bottom"`
}

type Agent struct {
	Name          *string `json:"name"`
	PaneID        string  `json:"pane_id"`
	WorkspaceID   string  `json:"workspace_id"`
	Agent         *string `json:"agent"`
	DisplayAgent  *string `json:"display_agent"`
	AgentStatus   string  `json:"agent_status"`
	Cwd           *string `json:"cwd"`
	Ready         bool    `json:"interactive_ready"`
	LaunchPending bool    `json:"launch_pending"`
	StateSeq      uint64  `json:"state_change_seq"`
	CompletionSeq uint64  `json:"completion_seq"`
	TerminalTitle string  `json:"terminal_title_stripped"`
	Session       *struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	} `json:"agent_session"`
}

type ReadResult struct {
	Text      string `json:"text"`
	Revision  uint64 `json:"revision"`
	Truncated bool   `json:"truncated"`
}

type Rect struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type PaneProcessInfo struct {
	PaneID              string `json:"pane_id"`
	ShellPID            int    `json:"shell_pid"`
	TTY                 string `json:"tty"`
	ForegroundProcesses []struct {
		PID int `json:"pid"`
	} `json:"foreground_processes"`
}

func (h *Herdr) Workspaces(ctx context.Context) ([]Workspace, error) {
	var r struct {
		Workspaces []Workspace `json:"workspaces"`
	}
	err := h.Call(ctx, "workspace.list", nil, &r)
	return r.Workspaces, err
}

func (h *Herdr) Panes(ctx context.Context) ([]Pane, error) {
	var r struct {
		Panes []Pane `json:"panes"`
	}
	err := h.Call(ctx, "pane.list", nil, &r)
	return r.Panes, err
}

func (h *Herdr) Agents(ctx context.Context) ([]Agent, error) {
	var r struct {
		Agents []Agent `json:"agents"`
	}
	err := h.Call(ctx, "agent.list", nil, &r)
	return r.Agents, err
}

func (h *Herdr) Pane(ctx context.Context, id string) (Pane, error) {
	var r struct {
		Pane Pane `json:"pane"`
	}
	err := h.Call(ctx, "pane.get", map[string]any{"pane_id": id}, &r)
	return r.Pane, err
}

const (
	herdrPaneSendText = "pane.send_text"
	herdrPaneSendKeys = "pane.send_keys"
)

func (h *Herdr) SendText(ctx context.Context, paneID, text string) error {
	return h.Call(ctx, herdrPaneSendText, map[string]any{"pane_id": paneID, "text": text}, nil)
}

func (h *Herdr) SendKeys(ctx context.Context, paneID string, keys ...string) error {
	return h.Call(ctx, herdrPaneSendKeys, map[string]any{"pane_id": paneID, "keys": keys}, nil)
}

// Type types a line at a pane's prompt and presses enter.
func (h *Herdr) Type(ctx context.Context, pane, text string) error {
	if err := h.SendText(ctx, pane, text); err != nil {
		return err
	}
	return h.SendKeys(ctx, pane, "enter")
}

func (h *Herdr) Read(ctx context.Context, paneID, source, format string, lines int) (ReadResult, error) {
	p := map[string]any{"pane_id": paneID, "source": source, "format": format, "strip_ansi": format != "ansi"}
	if lines > 0 {
		p["lines"] = lines
	}
	var r struct {
		Read ReadResult `json:"read"`
	}
	err := h.Call(ctx, "pane.read", p, &r)
	return r.Read, err
}

// ReadFast runs an idempotent local pane.read with optional hedging: if herdr
// hasn't answered within hedgeAfter (e.g. its occasional 100ms accept-loop
// stall on a fresh socket), a second read is fired on a fresh connection and
// the first response wins. Remote panes and zero hedgeAfter call Read directly.
func (h *Herdr) ReadFast(ctx context.Context, paneID, source, format string, lines int, hedgeAfter time.Duration) (ReadResult, error) {
	if hedgeAfter <= 0 || machineOf(paneID) != "" {
		return h.Read(ctx, paneID, source, format, lines)
	}
	type resErr struct {
		res ReadResult
		err error
	}
	hctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ch := make(chan resErr, 2)
	fire := func() {
		r, e := h.Read(hctx, paneID, source, format, lines)
		ch <- resErr{r, e}
	}
	go fire()
	timer := time.NewTimer(hedgeAfter)
	defer timer.Stop()
	select {
	case out := <-ch:
		return out.res, out.err
	case <-timer.C:
		go fire()
		out := <-ch
		return out.res, out.err
	}
}

func (h *Herdr) PaneSize(ctx context.Context, paneID string) (Rect, error) {
	var r struct {
		Layout struct {
			Panes []struct {
				ID   string `json:"pane_id"`
				Rect Rect   `json:"rect"`
			} `json:"panes"`
		} `json:"layout"`
	}
	if err := h.Call(ctx, "pane.layout", map[string]any{"pane_id": paneID}, &r); err != nil {
		return Rect{}, err
	}
	for _, p := range r.Layout.Panes {
		if p.ID == paneID {
			return p.Rect, nil
		}
	}
	return Rect{Width: 120, Height: 40}, nil
}

func (h *Herdr) PaneProcessInfo(ctx context.Context, paneID string) (PaneProcessInfo, error) {
	var r struct {
		ProcessInfo PaneProcessInfo `json:"process_info"`
	}
	err := h.Call(ctx, "pane.process_info", map[string]any{"pane_id": paneID}, &r)
	return r.ProcessInfo, err
}

// CreateWorkspace opens a new workspace (one shell pane) without stealing the
// TUI user's focus and returns its root pane id.
func (h *Herdr) CreateWorkspace(ctx context.Context, machine, cwd, label string) (workspaceID, paneID string, err error) {
	return h.createWorkspace(ctx, machine, cwd, label, nil)
}

func (h *Herdr) createWorkspace(ctx context.Context, machine, cwd, label string, env map[string]string) (workspaceID, paneID string, err error) {
	var r struct {
		Workspace struct {
			ID string `json:"workspace_id"`
		} `json:"workspace"`
		RootPane struct {
			ID string `json:"pane_id"`
		} `json:"root_pane"`
	}
	p := map[string]any{"label": label, "focus": false, "_machine": machine}
	if len(env) > 0 {
		p["env"] = env
	}
	if cwd != "" {
		p["cwd"] = cwd
	}
	err = h.Call(ctx, "workspace.create", p, &r)
	return r.Workspace.ID, r.RootPane.ID, err
}
