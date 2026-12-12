package collie

import (
	"context"
	"time"
)

// endingSeen remembers one pane between fleet samples. The generation pins the
// snapshot to a session incarnation: when the same session resumes in another
// pane its generation advances, so a stale pane's later miss cannot rewrite the
// live session's lifecycle.
type endingSeen struct {
	Ended
	missed     int
	generation int
}

// endingsWatch holds watchEndings' cross-tick memory.
type endingsWatch struct {
	prev    map[string]*endingSeen
	liveGen map[string]int
}

func newEndingsWatch() *endingsWatch {
	return &endingsWatch{prev: map[string]*endingSeen{}, liveGen: map[string]int{}}
}

func endingSessionKey(machine, kind, session string) string {
	return machine + "|" + kind + "|" + session
}

// watchEndings polls the fleet and records agents that went away.
func (s *Server) watchEndings(ctx context.Context) {
	watch := newEndingsWatch()
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		st := s.state(c)
		cancel()
		if !st.OK {
			continue
		}
		s.processEndingsTick(watch, st, time.Now())
	}
}

// processEndingsTick runs one watchEndings sample against a fleet snapshot.
func (s *Server) processEndingsTick(watch *endingsWatch, st PaneState, at time.Time) {
	online := map[string]bool{"": true}
	for _, m := range st.Machines {
		if m.Online {
			online[m.ID] = true
		}
	}
	seenNow := map[string]bool{}
	// liveSessions holds the full session keys still represented by at least one
	// pane in this sample. A pane whose session also lives in another pane cannot
	// own the session's closure, even when its own snapshot goes stale.
	liveSessions := map[string]bool{}
	for _, a := range st.Agents {
		seenNow[a.PaneID] = true
		// The managed workspace label covers a Router still starting up.
		if a.IsRouter || a.WorkspaceLabel == routerLabel || a.Name == dreamName || a.WorkspaceLabel == dreamLabel || a.Session == "" {
			delete(watch.prev, a.PaneID)
			continue
		}
		kind := a.Kind
		if kind == "antigravity" {
			kind = "agy"
		}
		key := endingSessionKey(a.Machine, kind, a.Session)
		liveSessions[key] = true
		previousPane := watch.prev[a.PaneID]
		if previousPane == nil || previousPane.Session != a.Session {
			// A (re)appearing session starts a new generation and clears its
			// previous stopped state.
			watch.liveGen[key]++
			s.recordSessionRunning(kind, a.Machine, a.Session)
		}
		var previous *Ended
		if previousPane != nil && previousPane.Session == a.Session {
			cp := previousPane.Ended
			previous = &cp
		}
		watch.prev[a.PaneID] = &endingSeen{
			Ended:      s.endedAgent(a, kind, previous),
			generation: watch.liveGen[key],
		}
		s.forgetSession(kind, a.Machine, a.Session)
	}
	for id, p := range watch.prev {
		if seenNow[id] {
			continue
		}
		if !online[p.Machine] {
			continue // the machine went away, not the agent
		}
		// Two misses in a row: herdr can briefly drop an agent while it restarts.
		if p.missed++; p.missed < 2 {
			continue
		}
		delete(watch.prev, id)
		// Another pane of the same session is still sampled this round: this
		// pane's absence is a pane replacement, not a session closure.
		if liveSessions[endingSessionKey(p.Machine, p.Kind, p.Session)] {
			continue
		}
		// A sibling pane of the same session generation is still tracked even
		// though it missed this one sample. The session closes only once every
		// representing pane has missed twice in a row, so a single dropped fleet
		// sample cannot stop it while the other pane may reappear next tick.
		if watch.hasTrackedSibling(p) {
			continue
		}
		// The session resumed in another pane after this snapshot was taken:
		// this stale pane owns no closure and must not re-stop the live session.
		if watch.liveGen[endingSessionKey(p.Machine, p.Kind, p.Session)] != p.generation {
			continue
		}
		e := p.Ended
		e.Ended = at
		s.remember(&e)
	}
	watch.reclaimGenerations()
}

// hasTrackedSibling reports whether another tracked pane represents the same
// session generation as p. p itself has already been removed from prev.
func (w *endingsWatch) hasTrackedSibling(p *endingSeen) bool {
	key := endingSessionKey(p.Machine, p.Kind, p.Session)
	for _, other := range w.prev {
		if other.generation == p.generation &&
			endingSessionKey(other.Machine, other.Kind, other.Session) == key {
			return true
		}
	}
	return false
}

// reclaimGenerations drops generation keys no longer referenced by any tracked
// pane, so a long-running hub does not keep one counter per past session.
func (w *endingsWatch) reclaimGenerations() {
	referenced := make(map[string]bool, len(w.prev))
	for _, p := range w.prev {
		referenced[endingSessionKey(p.Machine, p.Kind, p.Session)] = true
	}
	for key := range w.liveGen {
		if !referenced[key] {
			delete(w.liveGen, key)
		}
	}
}
