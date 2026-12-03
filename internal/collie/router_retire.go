package collie

import (
	"context"
	"fmt"
	"log"
	"maps"
)

type retiredRouter struct {
	Name string `json:"name"`
	Cwd  string `json:"cwd,omitempty"`
}

// Persist the cleanup before moving off a machine that cannot close its pane.
func (sp *Super) retireRouterLocked(machine string) error {
	if sp.st.retiredRouters == nil {
		sp.st.retiredRouters = map[string]retiredRouter{}
	}
	prior, hadPrior := sp.st.retiredRouters[machine]
	sp.st.retiredRouters[machine] = retiredRouter{sp.routerAgentLocked(), sp.routerCwd(machine)}
	sp.changed()
	if err := sp.flushLocked(); err != nil {
		if hadPrior {
			sp.st.retiredRouters[machine] = prior
		} else {
			delete(sp.st.retiredRouters, machine)
		}
		return fmt.Errorf("无法保存原会话的清理记录：%w", err)
	}
	return nil
}

func (sp *Super) closeRetiredRouters(ctx context.Context, agents []Agent, answered map[string]bool) {
	sp.mu.Lock()
	pending := maps.Clone(sp.st.retiredRouters)
	active := sp.routerOnLocked()
	sp.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, tickListWait)
	defer cancel()
	for machine, retired := range pending {
		if machine == active || !answered[machine] {
			continue
		}
		workspaces, ok := sp.retiredRouterWorkspaces(ctx, agents, machine, retired)
		if !ok {
			continue
		}
		sp.mu.Lock()
		if machine != sp.routerOnLocked() && !sp.routerRestarting && sp.st.retiredRouters[machine] == retired {
			closed := true
			for _, id := range workspaces {
				if !sp.closeWorkspace(ctx, id) {
					closed = false
				}
			}
			if closed {
				delete(sp.st.retiredRouters, machine)
				sp.changed()
			}
		}
		sp.mu.Unlock()
	}
}

func (sp *Super) retiredRouterWorkspaces(ctx context.Context, agents []Agent, machine string, retired retiredRouter) ([]string, bool) {
	cwd := retired.Cwd
	if cwd == "" {
		// A hub restarted before its first sync may not know the old directory.
		// Discover it without importing the retired Router's files.
		client, err := sp.s.herdr.Client(machine)
		if err != nil {
			log.Printf("find retired Router on %q: %v", machine, err)
			return nil, false
		}
		var remote struct{ Dir string }
		if err := nodeJSON(ctx, client, "GET", "/api/router/files", nil, &remote); err != nil {
			log.Printf("find retired Router on %q: %v", machine, err)
			return nil, false
		}
		cwd = remote.Dir
	}
	var ids []string
	for _, a := range agents {
		if a.WorkspaceID != "" && machineOf(a.WorkspaceID) == machine && isRouterAgent(a, retired.Name, machine, cwd) {
			ids = append(ids, a.WorkspaceID)
		}
	}
	return ids, true
}
