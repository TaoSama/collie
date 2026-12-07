package collie

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

const (
	superLiveAgentsTimeout     = 2 * time.Second
	superLiveAgentsColdTimeout = 5 * time.Second
	routerLiveCacheTTL         = 15 * time.Second
	closeRecordTTL             = 60 * time.Second
)

func isASCIIUint(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isLegacyCloseAlias reports whether localID uses Herdr's positional/legacy
// alias syntax (e.g. workspace "1" or pane "1-1", "1:p1", "w2-1") rather than
// a canonical stable ID. Positional aliases shift whenever earlier workspaces
// or panes close, so Hub must resolve them on the target machine's Herdr
// instead of guessing "w<N>" statically.
func isLegacyCloseAlias(method, localID string) bool {
	if localID == "" {
		return false
	}
	switch method {
	case "workspace.close":
		return isASCIIUint(localID)
	case "pane.close":
		ws, panePart, ok := strings.Cut(localID, ":")
		if !ok || ws == "" || panePart == "" {
			return true
		}
		return isASCIIUint(ws) || isASCIIUint(panePart)
	default:
		return false
	}
}

func (h *Herdr) resolveCloseTarget(ctx context.Context, mc *Machine, method, localID string) (string, bool) {
	if mc == nil || mc.conn == nil || localID == "" || ctx.Err() != nil {
		return "", false
	}
	switch method {
	case "workspace.close":
		raw, err := mc.conn.call(ctx, "workspace.get", map[string]any{"workspace_id": localID})
		if err == nil {
			var out struct {
				Workspace struct {
					ID string `json:"workspace_id"`
				} `json:"workspace"`
			}
			if json.Unmarshal(raw, &out) == nil && out.Workspace.ID != "" {
				return out.Workspace.ID, true
			}
		} else if notFound(err) || ctx.Err() != nil {
			return "", false
		}
		return resolveWorkspaceAliasFromList(ctx, mc, localID)
	case "pane.close":
		raw, err := mc.conn.call(ctx, "pane.get", map[string]any{"pane_id": localID})
		if err == nil {
			var out struct {
				Pane struct {
					ID string `json:"pane_id"`
				} `json:"pane"`
			}
			if json.Unmarshal(raw, &out) == nil && out.Pane.ID != "" {
				return out.Pane.ID, true
			}
		} else if notFound(err) || ctx.Err() != nil {
			return "", false
		}
		return resolvePaneAliasFromLists(ctx, mc, localID)
	default:
		return "", false
	}
}

func resolveWorkspaceAliasFromList(ctx context.Context, mc *Machine, localID string) (string, bool) {
	idx, err := strconv.Atoi(localID)
	if err != nil || idx <= 0 || ctx.Err() != nil {
		return "", false
	}
	raw, err := mc.conn.call(ctx, "workspace.list", nil)
	if err != nil {
		return "", false
	}
	var out struct {
		Workspaces []struct {
			ID     string `json:"workspace_id"`
			Number int    `json:"number"`
		} `json:"workspaces"`
	}
	if json.Unmarshal(raw, &out) != nil || len(out.Workspaces) == 0 {
		return "", false
	}
	hasNumber := false
	for _, ws := range out.Workspaces {
		if ws.Number > 0 {
			hasNumber = true
			if ws.Number == idx && ws.ID != "" {
				return ws.ID, true
			}
		}
	}
	if !hasNumber && idx <= len(out.Workspaces) && out.Workspaces[idx-1].ID != "" {
		return out.Workspaces[idx-1].ID, true
	}
	return "", false
}

func resolvePaneAliasFromLists(ctx context.Context, mc *Machine, localID string) (string, bool) {
	if ctx.Err() != nil {
		return "", false
	}
	if wsPart, panePart, ok := strings.Cut(localID, ":"); ok && wsPart != "" && panePart != "" {
		wsID := wsPart
		if isASCIIUint(wsPart) {
			var resolved bool
			wsID, resolved = resolveWorkspaceAliasFromList(ctx, mc, wsPart)
			if !resolved {
				return "", false
			}
		}
		raw, err := mc.conn.call(ctx, "pane.list", nil)
		if err != nil {
			return "", false
		}
		var out struct {
			Panes []struct {
				ID string `json:"pane_id"`
			} `json:"panes"`
		}
		if json.Unmarshal(raw, &out) != nil {
			return "", false
		}
		want := wsID + ":" + panePart
		for _, p := range out.Panes {
			if p.ID == want {
				return p.ID, true
			}
		}
		return "", false
	}
	if wsPart, paneIdxStr, ok := strings.Cut(localID, "-"); ok && wsPart != "" && isASCIIUint(paneIdxStr) {
		paneIdx, err := strconv.Atoi(paneIdxStr)
		if err != nil || paneIdx <= 0 {
			return "", false
		}
		wsID := wsPart
		if isASCIIUint(wsPart) {
			var resolved bool
			wsID, resolved = resolveWorkspaceAliasFromList(ctx, mc, wsPart)
			if !resolved {
				return "", false
			}
		}
		raw, err := mc.conn.call(ctx, "pane.list", nil)
		if err != nil {
			return "", false
		}
		var out struct {
			Panes []struct {
				ID          string `json:"pane_id"`
				WorkspaceID string `json:"workspace_id"`
			} `json:"panes"`
		}
		if json.Unmarshal(raw, &out) != nil {
			return "", false
		}
		seen := 0
		for _, p := range out.Panes {
			if p.WorkspaceID == wsID || wsPrefixOfPane(p.ID) == wsID {
				seen++
				if seen == paneIdx && p.ID != "" {
					return p.ID, true
				}
			}
		}
	}
	return "", false
}

func wsPrefixOfPane(pane string) string {
	local, machine := split(pane)
	ws, _, ok := strings.Cut(local, ":")
	if !ok || ws == "" {
		return ""
	}
	return join(ws, machine)
}

func matchesClosedTarget(pane, workspaceID, method, closedID string) bool {
	if closedID == "" {
		return true
	}
	_, closedMachine := split(closedID)
	_, paneMachine := split(pane)
	if closedMachine != paneMachine {
		return false
	}
	switch method {
	case "pane.close":
		return pane == closedID
	case "workspace.close":
		return workspaceID == closedID || wsPrefixOfPane(pane) == closedID
	default:
		return false
	}
}

type closedTarget struct {
	method string
	id     string
	seq    uint64
	at     time.Time
}

type machineCloses struct {
	seq   uint64
	items []closedTarget
}

func (h *Herdr) recordClose(machine, method, fullID string) {
	now := time.Now()
	h.closeMu.Lock()
	defer h.closeMu.Unlock()
	if h.closes == nil {
		h.closes = map[string]*machineCloses{}
	}
	mc := h.closes[machine]
	if mc == nil {
		mc = &machineCloses{}
		h.closes[machine] = mc
	}
	mc.seq++
	keep := mc.items[:0]
	for _, it := range mc.items {
		if now.Sub(it.at) <= closeRecordTTL {
			keep = append(keep, it)
		}
	}
	mc.items = append(keep, closedTarget{method: method, id: fullID, seq: mc.seq, at: now})
}

func (h *Herdr) machineCloseSeq(machine string) uint64 {
	if h == nil {
		return 0
	}
	h.closeMu.Lock()
	defer h.closeMu.Unlock()
	if mc := h.closes[machine]; mc != nil {
		return mc.seq
	}
	return 0
}

func (h *Herdr) targetClosedSince(machine, pane, ws string, sinceSeq uint64, sampledAt time.Time) bool {
	if h == nil {
		return false
	}
	h.closeMu.Lock()
	defer h.closeMu.Unlock()
	mc := h.closes[machine]
	if mc == nil {
		return false
	}
	for _, it := range mc.items {
		if !matchesClosedTarget(pane, ws, it.method, it.id) {
			continue
		}
		if it.seq > sinceSeq || (!sampledAt.IsZero() && sampledAt.Before(it.at)) {
			return true
		}
	}
	return false
}

type routerLiveCache struct {
	agent    liveAgent
	machine  string
	name     string
	gen      uint64
	closeSeq uint64
	at       time.Time
}

type routerCacheIdentity struct {
	gen      uint64
	machine  string
	name     string
	closeSeq uint64
}

func (sp *Super) herdrMachineCloseSeq(machine string) uint64 {
	if sp.s == nil || sp.s.herdr == nil {
		return 0
	}
	return sp.s.herdr.machineCloseSeq(machine)
}

func (sp *Super) routerClosedSince(machine, pane, ws string, sinceSeq uint64, sampledAt time.Time) bool {
	if sp.s == nil || sp.s.herdr == nil {
		return false
	}
	return sp.s.herdr.targetClosedSince(machine, pane, ws, sinceSeq, sampledAt)
}

func (sp *Super) invalidateRouterLiveLocked() {
	sp.routerCacheGen++
	sp.routerInvalidatedAt = time.Now()
	sp.routerLiveKnown = false
	sp.lastRouterLive = nil
}

func (sp *Super) routerCacheIdentity() routerCacheIdentity {
	sp.mu.Lock()
	gen, machine, name := sp.routerCacheGen, sp.routerOnLocked(), sp.routerAgentLocked()
	sp.mu.Unlock()
	return routerCacheIdentity{
		gen: gen, machine: machine, name: name,
		closeSeq: sp.herdrMachineCloseSeq(machine),
	}
}

func (sp *Super) routerIdentityCurrentLocked(id routerCacheIdentity, sampledAt time.Time) bool {
	if sp.routerCacheGen != id.gen || sp.routerOnLocked() != id.machine ||
		sp.routerAgentLocked() != id.name {
		return false
	}
	if !sampledAt.IsZero() && !sp.routerInvalidatedAt.IsZero() && sampledAt.Before(sp.routerInvalidatedAt) {
		return false
	}
	return true
}

func (sp *Super) routerLiveSampleValidLocked(id routerCacheIdentity, a liveAgent, sampledAt time.Time) bool {
	if !sp.routerIdentityCurrentLocked(id, sampledAt) || machineOf(a.Pane) != id.machine {
		return false
	}
	return !sp.routerClosedSince(id.machine, a.Pane, a.WorkspaceID, id.closeSeq, sampledAt)
}

func (sp *Super) recordRouterLive(id routerCacheIdentity, byName map[string]liveAgent, answered map[string]bool, sampledAt map[string]time.Time) {
	now := time.Now()
	sampleAt := sampledAt[id.machine]
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if !sp.routerIdentityCurrentLocked(id, sampleAt) {
		return
	}
	if a, ok := byName[routerName]; ok {
		if !sp.routerLiveSampleValidLocked(id, a, sampleAt) {
			return
		}
		cp := a
		sp.lastRouterLive = &routerLiveCache{
			agent: cp, machine: id.machine, name: id.name,
			gen: id.gen, closeSeq: id.closeSeq, at: now,
		}
		sp.routerLiveKnown = true
		sp.routerLiveKnownAt = now
		sp.routerLiveClose = id.closeSeq
		return
	}
	if answered[id.machine] {
		sp.lastRouterLive = nil
		sp.routerLiveKnown = true
		sp.routerLiveKnownAt = now
		sp.routerLiveClose = id.closeSeq
	}
}

func (sp *Super) hasFreshRouterCacheLocked(now time.Time) bool {
	if !sp.routerLiveKnown || now.Sub(sp.routerLiveKnownAt) > routerLiveCacheTTL {
		return false
	}
	if c := sp.lastRouterLive; c != nil {
		_, ok := sp.cachedRouterLiveLocked(now)
		return ok
	}
	return true
}

func (sp *Super) cachedRouterLiveLocked(now time.Time) (liveAgent, bool) {
	c := sp.lastRouterLive
	if c == nil {
		return liveAgent{}, false
	}
	if c.gen != sp.routerCacheGen || c.machine != sp.routerOnLocked() ||
		c.name != sp.routerAgentLocked() || now.Sub(c.at) > routerLiveCacheTTL {
		return liveAgent{}, false
	}
	if sp.routerClosedSince(c.machine, c.agent.Pane, c.agent.WorkspaceID, c.closeSeq, c.at) {
		return liveAgent{}, false
	}
	return c.agent, true
}
