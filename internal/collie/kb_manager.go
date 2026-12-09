package collie

import (
	"context"
	"log"
	"sync"
	"time"
)

// kbEngine runs the knowledge-base experiment behind its default-off switch.
// It is always constructed (so the settings endpoint has somewhere to write)
// but its schema, file tree and worker only exist while enabled.
type kbEngine struct {
	sp       *Super
	store    *kbStore
	mu       sync.Mutex
	settings kbSettings
	rules    kbRules
	status   string
	lastErr  string
	rev      uint64

	// Worker lifecycle; cancel is nil while the engine is off.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	ingest *kbIngest

	// executor is nil until wired to a small-model provider; a nil executor
	// means generation lanes stay pending while deterministic work continues.
	executor kbModelExecutor

	clock func() time.Time
}

func newKBEngine(sp *Super) (*kbEngine, error) {
	settings, err := loadKBSettings(sp.db)
	if err != nil {
		return nil, err
	}
	rules, err := loadKBRules(sp.db)
	if err != nil {
		return nil, err
	}
	clock := sp.now
	if clock == nil {
		clock = time.Now
	}
	e := &kbEngine{
		sp: sp, store: newKBStore(sp.dir), settings: settings, rules: rules,
		status: kbStatusOff, clock: clock, ingest: &kbIngest{},
	}
	e.ingest.engine = e
	return e, nil
}

// kbOn reports whether the experiment accepts work. The "starting" phase is
// not ready, so callers gate API and ingestion on the explicit on state.
func (sp *Super) kbOn() bool {
	sp.mu.Lock()
	kb := sp.kb
	sp.mu.Unlock()
	return kb != nil && kb.isOn()
}

func (e *kbEngine) snapshot() (status, lastErr string, rev uint64, enabled bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status, e.lastErr, e.rev, e.settings.Enabled
}

func (e *kbEngine) isOn() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status == kbStatusOn
}

func (e *kbEngine) currentSettings() kbSettings {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.settings
}

// kbRouterEnabled gates the {{KB}} section of the generated router manuals.
func (sp *Super) kbRouterEnabled() bool {
	sp.mu.Lock()
	kb := sp.kb
	sp.mu.Unlock()
	return kb != nil && kb.isOn()
}

// kbStateView is the nil-safe snapshot used by the super view and settings.
func (sp *Super) kbStateView() (enabled bool, status, lastErr string, rev uint64) {
	sp.mu.Lock()
	kb := sp.kb
	sp.mu.Unlock()
	if kb == nil {
		return false, kbStatusOff, "", 0
	}
	status, lastErr, rev, enabled = kb.snapshot()
	return enabled, status, lastErr, rev
}

// kbViewLocked renders the snapshot fields while sp.mu is already held. The
// engine's own mutex is never taken while holding sp.mu in the reverse
// direction, so this lock order cannot deadlock.
func (sp *Super) kbViewLocked() (bool, uint64, string) {
	kb := sp.kb
	if kb == nil {
		return false, 0, kbStatusOff
	}
	status, _, rev, _ := kb.snapshot()
	return status == kbStatusOn, rev, status
}

func (e *kbEngine) bumpRev() {
	e.rev++
}

// start performs the lazy, crash-safe bring-up: schema, file tree, then the
// worker. It is idempotent and never blocks on a model call. The engine owns
// its root context; shutdown and disable cancel it through stop.
func (e *kbEngine) start() {
	e.mu.Lock()
	if e.status == kbStatusOn || e.status == kbStatusStarting {
		e.mu.Unlock()
		return
	}
	e.status = kbStatusStarting
	e.lastErr = ""
	ctx, cancel := context.WithCancel(context.Background())
	e.ctx, e.cancel = ctx, cancel
	e.mu.Unlock()
	e.sp.mu.Lock()
	e.sp.changed()
	e.sp.mu.Unlock()

	if err := e.bringUp(ctx); err != nil {
		cancel()
		e.fail(err)
		return
	}

	e.mu.Lock()
	e.status = kbStatusOn
	e.bumpRev()
	e.wg.Add(1)
	go e.run(ctx, &e.wg)
	e.mu.Unlock()

	e.sp.mu.Lock()
	e.sp.changed()
	e.sp.mu.Unlock()
}

// bringUp creates the schema and authoritative file tree. Both are inert on a
// closed install and are only reached on an explicit enable.
func (e *kbEngine) bringUp(ctx context.Context) error {
	if err := ensureKBSchema(e.sp.db); err != nil {
		return err
	}
	// Wire the production model executor unless a test injected a fake. When
	// no small-model provider is configured the executor reports unbound and
	// generation lanes simply stay pending.
	if e.executor == nil && e.sp.s != nil && e.sp.s.ext != nil && e.sp.s.ext.smallModel != nil {
		host := e.sp.s.ext.smallModel
		e.executor = &kbSmallModelExecutor{host: host, settingsFn: e.currentSettings}
	}
	return e.store.ensureRoot("", 0)
}

func (e *kbEngine) fail(err error) {
	log.Printf("knowledge-base: start failed: %v", err)
	e.mu.Lock()
	e.status = kbStatusError
	e.lastErr = err.Error()
	e.bumpRev()
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.mu.Unlock()
	e.sp.mu.Lock()
	e.sp.changed()
	e.sp.mu.Unlock()
}

// stop rejects new work, cancels the worker and waits for in-flight work to
// drain before reporting off, so a settings save only confirms once stopped.
func (e *kbEngine) stop() {
	e.mu.Lock()
	if e.status == kbStatusOff {
		e.mu.Unlock()
		return
	}
	e.status = kbStatusStopping
	cancel := e.cancel
	e.mu.Unlock()

	e.sp.mu.Lock()
	e.sp.changed() // browsers hide the entry immediately
	e.sp.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	e.wg.Wait()

	e.mu.Lock()
	e.status = kbStatusOff
	e.cancel = nil
	e.bumpRev()
	e.mu.Unlock()

	e.sp.mu.Lock()
	e.sp.changed()
	e.sp.mu.Unlock()
}

// run is the background worker. It drains the deterministic ingestion
// outbox on a short cadence; later stages attach model-driven lanes here
// without changing the lifecycle contract.
func (e *kbEngine) run(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := e.ingest.drainDue(ctx, 50); err != nil && ctx.Err() == nil {
				log.Printf("knowledge-base: ingest drain: %v", err)
			}
			if err := e.ingest.runDueJobs(ctx, 10); err != nil && ctx.Err() == nil {
				log.Printf("knowledge-base: job run: %v", err)
			}
		}
	}
}

// retry re-enters the on state from an error after a human asks to retry.
func (e *kbEngine) retry() {
	e.mu.Lock()
	if e.status != kbStatusError {
		e.mu.Unlock()
		return
	}
	e.mu.Unlock()
	e.start()
}
