package collie

import (
	"cmp"
	"container/heap"
	"context"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	diskScanLimit   = 20 * time.Second
	diskScanTick    = 750 * time.Millisecond
	diskMapSiblings = 8 // keep the largest directories and files separately
	diskErrorPaths  = 16
	diskMapDepth    = 8
	diskMapEntries  = 1800
	diskInodeLimit  = 1 << 18
)

type diskEntry struct {
	Name     string      `json:"name"`
	Path     string      `json:"path,omitempty"`
	Bytes    uint64      `json:"bytes"`
	Modified int64       `json:"modified,omitempty"`
	Dir      bool        `json:"dir,omitempty"`
	Children []diskEntry `json:"children,omitempty"`
}

type diskGroup struct {
	Category string `json:"category"`
	diskEntry
}

type diskReport struct {
	At         time.Time   `json:"at"`
	Elapsed    int64       `json:"elapsed_ms"`
	Home       string      `json:"home"`
	Total      uint64      `json:"total"`
	Used       uint64      `json:"used"`
	Writable   uint64      `json:"writable"`
	Files      int         `json:"files"`
	TimedOut   bool        `json:"timed_out,omitempty"`
	InodeLimit bool        `json:"inode_limit,omitempty"`
	Skipped    int         `json:"skipped,omitempty"`
	Unreadable []string    `json:"unreadable,omitempty"`
	Groups     []diskGroup `json:"groups"`
}

type diskRoot struct {
	path, category string
}

func diskRoots(home string) []diskRoot {
	roots := []diskRoot{{home, "personal"}}
	for _, path := range []string{
		".cache", ".npm", ".local/share/pnpm/store", ".cargo/registry", ".gradle/caches",
		"go/pkg/mod", "Library/Caches", "Library/Developer/Xcode/DerivedData",
	} {
		roots = append(roots, diskRoot{filepath.Join(home, path), "cache"})
	}
	for _, path := range []string{"Library/Application Support", "Library/Containers", ".local/share/containers", ".claude/projects", ".codex/sessions"} {
		roots = append(roots, diskRoot{filepath.Join(home, path), "appdata"})
	}
	return append(roots, diskRoot{filepath.Join(home, "Applications"), "apps"},
		diskRoot{"/Library/Caches", "cache"}, diskRoot{"/var/cache", "cache"})
}

type diskFolder struct {
	diskEntry
	other        diskEntry
	omitted      int
	active       *diskFolder
	private      bool
	privateBytes uint64
}

func (d *diskFolder) add(entry diskEntry) {
	d.Bytes += entry.Bytes
	if entry.Bytes == 0 {
		return
	}
	d.Children = append(d.Children, entry)
	count, smallest := 0, -1
	for i, child := range d.Children {
		if child.Dir != entry.Dir {
			continue
		}
		count++
		if smallest < 0 || compareDiskEntries(child, d.Children[smallest]) > 0 {
			smallest = i
		}
	}
	if count > diskMapSiblings {
		d.other.Bytes += d.Children[smallest].Bytes
		d.omitted++
		d.Children = slices.Delete(d.Children, smallest, smallest+1)
	}
}

func (d *diskFolder) entry() diskEntry {
	return d.view(diskMapDepth + 1)
}

func (d *diskFolder) view(depth int) diskEntry {
	out := d.diskEntry
	out.Children = nil
	privateBytes := d.privateBytes
	if d.private {
		out = diskEntry{Bytes: d.Bytes}
		depth = 0
	}
	if depth > 0 {
		out.Children = slices.Clone(d.Children)
	}
	if d.active != nil {
		curr := d.active.view(depth - 1)
		if curr.Bytes > 0 {
			out.Bytes += curr.Bytes
			if d.active.private {
				privateBytes += curr.Bytes
			} else if depth > 0 {
				out.Children = append(out.Children, curr)
			}
		}
	}
	if depth > 0 && (d.omitted != 0 || privateBytes != 0) {
		other := d.other
		if privateBytes != 0 {
			other.Bytes += privateBytes
			other.Name = "其他"
		} else {
			other.Name = "其他 " + strconv.Itoa(d.omitted) + " 项"
		}
		out.Children = append(out.Children, other)
	}
	slices.SortFunc(out.Children, compareDiskEntries)
	return out
}

func compareDiskEntries(a, b diskEntry) int {
	if order := cmp.Compare(b.Bytes, a.Bytes); order != 0 {
		return order
	}
	return cmp.Compare(a.Path, b.Path)
}

