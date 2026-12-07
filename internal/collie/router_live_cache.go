package collie

import (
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

// normalizeHerdrWorkspace maps canonical "w1" and legacy numeric alias "1" -> "w1".
func normalizeHerdrWorkspace(local string) (string, bool) {
	if len(local) >= 2 && local[0] == 'w' && isASCIIUint(local[1:]) {
		return local, true
	}
	if isASCIIUint(local) {
		return "w" + local, true
	}
	return "", false
}

// normalizeHerdrPane maps canonical "w1:p1" and legacy aliases ("w1-1", "1-1", "1:1", "1:p1") -> "w1:p1".
func normalizeHerdrPane(local string) (string, bool) {
	if ws, p, ok := strings.Cut(local, ":"); ok {
		if nw, wok := normalizeHerdrWorkspace(ws); wok {
			if len(p) >= 2 && p[0] == 'p' && isASCIIUint(p[1:]) {
				return nw + ":" + p, true
			}
			if isASCIIUint(p) {
				return nw + ":p" + p, true
			}
		}
	}
	if ws, p, ok := strings.Cut(local, "-"); ok {
		if nw, wok := normalizeHerdrWorkspace(ws); wok && isASCIIUint(p) {
			return nw + ":p" + p, true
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
	closedLocal, closedMachine := split(closedID)
	paneLocal, paneMachine := split(pane)
	if closedMachine != paneMachine {
		return false
	}
	switch method {
	case "pane.close":
		if pane == closedID {
			return true
		}
		if nc, cok := normalizeHerdrPane(closedLocal); cok {
			if np, pok := normalizeHerdrPane(paneLocal); pok {
				return nc == np
			}
		}
		return false
	case "workspace.close":
		if workspaceID == closedID || wsPrefixOfPane(pane) == closedID {
			return true
		}
		if nc, cok := normalizeHerdrWorkspace(closedLocal); cok {
			wsLocal, _ := split(workspaceID)
			if nw, wok := normalizeHerdrWorkspace(wsLocal); wok && nw == nc {
				return true
			}
			prefLocal, _ := split(wsPrefixOfPane(pane))
			if np, pok := normalizeHerdrWorkspace(prefLocal); pok && np == nc {
				return true
			}
		}
		return false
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
