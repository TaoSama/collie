package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/TaoSama/collie/internal/apns"
)

func (ap *apnsPush) deliverAlert(ctx context.Context, reg apnsReg, n pushNote) error {
	if !ap.enabled() || reg.DeviceToken == "" {
		return errors.New("apns device token unavailable")
	}
	title := n.Title
	if title == "" {
		title = pushTitle
	}
	body := clip(n.Body, 240)
	if reg.PrivacyLockscreen {
		if strings.HasPrefix(n.Hash, "#/d/") {
			body = "有新的待确认事项 · 打开 Duomu 处理"
		} else {
			body = "有新的任务状态更新 · 打开 Duomu 查看"
		}
	}
	collapseID := ""
	if n.Tag != "" {
		collapseID = pushTopic(n.Tag)
	}
	decisionID := ""
	paneID := ""
	if n.Answer != nil {
		decisionID = n.Answer["id"]
		paneID = n.Answer["pane"]
	}
	interruption := "active"
	if strings.HasPrefix(n.Hash, "#/d/") {
		interruption = "time-sensitive"
	}
	req := apns.RelayRequest{
		Token:       reg.DeviceToken,
		Environment: reg.Environment,
		BundleID:    reg.BundleID,
		PushType:    apns.PushTypeAlert,
		CollapseID:  collapseID,
		Priority:    10,
		Expiration:  ap.now().Add(pushTTL).Unix(),
		Alert: &apns.AlertData{
			Title:             title,
			Body:              body,
			ThreadID:          "duomu-hub",
			InterruptionLevel: interruption,
			Hash:              n.Hash,
			DecisionID:        decisionID,
			PaneID:            paneID,
			Tag:               n.Tag,
			Sound:             "default",
		},
	}
	res, err := ap.sendEnvelope(ctx, req)
	ap.recordResult(reg.ID, res.Status, err)
	if res.Unregister {
		log.Printf("apns: device %s alert token gone (%d %s), pruning", reg.ID, res.Status, res.Reason)
		ap.clearInvalidToken(reg.ID, "device", reg.DeviceToken)
	}
	return err
}

func (ap *apnsPush) broadcastAlerts(ctx context.Context, notes []pushNote) {
	if !ap.enabled() || len(notes) == 0 {
		return
	}
	ap.mu.Lock()
	regs := make([]apnsReg, 0, len(ap.regs))
	for _, r := range ap.regs {
		if r.AlertsEnabled && r.DeviceToken != "" {
			regs = append(regs, *r)
		}
	}
	ap.mu.Unlock()
	if len(regs) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, reg := range regs {
		wg.Add(1)
		go func(r apnsReg) {
			defer wg.Done()
			for _, n := range notes {
				dctx, cancel := context.WithTimeout(ctx, apnsTimeout)
				err := ap.deliverAlert(dctx, r, n)
				cancel()
				if err != nil {
					log.Printf("apns alert to %s: %v", r.ID, err)
					cur := ap.get(r.ID)
					if cur == nil || cur.DeviceToken == "" {
						return
					}
				}
			}
		}(reg)
	}
	wg.Wait()
}

