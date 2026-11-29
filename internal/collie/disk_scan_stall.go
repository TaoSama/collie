package collie

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// A walk that reports no progress for this long is stuck in a system call,
// usually one waiting for the person to answer a macOS privacy prompt. The
// call cannot be interrupted, so the scan gives up on that subtree.
var diskStallLimit = 3 * time.Second

// Waiting walkers beat once per tick, so a canceled scan allows two.
const diskCanceledStallLimit = 2 * diskWorkerTick

var errDiskStalled = errors.New("disk read did not return")

// Subtrees whose abandoned walk is still blocked. Later scans skip them, so
// a prompt nobody answers holds at most one walker per path.
var diskStalledPaths sync.Map

// diskTask is a walk running on its own goroutine: a scan job or a forked
// subdirectory. The walker publishes partial totals and a heartbeat, and its
// owner abandons it when the heartbeat stops.
type diskTask struct {
	path   string
	cancel context.CancelFunc
	beat   atomic.Int64

	mu        sync.Mutex
	entry     diskEntry
	counts    diskReport
	finished  bool
	abandoned bool

	// Forks only.
	folder *diskFolder
	done   chan diskReport
}

func newDiskTask(parent context.Context, path string) (context.Context, *diskTask) {
	ctx, cancel := context.WithCancel(parent)
	task := &diskTask{path: path, cancel: cancel}
	task.beat.Store(time.Now().UnixNano())
	return ctx, task
}

func (t *diskTask) publish(entry diskEntry, counts diskReport) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.entry, t.counts = entry, counts
}

func (t *diskTask) latest() (diskEntry, diskReport) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.entry, t.counts
}

// stalled uses a short limit once the scan is canceled: a healthy walker
// returns right away then.
func (t *diskTask) stalled(now time.Time, ctx context.Context) bool {
	limit := diskStallLimit
	if ctx.Err() != nil {
		limit = diskCanceledStallLimit
	}
	return now.Sub(time.Unix(0, t.beat.Load())) > limit
}

// abandonStalled gives up on a stalled walk and returns its partial totals
// with the path marked unreadable. It reports false if the walk is healthy
// or finished in the meantime.
func (t *diskTask) abandonStalled(ctx context.Context, private bool) (diskEntry, diskReport, bool) {
	if !t.stalled(time.Now(), ctx) {
		return diskEntry{}, diskReport{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return diskEntry{}, diskReport{}, false
	}
	t.abandoned = true
	diskStalledPaths.Store(t.path, struct{}{})
	t.cancel()
	counts := t.counts
	counts.skip(t.path, errDiskStalled, private)
	return t.entry, counts, true
}

func (t *diskTask) finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.finished = true
	if t.abandoned {
		diskStalledPaths.Delete(t.path)
	}
	t.cancel()
}

func diskPathStalled(path string) bool {
	_, stalled := diskStalledPaths.Load(path)
	return stalled
}

// runJob walks one job on its own goroutine and forwards its samples. Only
// this goroutine sends updates, so an abandoned walk never touches the
// channel after the scan closes it.
func (s *diskScanScope) runJob(ctx context.Context, worker int, job diskJob, updates chan<- diskUpdate) {
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return
	}
	// The walk gets its own home descriptor: once abandoned, it may outlive
	// the scan, which closes the shared one.
	home, err := diskDupDir(s.dir)
	if err != nil {
		<-s.slots
		var counts diskReport
		counts.skip(job.path, err, privateDiskPath(job.path))
		updates <- diskUpdate{worker: worker, job: job, counts: counts, done: true}
		return
	}
	jobCtx, task := newDiskTask(ctx, job.path)
	walk := &diskWalk{ctx: jobCtx, scope: s, job: job, task: task, rootDir: home, holding: true, next: time.Now().Add(diskWorkerTick)}
	walk.sample = func() {
		update := walk.update(worker, false)
		task.publish(update.entry, update.counts)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		walk.run()
		closeDiskDir(home)
		walk.release()
		task.finish()
	}()
	ticker := time.NewTicker(diskWorkerTick)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			updates <- walk.update(worker, true)
			return
		case <-ticker.C:
			if entry, counts, ok := task.abandonStalled(ctx, privateDiskPath(job.path)); ok {
				updates <- diskUpdate{worker: worker, job: job, entry: entry, counts: counts, done: true}
				return
			}
			entry, counts := task.latest()
			updates <- diskUpdate{worker: worker, job: job, entry: entry, counts: counts}
		}
	}
}

func (w *diskWalk) alive(now time.Time) {
	if w.task != nil {
		w.task.beat.Store(now.UnixNano())
	}
}

func (w *diskWalk) tick() {
	now := time.Now()
	w.alive(now)
	w.sample()
	w.next = now.Add(diskWorkerTick)
}

// acquire waits for a slot and keeps the heartbeat going meanwhile. It gives
// up once the walk is canceled.
func (w *diskWalk) acquire() {
	if w.scope.slots == nil {
		return
	}
	for !w.holding {
		select {
		case w.scope.slots <- struct{}{}:
			w.holding = true
		case <-w.ctx.Done():
			return
		case now := <-time.After(diskWorkerTick):
			w.alive(now)
		}
	}
}

func (w *diskWalk) release() {
	if w.holding {
		<-w.scope.slots
		w.holding = false
	}
}
