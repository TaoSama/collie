package collie

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"
)

type codexPaneBinding struct {
	Name    string `json:"name"`
	Session string `json:"session"`
}

func (b codexPaneBinding) forWorker(name string) string {
	if b.Name == name {
		return b.Session
	}
	return ""
}

func (s *Server) codexPaneSession(a Agent) string {
	if id := workerAgentSession(a); id != "" {
		return id
	}
	return s.codexIDByTitle(a.TerminalTitle, deref(a.Cwd))
}

const nodeCodexSessionsPath = "/api/codex/sessions"

func (s *Server) nodeCodexSessions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.localCodexSessions(r.Context(), r.URL.Query()["pane"]))
}

func (s *Server) localCodexSessions(ctx context.Context, panes []string) map[string]codexPaneBinding {
	bindings := map[string]codexPaneBinding{}
	agents, _, err := s.herdr.AgentsListed(ctx, "")
	if err != nil {
		return bindings
	}
	for _, a := range agents {
		if ctx.Err() != nil {
			break
		}
		if name := deref(a.Name); name != "" && deref(a.Agent) == "codex" && slices.Contains(panes, a.PaneID) {
			if id := s.codexPaneSession(a); id != "" {
				bindings[a.PaneID] = codexPaneBinding{Name: name, Session: id}
			}
		}
	}
	return bindings
}

func (s *Server) codexSessions(ctx context.Context, machine string, panes []string) map[string]codexPaneBinding {
	if machine == "" {
		return s.localCodexSessions(ctx, panes)
	}
	client, err := s.herdr.Client(machine)
	if err != nil {
		return nil
	}
	var bindings map[string]codexPaneBinding
	q := url.Values{"pane": panes}
	if err := nodeJSON(ctx, client, "GET", nodeCodexSessionsPath+"?"+q.Encode(), nil, &bindings); err != nil {
		return nil
	}
	return bindings
}

// A slow node gets only this part of the tick to resolve missing session IDs.
const workerSessionLookupWait = time.Second

func (sp *Super) resolveWorkerSessions(parent context.Context, live map[string]liveAgent) {
	byMachine := map[string]map[string]string{}
	sp.mu.Lock()
	for name, w := range sp.st.Workers {
		a := live[name]
		if w.Ended || w.Stopped || w.stopping || w.Session != "" || kinds[w.Kind] != "codex" ||
			a.Kind != "codex" || a.Session != "" || a.Pane == "" || a.Pane != w.PaneID {
			continue
		}
		pane, machine := split(a.Pane)
		machine = cmp.Or(machine, w.Machine)
		if byMachine[machine] == nil {
			byMachine[machine] = map[string]string{}
		}
		byMachine[machine][name] = pane
	}
	sp.mu.Unlock()

	ctx, cancel := context.WithTimeout(parent, workerSessionLookupWait)
	defer cancel()
	var lookups sync.WaitGroup
	for machine, panes := range byMachine {
		lookups.Go(func() {
			bindings := sp.s.codexSessions(ctx, machine, slices.Collect(maps.Values(panes)))
			for name, pane := range panes {
				panes[name] = bindings[pane].forWorker(name)
			}
		})
	}
	lookups.Wait()
	for _, sessions := range byMachine {
		for name, id := range sessions {
			a := live[name]
			a.TitleSession = id
			live[name] = a
		}
	}
}
