package collie

import "time"

const (
	superLiveAgentsTimeout     = 2 * time.Second
	superLiveAgentsColdTimeout = 5 * time.Second
	routerLiveCacheTTL         = 15 * time.Second
)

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

func (sp *Super) herdrCloseSeq() uint64 {
	if sp.s == nil || sp.s.herdr == nil {
		return 0
	}
	return sp.s.herdr.closeSeq.Load()
}

func (sp *Super) herdrCloseAt() time.Time {
	if sp.s == nil || sp.s.herdr == nil {
		return time.Time{}
	}
	if ns := sp.s.herdr.closeAt.Load(); ns > 0 {
		return time.Unix(0, ns)
	}
	return time.Time{}
}

func (sp *Super) invalidateRouterLiveLocked() {
	sp.routerCacheGen++
	sp.routerInvalidatedAt = time.Now()
	sp.routerLiveKnown = false
	sp.lastRouterLive = nil
}

func (sp *Super) routerCacheIdentity() routerCacheIdentity {
	closeSeq := sp.herdrCloseSeq()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return routerCacheIdentity{
		gen: sp.routerCacheGen, machine: sp.routerOnLocked(),
		name: sp.routerAgentLocked(), closeSeq: closeSeq,
	}
}

func (sp *Super) routerSampleValidLocked(id routerCacheIdentity, sampledAt time.Time) bool {
	if sp.routerCacheGen != id.gen || sp.routerOnLocked() != id.machine ||
		sp.routerAgentLocked() != id.name || sp.herdrCloseSeq() != id.closeSeq {
		return false
	}
	if !sampledAt.IsZero() {
		if !sp.routerInvalidatedAt.IsZero() && sampledAt.Before(sp.routerInvalidatedAt) {
			return false
		}
		if closeAt := sp.herdrCloseAt(); !closeAt.IsZero() && sampledAt.Before(closeAt) {
			return false
		}
	}
	return true
}

func (sp *Super) recordRouterLive(id routerCacheIdentity, byName map[string]liveAgent, answered map[string]bool, sampledAt map[string]time.Time) {
	now := time.Now()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if !sp.routerSampleValidLocked(id, sampledAt[id.machine]) {
		return
	}
	if a, ok := byName[routerName]; ok {
		if machineOf(a.Pane) != id.machine {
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
	if !sp.routerLiveKnown || sp.routerLiveClose != sp.herdrCloseSeq() {
		return false
	}
	return now.Sub(sp.routerLiveKnownAt) <= routerLiveCacheTTL
}

func (sp *Super) cachedRouterLiveLocked(now time.Time) (liveAgent, bool) {
	c := sp.lastRouterLive
	if c == nil {
		return liveAgent{}, false
	}
	if c.gen != sp.routerCacheGen || c.machine != sp.routerOnLocked() ||
		c.name != sp.routerAgentLocked() || c.closeSeq != sp.herdrCloseSeq() ||
		now.Sub(c.at) > routerLiveCacheTTL {
		return liveAgent{}, false
	}
	return c.agent, true
}
