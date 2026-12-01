package collie

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	wbHomeFeedTimeout   = 2500 * time.Millisecond
	wbHomeFeedWorkers   = 3
	wbHomeAssistantView = "homeassistant:overview"
)

type wbHomeSummary struct {
	Text  string `json:"text"`
	Empty bool   `json:"empty,omitempty"`
}

func (s *Server) wbHomeSummaries(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	modules := s.sup.wb.config().Modules
	var summaries map[string]wbHomeSummary
	if r.URL.Query().Get("source") == "extension" {
		summaries = s.wbHomeExtensionSummaries(modules)
	} else {
		summaries = s.sup.wb.homeFeedSummaries(r.Context(), modules)
	}
	writeJSON(w, http.StatusOK, map[string]any{"summaries": summaries})
}

func (s *Server) wbHomeExtensionSummaries(modules []WBModule) map[string]wbHomeSummary {
	summaries := map[string]wbHomeSummary{}
	view := s.ext.wbTarget(wbHomeAssistantView)
	if view.State != "ready" {
		return summaries
	}
	summary := wbHomeSummary{Text: "原生视图已就绪"}
	nativeID := ""
	for _, m := range modules {
		switch {
		case m.Kind == wbKindWeb && strings.EqualFold(m.Title, view.Extension):
			summaries[m.ID] = summary
			return summaries
		case nativeID == "" && m.Kind == wbKindExtension && m.Extension == view.Key:
			nativeID = m.ID
		}
	}
	if nativeID != "" {
		summaries[nativeID] = summary
	}
	return summaries
}

func (wb *workbench) homeFeedSummaries(ctx context.Context, modules []WBModule) map[string]wbHomeSummary {
	feeds := make(chan WBModule, len(modules))
	for _, m := range modules {
		if m.Kind == wbKindWeb && m.Feed != "" && (m.Share == wbShareRead || m.Share == wbShareKeep) {
			feeds <- m
		}
	}
	close(feeds)
	ctx, cancel := context.WithTimeout(ctx, wbHomeFeedTimeout)
	defer cancel()

	summaries := map[string]wbHomeSummary{}
	var mu sync.Mutex
	var workers sync.WaitGroup
	for range min(wbHomeFeedWorkers, len(feeds)) {
		workers.Go(func() {
			for m := range feeds {
				if ctx.Err() != nil {
					return
				}
				result, err := wb.read(ctx, m)
				if err != nil {
					continue
				}
				if summary, ok := parseHomeFeedSummary(result.body); ok {
					mu.Lock()
					summaries[m.ID] = summary
					mu.Unlock()
				}
			}
		})
	}
	workers.Wait()
	return summaries
}

// Only extract the count lines from the feed's summary bullets. Detail lines
// can contain private addresses and must never be sent to the home page.
var (
	feedPlaces = regexp.MustCompile(`(?m)^- 地点记录 records：([0-9]+) 条（去过 [0-9]+，想去 [0-9]+）\r?$`)
	feedTracks = regexp.MustCompile(`(?m)^- 导入轨迹与路点 tracks：([0-9]+) 个\r?$`)
)

func parseHomeFeedSummary(body string) (wbHomeSummary, bool) {
	places := feedPlaces.FindAllStringSubmatch(body, 2)
	tracks := feedTracks.FindAllStringSubmatch(body, 2)
	if len(places) != 1 || len(tracks) != 1 {
		return wbHomeSummary{}, false
	}
	placeCount, placeErr := strconv.ParseUint(places[0][1], 10, 64)
	trackCount, trackErr := strconv.ParseUint(tracks[0][1], 10, 64)
	if placeErr != nil || trackErr != nil {
		return wbHomeSummary{}, false
	}
	return wbHomeSummary{
		Text:  fmt.Sprintf("地点记录 %d 条 · 轨迹 %d 个", placeCount, trackCount),
		Empty: placeCount == 0 && trackCount == 0,
	}, true
}