func (ap *apnsPush) deliverLive(ctx context.Context, reg apnsReg, event apns.LiveEvent, state apns.LiveState, startAlert *apns.AlertData) error {
	if !ap.enabled() {
		return errors.New("apns disabled")
	}
	var tok, tokKind string
	switch event {
	case apns.LiveEventStart:
		tok, tokKind = reg.ActivityPushToStartToken, "start"
	case apns.LiveEventUpdate, apns.LiveEventEnd:
		tok, tokKind = reg.ActivityUpdateToken, "update"
	default:
		return fmt.Errorf("unknown live event %q", event)
	}
	if tok == "" {
		return errors.New("missing live activity token")
	}
	now := ap.now()
	payloadState := state
	if reg.PrivacyLockscreen {
		payloadState.Privacy = true
		payloadState.Title = ""
		payloadState.Summary = ""
		payloadState.Route = ""
	}
	live := &apns.LiveData{
		Event:        event,
		Timestamp:    now.Unix(),
		ContentState: payloadState,
	}
	var alert *apns.AlertData
	switch event {
	case apns.LiveEventStart:
		live.StaleDate = now.Add(apnsLiveFreshness).Unix()
		live.AttributesType = apns.DefaultAttributesType
		live.Attributes = map[string]any{"source": "duomu"}
		live.RelevanceScore = liveRelevanceScore(payloadState.Kind)
		if startAlert != nil {
			a := *startAlert
			if reg.PrivacyLockscreen {
				a.Body = "打开 Duomu 查看最新实况"
			}
			alert = &a
		}
	case apns.LiveEventUpdate:
		live.StaleDate = now.Add(apnsLiveFreshness).Unix()
		live.RelevanceScore = liveRelevanceScore(payloadState.Kind)
	case apns.LiveEventEnd:
		live.DismissalDate = now.Unix()
	}

	req := apns.RelayRequest{
		Token:       tok,
		Environment: reg.Environment,
		BundleID:    reg.BundleID,
		PushType:    apns.PushTypeLiveActivity,
		Priority:    10,
		Alert:       alert,
		Live:        live,
	}
	res, err := ap.sendEnvelope(ctx, req)
	ap.recordResult(reg.ID, res.Status, err)
	if res.Unregister {
		log.Printf("apns: device %s live %s token gone (%d %s), pruning", reg.ID, tokKind, res.Status, res.Reason)
		ap.clearInvalidToken(reg.ID, tokKind, tok)
	} else if err == nil && event == apns.LiveEventEnd {
		ap.clearInvalidToken(reg.ID, "update", tok)
	}
	return err
}

func liveRelevanceScore(kind string) float64 {
	switch kind {
	case "decision":
		return 100
	case "session":
		return 90
	case "anomaly":
		return 85
	case "running":
		return 60
	default:
		return 10
	}
}

func liveStateSignature(s apns.LiveState) string {
	return fmt.Sprintf("%s|%s|%s|%s|%d|%d|%d|%d|%d/%d",
		s.Kind, s.Title, s.Summary, s.Route,
		s.Decisions, s.Sessions, s.Anomalies, s.Running,
		s.ProgressCompleted, s.ProgressTotal)
}

