package collie

import (
	"log"
	"os"
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// A walker holds one descriptor per level and may briefly reopen the
	// ancestor chain. The reserve covers the rest of the process.
	diskWalkerDescriptors   = 64
	diskReservedDescriptors = 128
)

type diskFork struct {
	folder *diskFolder
	done   chan diskReport

	mu     sync.Mutex
	entry  diskEntry
	counts diskReport
}

// diskScanSlots bounds running walkers by the descriptor limit, so a process
// started with a low limit scans with fewer walkers instead of failing opens.
func diskScanSlots() int {
	var limit unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
		log.Printf("collie: read descriptor limit: %v", err)
		return 1
	}
	return diskSlotsForLimit(limit.Cur)
}

func diskSlotsForLimit(limit uint64) int {
	if limit <= diskReservedDescriptors+diskWalkerDescriptors {
		return 1
	}
	return int(min((limit-diskReservedDescriptors)/diskWalkerDescriptors, diskScanWorkers))
}

// fork walks a subdirectory on a free slot so one large root does not leave
// the other slots idle. The parent joins it after its own listing, so the
// tree, depth limits and privacy are the same as a sequential walk. Until
// then the helper publishes partial totals that the parent's samples include.
func (w *diskWalk) fork(dir *os.File, parent, folder *diskFolder, depth int, inode uint64) bool {
	if w.scope.forkOff.Load() {
		return false
	}
	select {
	case w.scope.slots <- struct{}{}:
	default:
		return false
	}
	fork := &diskFork{folder: folder, done: make(chan diskReport, 1), entry: folder.diskEntry}
	parent.forks = append(parent.forks, fork)
	helper := &diskWalk{
		ctx: w.ctx, scope: w.scope, job: w.job, rootDir: w.rootDir, base: w.base, bulk: w.bulk,
		folder: folder, next: time.Now().Add(diskWorkerTick),
	}
	helper.sample = func() { fork.publish(helper.folder.entry(), helper.progress()) }
	go func() {
		helper.walk(dir, folder, depth, inode)
		closeDiskDir(dir)
		<-w.scope.slots
		fork.done <- helper.counts
	}()
	return true
}

func (f *diskFork) publish(entry diskEntry, counts diskReport) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entry, f.counts = entry, counts
}

func (f *diskFork) latest() (diskEntry, diskReport) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.entry, f.counts
}

// join collects the forked children of folder. The caller gives up its slot
// while it waits, which keeps the number of running walkers bounded, and
// keeps sampling so progress does not stall behind a large fork.
func (w *diskWalk) join(folder *diskFolder, depth int) {
	if len(folder.forks) == 0 {
		return
	}
	<-w.scope.slots
	for len(folder.forks) > 0 {
		fork := folder.forks[0]
		select {
		case counts := <-fork.done:
			folder.forks = folder.forks[1:]
			w.counts.merge(counts)
			folder.collect(fork.folder.entry(), fork.folder.private, depth)
		case <-time.After(time.Until(w.next)):
			w.tick()
		}
	}
	w.scope.slots <- struct{}{}
}

func (w *diskWalk) tick() {
	w.sample()
	w.next = time.Now().Add(diskWorkerTick)
}

// progress adds the partial counts of unjoined forks along the active chain.
func (w *diskWalk) progress() diskReport {
	counts := w.counts
	counts.Unreadable = slices.Clone(counts.Unreadable)
	for folder := w.folder; folder != nil; folder = folder.active {
		for _, fork := range folder.forks {
			_, partial := fork.latest()
			counts.merge(partial)
		}
	}
	return counts
}
