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
		// The session resumed in another pane after this snapshot was taken:
		// this stale pane owns no closure and must not re-stop the live session.
		if watch.liveGen[endingSessionKey(p.Machine, p.Kind, p.Session)] != p.generation {
			continue
		}
		e := p.Ended
		e.Ended = at
		s.remember(&e)
	}
}
