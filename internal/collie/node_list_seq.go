package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	nodeListsPath     = "/api/lists"
	nodeListSeqHeader = "X-Collie-List-Seq"
)

// nodeLists serves a source-ordered live list snapshot from a node over the
// tunnel HTTP API, sharing the same local pane.list gate and monotonic sequence
// counter as watchLists so hub can compare watch frames and live responses
// strictly by node-side sampling order.
func (s *Server) nodeLists(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("method") != "pane.list" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported list method"})
		return
	}
	panes, _, sampleVer, _, err := s.herdr.PanesSnapshot(r.Context(), "")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if panes == nil {
		panes = []Pane{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"panes": panes,
		"seq":   sampleVer[""].Seq,
	})
}

func callNodePaneList(ctx context.Context, client *http.Client) (json.RawMessage, uint64, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://node"+nodeListsPath+"?method=pane.list", nil)
	if err != nil {
		return nil, 0, false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, 0, true, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, 0, false, err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil && e.Error != "" {
			return nil, 0, false, fmt.Errorf("node pane.list: %s", e.Error)
		}
		return nil, 0, false, fmt.Errorf("node pane.list: HTTP %d", resp.StatusCode)
	}
	var env struct {
		Seq uint64 `json:"seq"`
	}
	_ = json.Unmarshal(body, &env)
	return json.RawMessage(body), env.Seq, false, nil
}

func decodeListItemsAndSeq(raw json.RawMessage, key, method string) ([]json.RawMessage, uint64, error) {
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, 0, err
	}
	rawItems, ok := body[key]
	if !ok {
		return nil, 0, fmt.Errorf("missing %q in %s response", key, method)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(rawItems, &items); err != nil {
		return nil, 0, err
	}
	var nodeSeq uint64
	if rawSeq, ok := body["seq"]; ok {
		_ = json.Unmarshal(rawSeq, &nodeSeq)
	}
	return items, nodeSeq, nil
}

func (s *listSnap) noNodeList() bool {
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.noNodeLists
}

func (s *listSnap) markNoNodeList() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.noNodeLists = true
	s.mu.Unlock()
}

// beginLiveAgentList stamps an uncached live agent.list query with the current
// agent sequence floor and a monotonic per-attachment Live tiebreaker so
// concurrent live agent reads sharing the same pane version are strictly
// ordered against each other while remaining strictly older than any
// subsequent watch frame with a higher node sequence.
func (s *listSnap) beginLiveAgentList() (baseSeq, liveSub uint64) {
	if s == nil {
		return 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.liveAgentSeq++
	if s.lists != nil {
		baseSeq = s.methodSeqLocked("agent.list")
	} else {
		baseSeq = s.maxNodeSeq
	}
	return baseSeq, s.liveAgentSeq
}

// setForSeq stores a watch frame from connGen. When nodeSeq > 0, ordering is
// governed per list by the node's monotonic sampling sequence so an older watch
// frame cannot overwrite a newer live pane sample (or an agent entry evicted by
// a newer pane change), while still letting newer workspace/agent samples
// update preserved lists when a live pane.list advanced maxNodeSeq ahead of the
// watch stream.
func (s *listSnap) setForSeq(connGen uint64, lists map[string]json.RawMessage, nodeSeq uint64) (changed, accepted bool) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if connGen < s.minGen {
		return false, false
	}
	if lists != nil && nodeSeq > 0 {
		if nodeSeq < s.maxNodeSeq {
			if s.lists == nil || s.at.IsZero() || time.Since(s.at) >= watchStale {
				return false, false
			}
			if s.methodAt == nil {
				s.methodAt = map[string]time.Time{}
			}
			if s.methodSeq == nil {
				s.methodSeq = map[string]uint64{}
			}
			applied := 0
			for k, v := range lists {
				if nodeSeq < s.methodSeqLocked(k) {
					continue
				}
				applied++
				if prev, ok := s.lists[k]; !ok || !bytes.Equal(v, prev) {
					changed = true
				}
				s.lists[k] = v
				s.methodAt[k] = now
				s.methodSeq[k] = nodeSeq
			}
			if applied == 0 {
				return false, false
			}
			s.at = now
			return changed, true
		}
		if nodeSeq > s.maxNodeSeq {
			s.maxNodeSeq = nodeSeq
		}
		if nodeSeq > s.nextSeq {
			s.nextSeq = nodeSeq
		}
	}
	changed = len(lists) != len(s.lists)
	for k, v := range lists {
		changed = changed || !bytes.Equal(v, s.lists[k])
	}
	s.lists, s.at = lists, now
	s.methodAt = nil
	s.methodSeq = nil
	if lists != nil {
		if nodeSeq > 0 {
			s.seq = nodeSeq
		} else {
			s.nextSeq++
			s.seq = s.nextSeq
		}
	} else {
		s.seq = 0
	}
	return changed, true
}

