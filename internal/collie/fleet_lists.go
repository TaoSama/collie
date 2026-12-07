package collie

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"slices"
	"time"
)

func isTimeoutErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// fanOut runs a list call on every online machine and merges the results.
// The hub's machine failing is reported only when nothing else answered.
func (h *Herdr) fanOut(ctx context.Context, method string) (json.RawMessage, error) {
	raw, _, err := h.fanOutFrom(ctx, method)
	return raw, err
}

// AgentsListed is Agents with the machines that answered: an agent missing
// from the list may still run on the others.
// A scoped query restores remembered names without replacing the fleet index.
func (h *Herdr) AgentsListed(ctx context.Context, only ...string) ([]Agent, map[string]bool, error) {
	agents, answered, _, _, err := h.agentsListedDetailed(ctx, only...)
	return agents, answered, err
}

func (h *Herdr) agentsListedDetailed(ctx context.Context, only ...string) ([]Agent, map[string]bool, map[string]bool, map[string]time.Time, error) {
	raw, answered, timedOut, sampledAt, err := h.fanOutDetailed(ctx, "agent.list", only...)
	if err != nil {
		return nil, nil, timedOut, sampledAt, err
	}
	var r struct {
		Agents []Agent `json:"agents"`
	}
	err = json.Unmarshal(raw, &r)
	return r.Agents, answered, timedOut, sampledAt, err
}

// WorkspacesListed is Workspaces with the machines that answered.
func (h *Herdr) WorkspacesListed(ctx context.Context, only ...string) ([]Workspace, map[string]bool, error) {
	raw, answered, err := h.fanOutFrom(ctx, "workspace.list", only...)
	if err != nil {
		return nil, nil, err
	}
	var r struct {
		Workspaces []Workspace `json:"workspaces"`
	}
	err = json.Unmarshal(raw, &r)
	return r.Workspaces, answered, err
}

// PanesListed is Panes with the machines that answered.
func (h *Herdr) PanesListed(ctx context.Context, only ...string) ([]Pane, map[string]bool, error) {
	raw, answered, err := h.fanOutFrom(ctx, "pane.list", only...)
	if err != nil {
		return nil, nil, err
	}
	var r struct {
		Panes []Pane `json:"panes"`
	}
	err = json.Unmarshal(raw, &r)
	return r.Panes, answered, err
}

// skipListMachine omits the unavailable Router source during a recovery launch.
type skipListMachine struct{}

func (h *Herdr) fanOutFrom(ctx context.Context, method string, only ...string) (json.RawMessage, map[string]bool, error) {
	raw, answered, _, _, err := h.fanOutDetailed(ctx, method, only...)
	return raw, answered, err
}

func (h *Herdr) fanOutDetailed(ctx context.Context, method string, only ...string) (json.RawMessage, map[string]bool, map[string]bool, map[string]time.Time, error) {
	key := map[string]string{"workspace.list": "workspaces", "pane.list": "panes", "agent.list": "agents"}[method]
	ms := h.Machines()
	type res struct {
		id        string
		items     []json.RawMessage
		sampledAt time.Time
		timedOut  bool
		err       error
	}
	ch := make(chan res, len(ms))
	n := 0
	skip, skipping := ctx.Value(skipListMachine{}).(string)
	for _, m := range ms {
		if (len(only) > 0 && !slices.Contains(only, m.ID)) || (skipping && m.ID == skip) || (!m.Local && !m.Online) {
			continue
		}
		n++
		go func(m Machine) {
			mc, err := h.machine(m.ID)
			if err != nil {
				ch <- res{id: m.ID, err: err}
				return
			}
			// A node's own lists already carry the corrected statuses.
			raw, sampledAt, fresh := json.RawMessage(nil), time.Time{}, false
			if cachedLists(ctx) {
				raw, sampledAt, fresh = mc.snap.getWithAt(method)
			}
			if !fresh {
				sampledAt = time.Now()
				if raw, err = mc.conn.call(ctx, method, nil); err != nil {
					ch <- res{id: m.ID, err: err, timedOut: isTimeoutErr(err) || errors.Is(ctx.Err(), context.DeadlineExceeded)}
					return
				}
				if m.ID != "" {
					raw = suffixIDs(raw, m.ID)
				}
			}
			var body map[string][]json.RawMessage
			json.Unmarshal(raw, &body)
			items := body[key]
			if !fresh && (method == "agent.list" || method == "pane.list") {
				for i, it := range items {
					var a map[string]any
					if json.Unmarshal(it, &a) == nil && h.fixStatus(ctx, a) {
						items[i], _ = json.Marshal(a)
					}
				}
			}
			ch <- res{id: m.ID, items: items, sampledAt: sampledAt}
		}(m)
	}
	merged := []json.RawMessage{}
	var localErr error
	ok := 0
	byMachine := map[string][]json.RawMessage{}
	timedOut := map[string]bool{}
	sampledAt := map[string]time.Time{}
	for i := 0; i < n; i++ {
		r := <-ch
		if r.err != nil {
			if r.timedOut {
				timedOut[r.id] = true
			}
			if r.id == "" {
				localErr = r.err
			}
			continue
		}
		ok++
		byMachine[r.id] = r.items
		sampledAt[r.id] = r.sampledAt
	}
	if (len(only) == 0 || slices.Contains(only, "")) && (!skipping || skip != "") {
		h.mu.Lock()
		h.local.Online = localErr == nil
		h.mu.Unlock()
	}
	if ok == 0 && localErr != nil {
		return nil, nil, timedOut, sampledAt, localErr
	}
	for _, m := range ms { // stable order: hub machine first
		merged = append(merged, byMachine[m.ID]...)
	}
	if method == "agent.list" {
		names := map[string]string{}
		located := map[agentLocation]string{}
		h.mu.Lock()
		for i, it := range merged {
			var a map[string]any
			if json.Unmarshal(it, &a) != nil {
				continue
			}
			pane, _ := a["pane_id"].(string)
			name, _ := a["name"].(string)
			if name == "" && h.named[pane] != "" {
				name = h.named[pane]
				a["name"] = name
				merged[i], _ = json.Marshal(a)
			}
			if len(only) == 0 && name != "" && pane != "" {
				names[name] = pane
				if cwd, _ := a["cwd"].(string); cwd != "" && a["agent"] != nil {
					located[agentLocation{name, machineOf(pane), cwd}] = pane
				}
			}
		}
		if len(only) == 0 {
			h.names, h.located = names, located
		}
		h.mu.Unlock()
	}
	if method == "pane.list" {
		// Forget names of panes that are gone, on machines that answered.
		live := map[string]bool{}
		for _, it := range merged {
			var p struct {
				ID string `json:"pane_id"`
			}
			if json.Unmarshal(it, &p) == nil {
				live[p.ID] = true
			}
		}
		h.mu.Lock()
		changed := false
		for pane := range h.named {
			if _, ok := byMachine[machineOf(pane)]; ok && !live[pane] {
				delete(h.named, pane)
				changed = true
			}
		}
		if changed {
			h.persistNamesLocked()
		}
		h.mu.Unlock()
	}
	answered := make(map[string]bool, len(byMachine))
	for id := range byMachine {
		answered[id] = true
	}
	raw, err := json.Marshal(map[string]any{key: merged})
	return raw, answered, timedOut, sampledAt, err
}