type diskWalker struct {
	ctx        context.Context
	report     diskReport
	categories []diskGroup
	current    *diskFolder
	category   int
	dev        uint64
	inodes     map[uint64]struct{}
	roots      map[string]bool
	mounts     diskScanMounts
	progress   func(diskReport)
	next       time.Time
}

func scanDisk(ctx context.Context, home string, roots []diskRoot, progress func(diskReport)) (diskReport, error) {
	w := diskWalker{
		ctx: ctx, report: diskReport{At: time.Now(), Home: home},
		inodes: make(map[uint64]struct{}), roots: make(map[string]bool), progress: progress,
	}
	points, err := diskMountPoints()
	if err != nil {
		log.Printf("collie: read disk mount points: %v", err)
	}
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return w.report, err
	}
	w.mounts = diskScanMounts{home: home, realHome: realHome, points: points}
	w.mounts.homeMount = w.mounts.volume(home)

	var st syscall.Statfs_t
	if err := syscall.Statfs(home, &st); err != nil {
		return w.report, err
	}
	block := uint64(st.Bsize)
	w.report.Total = st.Blocks * block
	w.report.Used = (st.Blocks - st.Bfree) * block
	if st.Bavail > 0 {
		w.report.Writable = uint64(st.Bavail) * block
	}
	homeRoot, err := os.OpenRoot(home)
	if err != nil {
		return w.report, err
	}
	defer closeDiskDir(homeRoot)
	info, err := homeRoot.Stat(".")
	if err != nil {
		return w.report, err
	}
	w.dev = uint64(info.Sys().(*syscall.Stat_t).Dev)
	for _, root := range roots {
		w.roots[root.path] = true
	}
	for _, category := range []string{"personal", "cache", "appdata", "apps"} {
		w.categories = append(w.categories, diskGroup{Category: category})
	}
	w.publish()
	for _, spec := range roots {
		if ctx.Err() != nil {
			break
		}
		w.scanRoot(homeRoot, spec)
		if time.Now().After(w.next) {
			w.publish()
		}
	}
	out := w.snapshot()
	out.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
	return out, nil
}

func (w *diskWalker) scanRoot(home *os.Root, spec diskRoot) {
	if w.mounts.volume(spec.path) != w.mounts.homeMount {
		return
	}
	rel, inside := strings.CutPrefix(spec.path, filepath.Clean(w.report.Home)+string(filepath.Separator))
	if spec.path == w.report.Home {
		rel, inside = ".", true
	}
	var info fs.FileInfo
	var err error
	if inside {
		info, err = home.Lstat(rel)
	} else {
		info, err = os.Lstat(spec.path)
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			w.skip(spec.path, err, false)
		}
		return
	}
	if !info.IsDir() || uint64(info.Sys().(*syscall.Stat_t).Dev) != w.dev {
		return
	}
	root := home
	if !inside {
		root, err = os.OpenRoot(spec.path)
		if err != nil {
			w.skip(spec.path, err, false)
			return
		}
		defer closeDiskDir(root)
		rel = "."
	}
	w.category = slices.IndexFunc(w.categories, func(g diskGroup) bool { return g.Category == spec.category })
	group := &w.categories[w.category]
	dir := &diskFolder{diskEntry: newDiskEntry(spec.path, info)}
	w.current = dir
	w.walk(root, rel, dir, 0)
	entry := dir.entry()
	w.current = nil
	group.Bytes += entry.Bytes
	if spec.path == w.report.Home {
		group.Children = entry.Children
		// Directory metadata is part of the scan even when its root is hidden.
		if sum := diskChildrenBytes(group.Children); sum < group.Bytes {
			group.Children = append(group.Children, diskEntry{Name: "其他", Bytes: group.Bytes - sum})
		}
	} else if entry.Bytes > 0 {
		group.Children = append(group.Children, entry)
	}
}

func newDiskEntry(path string, info fs.FileInfo) diskEntry {
	st := info.Sys().(*syscall.Stat_t)
	return diskEntry{Name: filepath.Base(path), Path: path, Bytes: uint64(st.Blocks) * 512, Modified: info.ModTime().Unix(), Dir: info.IsDir()}
}

