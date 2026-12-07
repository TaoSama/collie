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

// setForSeq stores a watch frame from connGen. When nodeSeq > 0, ordering is
// governed by the node's own monotonic sampling sequence so an older watch
// frame cannot overwrite a newer live or watch sample.
func (s *listSnap) setForSeq(connGen uint64, lists map[string]json.RawMessage, nodeSeq uint64) (changed, accepted bool) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if connGen < s.minGen {
		return false, false
	}
	if lists != nil && nodeSeq > 0 {
		if nodeSeq < s.maxNodeSeq {
			return false, false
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

// reconcileLiveNodeSeq compares a live pane.list response stamped with nodeSeq
// against watch frames already received for the same machine connection.
//
//   - If a strictly newer watch frame already arrived (nodeSeq < s.maxNodeSeq),
//     the active watch stream stays intact and, when adoptFresh is true and the
//     cached watch frame is fresh, it is returned so the caller uses the newer
//     state instead of committing an older live response.
//   - If this live response is at least as new (nodeSeq >= s.maxNodeSeq),
//     maxNodeSeq advances to nodeSeq and any older cached watch snapshot
//     (s.seq < nodeSeq) is cleared so subsequent reads cannot observe stale
//     lists from an earlier sample.
func (s *listSnap) reconcileLiveNodeSeq(nodeSeq uint64, method string, adoptFresh bool) (newer json.RawMessage, newerAt time.Time, newerSeq uint64, superseded bool) {
	if s == nil || nodeSeq == 0 {
		return nil, time.Time{}, 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if nodeSeq < s.maxNodeSeq {
		if adoptFresh {
			raw, ok := s.lists[method]
			if ok && time.Since(s.at) < watchStale {
				return raw, s.at, s.seq, true
			}
		}
		return nil, time.Time{}, 0, false
	}
	s.maxNodeSeq = nodeSeq
	if nodeSeq > s.nextSeq {
		s.nextSeq = nodeSeq
	}
	if s.lists != nil && s.seq < nodeSeq {
		s.lists = nil
		s.at = time.Time{}
		s.seq = 0
	}
	return nil, time.Time{}, 0, false
}