func normalizePaneList(raw json.RawMessage) (json.RawMessage, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var body struct {
		Panes []Pane `json:"panes"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return nil, false
	}
	if body.Panes == nil {
		body.Panes = []Pane{}
	}
	for i := range body.Panes {
		body.Panes[i].Revision = 0
		body.Panes[i].Focused = false
		body.Panes[i].Scroll = nil
	}
	b, err := json.Marshal(body.Panes)
	if err != nil {
		return nil, false
	}
	return b, true
}

func paneListEquivalent(a, b json.RawMessage) bool {
	na, okA := normalizePaneList(a)
	nb, okB := normalizePaneList(b)
	return okA && okB && bytes.Equal(na, nb)
}

// reconcileLiveNodeSeq compares a live pane.list response stamped with nodeSeq
// against watch frames already received for the same machine connection.
//
//   - If a strictly newer watch frame already arrived (nodeSeq < s.maxNodeSeq),
//     the active watch stream stays intact and, when adoptFresh is true and the
//     cached snapshot for method is fresh and newer, it is returned so the
//     caller uses the newer state instead of committing an older live response.
//   - If this live response is at least as new (nodeSeq >= s.maxNodeSeq),
//     maxNodeSeq advances to nodeSeq and only the cached entry for method is
//     updated (preserving still-fresh watch snapshots for other lists). When
//     pane.list actually changed relative to the cached watch frame, cached
//     agent.list is dropped so callers do not pair a newer pane status with an
//     older agent completion_seq, while workspace.list stays cached.
func (s *listSnap) reconcileLiveNodeSeq(nodeSeq uint64, method string, raw json.RawMessage, sampledAt time.Time, adoptFresh bool) (newer json.RawMessage, newerAt time.Time, newerSeq uint64, superseded bool) {
	if s == nil || nodeSeq == 0 {
		return nil, time.Time{}, 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if nodeSeq < s.maxNodeSeq {
		if adoptFresh {
			if rawCached, at, seq, fresh := s.entryLocked(method); fresh && seq > nodeSeq {
				return rawCached, at, seq, true
			}
		}
		return nil, time.Time{}, 0, false
	}
	s.maxNodeSeq = nodeSeq
	if nodeSeq > s.nextSeq {
		s.nextSeq = nodeSeq
	}
	if s.lists != nil {
		if s.at.IsZero() || time.Since(s.at) >= watchStale {
			s.lists = nil
			s.methodAt = nil
			s.methodSeq = nil
			s.at = time.Time{}
			s.seq = 0
		} else if len(raw) > 0 {
			if sampledAt.IsZero() {
				sampledAt = time.Now()
			}
			if s.methodAt == nil {
				s.methodAt = map[string]time.Time{}
			}
			if s.methodSeq == nil {
				s.methodSeq = map[string]uint64{}
			}
			prev, hadPrev := s.lists[method]
			same := hadPrev && method == "pane.list" && paneListEquivalent(prev, raw)
			if !same {
				s.lists[method] = raw
				if method == "pane.list" {
					delete(s.lists, "agent.list")
					delete(s.methodAt, "agent.list")
					s.methodSeq["agent.list"] = nodeSeq
				}
			}
			s.methodAt[method] = sampledAt
			s.methodSeq[method] = nodeSeq
		} else if s.methodSeqLocked(method) < nodeSeq {
			if s.methodSeq == nil {
				s.methodSeq = map[string]uint64{}
			}
			delete(s.lists, method)
			delete(s.methodAt, method)
			s.methodSeq[method] = nodeSeq
		}
	}
	return nil, time.Time{}, 0, false
}
