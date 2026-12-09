package collie

import (
	"context"
	"errors"
	"log"
	"time"
)

const (
	defaultDeliveryBaselineTimeout      = 750 * time.Millisecond
	defaultDeliveryPromptTimeout        = 10 * time.Second
	defaultDeliveryBaselineWarnInterval = 30 * time.Second
)

func (sp *Super) deliveryBaselineBudget() time.Duration {
	if sp != nil && sp.deliveryBaselineTimeout > 0 {
		return sp.deliveryBaselineTimeout
	}
	return defaultDeliveryBaselineTimeout
}

func (sp *Super) deliveryPromptBudget() time.Duration {
	if sp != nil && sp.deliveryPromptTimeout > 0 {
		return sp.deliveryPromptTimeout
	}
	return defaultDeliveryPromptTimeout
}

func (sp *Super) tryStartBaselineRead(key string) bool {
	if sp == nil {
		return false
	}
	sp.baselineMu.Lock()
	defer sp.baselineMu.Unlock()
	if sp.baselineInFlight == nil {
		sp.baselineInFlight = map[string]bool{}
	}
	if sp.baselineInFlight[key] {
		return false
	}
	sp.baselineInFlight[key] = true
	return true
}

func (sp *Super) finishBaselineRead(key string) {
	if sp == nil {
		return
	}
	sp.baselineMu.Lock()
	delete(sp.baselineInFlight, key)
	sp.baselineMu.Unlock()
}

func (sp *Super) warnDeliveryBaselineTimeout(key, pane string, budget time.Duration, reason string) {
	if sp == nil {
		return
	}
	now := sp.now()
	sp.baselineMu.Lock()
	if sp.baselineWarnAt == nil {
		sp.baselineWarnAt = map[string]time.Time{}
	}
	for key, at := range sp.baselineWarnAt {
		if at.After(now) || !at.Add(defaultDeliveryBaselineWarnInterval).After(now) {
			delete(sp.baselineWarnAt, key)
		}
	}
	last := sp.baselineWarnAt[key]
	emit := last.IsZero() || now.Sub(last) >= defaultDeliveryBaselineWarnInterval
	if emit {
		sp.baselineWarnAt[key] = now
	}
	sp.baselineMu.Unlock()
	if emit {
		log.Printf("retry baseline for %s skipped (%s, budget=%v); using an empty baseline", pane, reason, budget)
	}
}

func emptyRetryBaselines(list []*Trigger) []*deliveryBaseline {
	nonce := retryNonce()
	out := make([]*deliveryBaseline, len(list))
	for i := range list {
		out[i] = &deliveryBaseline{Nonce: nonce}
	}
	return out
}

// captureRetryBaselines bounds all screen and transcript reads together. Disk
// reads cannot always observe cancellation, so completion is selected separately
// and a late result is discarded into a buffered channel.
func (sp *Super) captureRetryBaselines(ctx context.Context, pane string, list []*Trigger) []*deliveryBaseline {
	return sp.captureRetryBaselinesWith(ctx, pane, list, sp.captureRetryBaselinesSync)
}

func (sp *Super) captureRetryBaselinesWith(ctx context.Context, pane string, list []*Trigger, capture func(context.Context, string, []*Trigger) []*deliveryBaseline) []*deliveryBaseline {
	if len(list) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	key := "retry:" + pane
	if !sp.tryStartBaselineRead(key) {
		sp.warnDeliveryBaselineTimeout(key, pane, sp.deliveryBaselineBudget(), "previous read still in flight")
		return emptyRetryBaselines(list)
	}
	bctx, cancel := context.WithTimeout(ctx, sp.deliveryBaselineBudget())
	defer cancel()
	results := make(chan []*deliveryBaseline, 1)
	go func() {
		defer sp.finishBaselineRead(key)
		results <- capture(bctx, pane, list)
	}()
	select {
	case out := <-results:
		return out
	case <-bctx.Done():
		sp.warnDeliveryBaselineTimeout(key, pane, sp.deliveryBaselineBudget(), bctx.Err().Error())
		return emptyRetryBaselines(list)
	}
}

// deliveryPromptContext preserves a longer parent deadline and guarantees at
// least the fallback budget when that deadline is too short or already spent.
// Explicit cancellation, such as hub shutdown, always propagates.
func (sp *Super) deliveryPromptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	budget := sp.deliveryPromptBudget()
	if ctx == nil {
		return context.WithTimeout(context.Background(), budget)
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx, func() {}
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) >= budget {
		return ctx, func() {}
	} else if !ok {
		return context.WithTimeout(ctx, budget)
	}

	pctx, pcancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
	stop := context.AfterFunc(ctx, func() {
		if errors.Is(ctx.Err(), context.Canceled) {
			pcancel()
		}
	})
	// Cancellation can race with installing AfterFunc. Recheck synchronously so
	// an already-canceled parent never yields a detached, still-live prompt.
	if errors.Is(ctx.Err(), context.Canceled) {
		stop()
		pcancel()
	}
	return pctx, func() {
		stop()
		pcancel()
	}
}
