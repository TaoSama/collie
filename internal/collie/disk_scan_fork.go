package collie

import (
	"os"
	"time"
)

type diskFork struct {
	folder *diskFolder
	done   chan diskReport
}

// fork walks a subdirectory on a free slot so one large root does not leave
// the other slots idle. The parent joins it after its own listing, so the
// tree, depth limits and privacy are the same as a sequential walk. Progress
// samples include a forked subtree only after the join.
func (w *diskWalk) fork(dir *os.File, parent, folder *diskFolder, depth int, inode uint64) bool {
	select {
	case w.scope.slots <- struct{}{}:
	default:
		return false
	}
	done := make(chan diskReport, 1)
	parent.forks = append(parent.forks, diskFork{folder: folder, done: done})
	go func() {
		helper := diskWalk{
			ctx: w.ctx, scope: w.scope, job: w.job, rootDir: w.rootDir, base: w.base, bulk: w.bulk,
			next: time.Now().Add(diskWorkerTick), sample: func() {},
		}
		helper.walk(dir, folder, depth, inode)
		closeDiskDir(dir)
		<-w.scope.slots
		done <- helper.counts
	}()
	return true
}

// join collects the forked children of folder. The caller gives up its slot
// while it waits, which keeps the number of running walkers bounded.
func (w *diskWalk) join(folder *diskFolder, depth int) {
	if len(folder.forks) == 0 {
		return
	}
	<-w.scope.slots
	for _, fork := range folder.forks {
		w.counts.merge(<-fork.done)
		folder.collect(fork.folder.entry(), fork.folder.private, depth)
	}
	folder.forks = nil
	w.scope.slots <- struct{}{}
}
