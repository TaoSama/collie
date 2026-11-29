package collie

import (
	"errors"
	"log"
	"os"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// A walker holds one descriptor per level and may briefly reopen the
	// ancestor chain. The reserve covers the rest of the process.
	diskWalkerDescriptors   = 64
	diskReservedDescriptors = 128
)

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
// The helper gets its own root descriptor because an abandoned helper can
// outlive the job that opened the root.
func (w *diskWalk) fork(dir *os.File, parent, folder *diskFolder, depth int, inode uint64) bool {
	if w.scope.forkOff.Load() || w.ctx.Err() != nil || w.task == nil {
		return false
	}
	select {
	case w.scope.slots <- struct{}{}:
	default:
		return false
	}
	root, err := diskDupDir(w.rootDir)
	if err != nil {
		if errors.Is(err, unix.EMFILE) {
			w.scope.forkOff.Store(true)
		}
		<-w.scope.slots
		return false
	}
	ctx, task := newDiskTask(w.ctx, w.scope.slots, folder.Path, folder.private)
	task.folder, task.done, task.entry = folder, make(chan diskReport, 1), folder.diskEntry
	w.jobTask().track(task)
	parent.forks = append(parent.forks, task)
	helper := &diskWalk{
		ctx: ctx, scope: w.scope, job: w.job, rootDir: root, base: w.base, bulk: w.bulk,
		folder: folder, task: task, next: time.Now().Add(diskWorkerTick),
	}
	helper.sample = func() { task.publish(helper.folder.entry(), helper.progress()) }
	go func() {
		helper.walk(dir, folder, depth, inode)
		closeDiskDir(dir)
		closeDiskDir(root)
		helper.release()
		task.finish()
		task.done <- helper.counts
	}()
	return true
}

func (w *diskWalk) jobTask() *diskTask {
	if w.task.job != nil {
		return w.task.job
	}
	return w.task
}

func diskDupDir(dir *os.File) (*os.File, error) {
	fd, err := unix.Dup(int(dir.Fd()))
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(fd)
	return os.NewFile(uintptr(fd), dir.Name()), nil
}

// join collects the forked children of folder. The caller gives up its slot
// while it waits, which keeps the number of running walkers bounded, and
// keeps sampling so progress does not stall behind a large fork. A fork that
// stops making progress is abandoned with its partial totals.
func (w *diskWalk) join(folder *diskFolder, depth int) {
	if len(folder.forks) == 0 {
		return
	}
	w.release()
	for len(folder.forks) > 0 {
		select {
		case counts := <-folder.forks[0].done:
			fork := folder.forks[0]
			folder.forks = folder.forks[1:]
			w.counts.merge(counts)
			folder.collect(fork.folder.entry(), fork.folder.private, depth)
		case <-time.After(time.Until(w.next)):
			w.tick()
			folder.forks = slices.DeleteFunc(folder.forks, func(fork *diskTask) bool {
				entry, counts, ok := fork.abandonStalled(w.scope.canceled())
				if ok {
					w.counts.merge(counts)
					folder.collect(entry, fork.folder.private, depth)
				}
				return ok
			})
		}
	}
	w.acquire()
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