// buildAPNSLiveState computes the current privacy-safe Live Activity state
// following the same priority as LiveNoticePolicy: decision > session > anomaly > running > idle.
func (sp *Super) buildAPNSLiveState(now time.Time) apns.LiveState {
	blockedPanes := sp.push.blockedPanes()

	sp.mu.Lock()
	pending := sp.pendingLocked(now)
	workerPanes := map[string]bool{}
	var runningWorkers, anomalyWorkers []*Worker
	for _, w := range sp.st.Workers {
		if w.Ended {
			continue
		}
		if w.PaneID != "" {
			workerPanes[w.PaneID] = true
		}
		switch workerDisplayStatus(w) {
		case "stalled", "offline", "error":
			anomalyWorkers = append(anomalyWorkers, w)
		case "working", "starting":
			runningWorkers = append(runningWorkers, w)
		}
	}
	// Open worker dialog Ask entries (not already counted in pending --opt/--check).
	var openAsks []*Entry
	seenAskPane := map[string]bool{}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e.Ask == nil || e.Ask.Done != nil || e.quietAsk() || seenAskPane[e.Ask.Pane] {
			continue
		}
		if sp.decisionOpenLocked(e.ID) {
			seenAskPane[e.Ask.Pane] = true
			openAsks = append(openAsks, e)
		}
	}
	privatePane := sp.privateAskPane
	sp.mu.Unlock()

	var nonWorkerBlocked []string
	for _, pane := range blockedPanes {
		if pane != "" && pane != privatePane && !workerPanes[pane] {
			nonWorkerBlocked = append(nonWorkerBlocked, pane)
		}
	}
	sort.Strings(nonWorkerBlocked)
	sort.Slice(anomalyWorkers, func(i, j int) bool { return anomalyWorkers[i].Name < anomalyWorkers[j].Name })
	sort.Slice(runningWorkers, func(i, j int) bool { return runningWorkers[i].Name < runningWorkers[j].Name })

	state := apns.LiveState{
		Kind:      "idle",
		Decisions: len(pending) + len(openAsks),
		Sessions:  len(nonWorkerBlocked),
		Anomalies: len(anomalyWorkers),
		Running:   len(runningWorkers),
		UpdatedAt: now.Unix(),
	}

	switch {
	case state.Decisions > 0:
		state.Kind = "decision"
		if len(openAsks) > 0 {
			e := openAsks[0]
			state.Title = clip(entryTask(e), 48)
			state.Summary = "等待确认"
			state.Route = "#/d/" + url.PathEscape(e.ID)
		} else {
			p := pending[len(pending)-1]
			state.Title = clip(p.Task, 48)
			if state.Title == "" {
				state.Title = byCollie
			}
			state.Summary = clip(p.Summary, 64)
			state.Route = "#/d/" + url.PathEscape(p.ID)
		}

	case state.Sessions > 0:
		state.Kind = "session"
		pane := nonWorkerBlocked[0]
		state.Title = "会话等待回复"
		state.Summary = fmt.Sprintf("%d 个会话等待操作", state.Sessions)
		state.Route = "#/d/pane/" + url.PathEscape(pane)

	case state.Anomalies > 0:
		state.Kind = "anomaly"
		w := anomalyWorkers[0]
		state.Title = clip(w.Name, 48)
		state.Summary = fmt.Sprintf("任务异常（%s）", workerDisplayStatus(w))
		state.Route = "#/collie"

	case state.Running > 0:
		state.Kind = "running"
		w := runningWorkers[0]
		state.Title = clip(w.Name, 48)
		if state.Running == 1 {
			state.Summary = "正在执行"
		} else {
			state.Summary = fmt.Sprintf("共 %d 个任务进行中", state.Running)
		}
		state.Route = "#/collie"
	}
	return state
}