func (w *diskWalker) walk(root *os.Root, rel string, folder *diskFolder, depth int) {
	dir, err := root.Open(rel)
	if err != nil {
		w.skip(folder.Path, err, folder.private)
		return
	}
	defer closeDiskDir(dir)
	for w.ctx.Err() == nil {
		// Readdirnames does not stat entries with unknown directory types.
		names, readErr := dir.Readdirnames(128)
		for _, name := range names {
			if w.ctx.Err() != nil {
				return
			}
			if time.Now().After(w.next) {
				w.publish()
			}
			path := filepath.Join(folder.Path, name)
			// Avoid stat on nested mounts: a stale remote mount can block it
			// before its device number is available.
			if w.roots[path] || w.mounts.contains(path) {
				continue
			}
			private := folder.private || privateDiskPath(path)
			child := filepath.Join(rel, name)
			info, err := root.Lstat(child)
			if err != nil {
				w.skip(path, err, private)
				continue
			}
			st := info.Sys().(*syscall.Stat_t)
			if uint64(st.Dev) != w.dev || (!info.IsDir() && !info.Mode().IsRegular()) {
				continue
			}
			entry := newDiskEntry(path, info)
			if entry.Dir {
				next := &diskFolder{diskEntry: entry, private: private}
				folder.active = next
				w.walk(root, child, next, depth+1)
				entry = next.entry()
				folder.active = nil
			} else {
				if !private {
					w.report.Files++
				}
				if st.Nlink > 1 && !w.countDiskInode(st.Ino) {
					continue
				}
			}
			switch {
			case folder.private || depth >= diskMapDepth:
				folder.Bytes += entry.Bytes
			case private:
				folder.Bytes += entry.Bytes
				folder.privateBytes += entry.Bytes
			default:
				folder.add(entry)
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				w.skip(folder.Path, readErr, folder.private)
			}
			return
		}
	}
}

func (w *diskWalker) countDiskInode(inode uint64) bool {
	if _, seen := w.inodes[inode]; seen {
		return false
	}
	if len(w.inodes) == diskInodeLimit {
		w.report.InodeLimit = true
		return false
	}
	w.inodes[inode] = struct{}{}
	return true
}

func (w *diskWalker) skip(path string, err error, private bool) {
	// Files that disappear during a live scan have no remaining disk usage.
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	w.report.Skipped++
	if !private && len(w.report.Unreadable) < diskErrorPaths {
		w.report.Unreadable = append(w.report.Unreadable, path)
	}
}

func (w *diskWalker) publish() {
	w.progress(w.snapshot())
	w.next = time.Now().Add(diskScanTick)
}

func (w *diskWalker) snapshot() diskReport {
	out := w.report
	out.Elapsed = time.Since(out.At).Milliseconds()
	out.Unreadable = slices.Clone(out.Unreadable)
	out.Groups = make([]diskGroup, 0, len(w.categories))
	for i, group := range w.categories {
		children := slices.Clone(group.Children)
		if w.current != nil && w.category == i {
			entry := w.current.entry()
			group.Bytes += entry.Bytes
			if entry.Path == out.Home {
				children = append(children, entry.Children...)
			} else {
				children = append(children, entry)
			}
		}
		if group.Bytes > 0 {
			group.Children = children
			out.Groups = append(out.Groups, group)
		}
	}
	limitDiskEntries(out.Groups)
	return out
}

type diskBranch struct {
	dst      *diskEntry
	children []diskEntry
}

type diskBranches []diskBranch

func (h diskBranches) Len() int { return len(h) }
func (h diskBranches) Less(i, j int) bool {
	return compareDiskEntries(*h[i].dst, *h[j].dst) < 0
}
func (h diskBranches) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *diskBranches) Push(v any)   { *h = append(*h, v.(diskBranch)) }
func (h *diskBranches) Pop() any {
	n := len(*h) - 1
	v := (*h)[n]
	(*h)[n] = diskBranch{}
	*h = (*h)[:n]
	return v
}

func limitDiskEntries(groups []diskGroup) {
	var pending diskBranches
	queue := func(dst *diskEntry) {
		if len(dst.Children) != 0 {
			heap.Push(&pending, diskBranch{dst, dst.Children})
			dst.Children = nil
		}
	}
	for i := range groups {
		queue(&groups[i].diskEntry)
	}
	// Keep a budget for the largest branches across all categories. Each level
	// keeps all of its siblings or stays a leaf with its measured total.
	left := diskMapEntries
	for left > 0 && len(pending) > 0 {
		next := heap.Pop(&pending).(diskBranch)
		if len(next.children) > left {
			continue
		}
		left -= len(next.children)
		next.dst.Children = slices.Clone(next.children)
		for i := range next.dst.Children {
			queue(&next.dst.Children[i])
		}
	}
}

func closeDiskDir(dir io.Closer) {
	if err := dir.Close(); err != nil {
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			err = pathErr.Err
		}
		log.Printf("collie: close disk scan directory: %v", err)
	}
}

func diskChildrenBytes(children []diskEntry) uint64 {
	var total uint64
	for _, child := range children {
		total += child.Bytes
	}
	return total
}
