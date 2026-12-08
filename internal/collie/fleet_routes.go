package collie

import (
	"context"
	"encoding/json"
)

func rawAgentNames(ctx context.Context) bool {
	v, _ := ctx.Value(rawAgentNamesKey{}).(bool)
	return v
}

func (h *Herdr) bumpNameRevLocked(name string) {
	if name == "" {
		return
	}
	h.nameSeq++
	if h.nameRev == nil {
		h.nameRev = map[string]uint64{}
	}
	h.nameRev[name] = h.nameSeq
}

func (h *Herdr) forgetRememberedName(pane, name string) {
	if h == nil || name == "" {
		return
	}
	h.mu.Lock()
	changed := false
	if pane != "" && h.named[pane] == name {
		delete(h.named, pane)
		changed = true
	}
	if pane == "" || h.names[name] == pane {
		delete(h.names, name)
	}
	for loc, lp := range h.located {
		if loc.name == name && (pane == "" || lp == pane) {
			delete(h.located, loc)
		}
	}
	h.bumpNameRevLocked(name)
	if changed {
		h.persistNamesLocked()
	}
	h.mu.Unlock()
}

// forgetRememberedNameOnMachine revokes remembered and cached route entries for
// name on machine unless backed by a raw-named pane in rawNamed, and advances
// nameRev so in-flight agent.list responses sampled earlier cannot restore them.
func (h *Herdr) forgetRememberedNameOnMachine(machine, name string, rawNamed map[string]bool) {
	if h == nil || name == "" {
		return
	}
	h.mu.Lock()
	changed := false
	for pane, remembered := range h.named {
		if remembered == name && machineOf(pane) == machine && !rawNamed[pane] {
			delete(h.named, pane)
			if h.names[name] == pane {
				delete(h.names, name)
			}
			changed = true
		}
	}
	if pane, ok := h.names[name]; ok && machineOf(pane) == machine && !rawNamed[pane] {
		delete(h.names, name)
	}
	for loc, lp := range h.located {
		if loc.name == name && loc.machine == machine && !rawNamed[lp] {
			delete(h.located, loc)
		}
	}
	h.bumpNameRevLocked(name)
	if changed {
		h.persistNamesLocked()
	}
	h.mu.Unlock()
}

// applyAgentListRoutes fills remembered names on merged items and updates the
// action routing indexes (h.names and h.located) from live-sampled machines.
//
// In a full live pass (fullLive), h.names and h.located are rebuilt in stable
// machine order while preserving entries modified after startNameSeq.
// In a partial live pass (partialLive, e.g. cached display reads where some
// remote machines served watch frames), watch-cached machines never write to
// either index, h.located is updated strictly per live machine, and h.names
// preserves any existing route owned by a non-live machine so cross-machine
// priority stays controlled by full live lists.
func (h *Herdr) applyAgentListRoutes(merged []json.RawMessage, rawNames, fullLive, partialLive bool, liveMachines map[string]bool, startNameSeq uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()

	var names map[string]string
	var located map[agentLocation]string
	if fullLive {
		names = map[string]string{}
		located = map[agentLocation]string{}
	} else if partialLive {
		names = make(map[string]string, len(h.names))
		for name, pane := range h.names {
			if !liveMachines[machineOf(pane)] || h.nameRev[name] > startNameSeq {
				names[name] = pane
			}
		}
		located = make(map[agentLocation]string, len(h.located))
		for loc, pane := range h.located {
			if !liveMachines[loc.machine] || h.nameRev[loc.name] > startNameSeq {
				located[loc] = pane
			}
		}
	}

	for i, it := range merged {
		var a map[string]any
		if json.Unmarshal(it, &a) != nil {
			continue
		}
		pane, _ := a["pane_id"].(string)
		name, _ := a["name"].(string)
		if !rawNames && name == "" && h.named[pane] != "" {
			name = h.named[pane]
			a["name"] = name
			merged[i], _ = json.Marshal(a)
		}
		if name == "" || pane == "" || h.nameRev[name] > startNameSeq {
			continue
		}
		paneMachine := machineOf(pane)
		if !fullLive && !(partialLive && liveMachines[paneMachine]) {
			continue
		}
		if existing, exists := names[name]; fullLive || !exists || liveMachines[machineOf(existing)] {
			names[name] = pane
		}
		if cwd, _ := a["cwd"].(string); cwd != "" && a["agent"] != nil {
			located[agentLocation{name, paneMachine, cwd}] = pane
		}
	}

	if fullLive {
		for name, rev := range h.nameRev {
			if rev > startNameSeq {
				if pane := h.names[name]; pane != "" {
					names[name] = pane
				}
			}
		}
		for loc, pane := range h.located {
			if h.nameRev[loc.name] > startNameSeq {
				located[loc] = pane
			}
		}
		h.names, h.located = names, located
	} else if partialLive {
		h.names, h.located = names, located
	}
}