// syncAPNSLiveActivity pushes ActivityKit start/update/end notifications when
// Hub state transitions and at least one iOS device registered Live Activity tokens.
func (sp *Super) syncAPNSLiveActivity() {
	if sp == nil || !sp.apns.hasLiveActivity() {
		return
	}
	ap := sp.apns
	now := ap.now()
	state := sp.buildAPNSLiveState(now)
	active := state.Kind != "idle"
	sig := liveStateSignature(state)
	urgent := state.Kind == "decision" || state.Kind == "session" || state.Kind == "anomaly"

	ap.mu.Lock()
	if ap.liveSyncing {
		ap.mu.Unlock()
		return
	}
	if sig == ap.lastLiveSig {
		ap.mu.Unlock()
		return
	}
	// Nothing was active and nothing is active now: skip.
	if !active && !ap.lastLiveActive {
		ap.lastLiveSig = sig
		ap.mu.Unlock()
		return
	}
	// Throttle non-urgent running updates to avoid APNs chatter.
	if active && !urgent && ap.lastLiveActive && now.Sub(ap.lastLiveAt) < apnsLiveMinInterval {
		ap.mu.Unlock()
		return
	}
	regs := make([]apnsReg, 0, len(ap.regs))
	for _, r := range ap.regs {
		if r.LiveActivityEnabled && (r.ActivityUpdateToken != "" || r.ActivityPushToStartToken != "") {
			regs = append(regs, *r)
		}
	}
	if len(regs) == 0 {
		ap.mu.Unlock()
		return
	}
	ap.liveSyncing = true
	ap.lastLiveSig = sig
	ap.lastLiveActive = active
	ap.lastLiveAt = now
	ap.mu.Unlock()

	go func() {
		defer func() {
			ap.mu.Lock()
			ap.liveSyncing = false
			ap.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var wg sync.WaitGroup
		for _, reg := range regs {
			wg.Add(1)
			go func(r apnsReg) {
				defer wg.Done()
				switch {
				case !active:
					if r.ActivityUpdateToken == "" {
						return
					}
					dctx, dcancel := context.WithTimeout(ctx, apnsTimeout)
					err := ap.deliverLive(dctx, r, apns.LiveEventEnd, state, nil)
					dcancel()
					if err != nil {
						log.Printf("apns live end to %s: %v", r.ID, err)
					}

				case r.ActivityUpdateToken != "":
					dctx, dcancel := context.WithTimeout(ctx, apnsTimeout)
					err := ap.deliverLive(dctx, r, apns.LiveEventUpdate, state, nil)
					dcancel()
					if err != nil {
						log.Printf("apns live update to %s: %v", r.ID, err)
					}

				case r.ActivityPushToStartToken != "":
					ap.mu.Lock()
					lastStart := ap.lastStartAt[r.ID]
					if !lastStart.IsZero() && ap.now().Sub(lastStart) < apnsLiveStartCooldown {
						ap.mu.Unlock()
						return
					}
					ap.lastStartAt[r.ID] = ap.now()
					ap.mu.Unlock()

					startAlert := &apns.AlertData{
						Title: pushTitle,
						Body:  liveStartBody(state),
					}
					dctx, dcancel := context.WithTimeout(ctx, apnsTimeout)
					err := ap.deliverLive(dctx, r, apns.LiveEventStart, state, startAlert)
					dcancel()
					if err != nil {
						log.Printf("apns live start to %s: %v", r.ID, err)
					}
				}
			}(reg)
		}
		wg.Wait()
	}()
}

func liveStartBody(s apns.LiveState) string {
	switch s.Kind {
	case "decision":
		if s.Title != "" {
			return fmt.Sprintf("待确认（%d）：%s", s.Decisions, s.Title)
		}
		return fmt.Sprintf("有 %d 项待你确认", s.Decisions)
	case "session":
		return fmt.Sprintf("有 %d 个会话等待回复", s.Sessions)
	case "anomaly":
		if s.Title != "" {
			return fmt.Sprintf("任务异常：%s", s.Title)
		}
		return fmt.Sprintf("有 %d 个任务异常", s.Anomalies)
	default:
		if s.Title != "" {
			return fmt.Sprintf("进行中（%d）：%s", s.Running, s.Title)
		}
		return fmt.Sprintf("有 %d 个任务进行中", s.Running)
	}
}

func (sp *Super) hasPushTargets() bool {
	return sp.push.has() || sp.apns.hasAlert()
}

func (sp *Super) queueAPNSCompletionLocked(e *Entry) {
	if sp.apns == nil || !sp.apns.hasAlert() || e == nil || e.quietAsk() || e.Ask != nil || isDecision(e) {
		return
	}
	switch e.Tone {
	case "done":
		body := clip(oneLine(e.Text), 140)
		if body == "" {
			body = "任务已完成一轮"
		}
		tag := "done:" + e.ID
		if e.Ref != "" {
			tag = "done:" + e.Ref
		}
		sp.apns.queueAlert(pushNote{
			Title: pushTitle,
			Body:  body,
			Tag:   tag,
			Hash:  "#/collie",
		})
	case "error":
		body := clip(oneLine(e.Text), 140)
		if body == "" {
			body = "任务运行出错，请查看"
		}
		tag := "error:" + e.ID
		if e.Ref != "" {
			tag = "error:" + e.Ref
		}
		sp.apns.queueAlert(pushNote{
			Title: pushTitle,
			Body:  body,
			Tag:   tag,
			Hash:  "#/collie",
		})
	}
}
