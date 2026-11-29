package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

const diskScanPath = "/api/disk-scan"

type diskScanResult struct {
	report diskReport
	err    error
}

type diskScanState struct {
	running atomic.Bool
	last    atomic.Pointer[diskReport]
	remote  sync.Map // machine ID -> *atomic.Pointer[diskReport], for an offline node
}

func (s *Server) getDiskScan(w http.ResponseWriter, r *http.Request) {
	writeDiskReport(w, s.diskScan.last.Load())
}

func writeDiskReport(w http.ResponseWriter, report *diskReport) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]*diskReport{"report": report})
}

func (s *Server) startDiskScan(w http.ResponseWriter, r *http.Request) {
	if !s.diskScan.running.CompareAndSwap(false, true) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "这台电脑正在扫描，请稍后重试"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), diskScanLimit)
	defer cancel()
	progress := make(chan diskReport, 1)
	done := make(chan diskScanResult, 1)
	last := diskReport{At: time.Now(), Home: s.home}
	// Keep one walker per machine even if a syscall on the home filesystem
	// is still returning after the request deadline.
	go func() {
		report, err := scanDisk(ctx, s.home, diskRoots(s.home), func(p diskReport) {
			select {
			case progress <- p:
			case <-ctx.Done():
			}
		})
		s.diskScan.running.Store(false)
		done <- diskScanResult{report, err}
	}()

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	enc := json.NewEncoder(w)
	controller := http.NewResponseController(w)
	send := func(frame any) bool {
		if err := enc.Encode(frame); err != nil {
			log.Printf("collie: send disk scan: %v", err)
			return false
		}
		if err := controller.Flush(); err != nil {
			log.Printf("collie: flush disk scan: %v", err)
			return false
		}
		return true
	}
	complete := func(result diskScanResult) {
		if result.err != nil {
			log.Printf("collie: scan disk: %v", result.err)
			send(map[string]string{"error": "无法读取这台电脑的磁盘容量"})
			return
		}
		retainDiskReport(&s.diskScan.last, &result.report)
		send(result.report)
	}
	for {
		select {
		case last = <-progress:
			if !send(map[string]diskReport{"progress": last}) {
				return
			}
		case result := <-done:
			complete(result)
			return
		case <-ctx.Done():
			if r.Context().Err() == nil {
				complete(diskResultAtDeadline(done, progress, last))
			}
			return
		}
	}
}

// Prefer a final sample already queued when the deadline fires. A blocked
// filesystem call must not extend the request while we wait for a result.
func diskResultAtDeadline(done <-chan diskScanResult, progress <-chan diskReport, last diskReport) diskScanResult {
	select {
	case result := <-done:
		return result
	default:
	}
	select {
	case last = <-progress:
	default:
	}
	last.Elapsed = diskScanLimit.Milliseconds()
	last.TimedOut = true
	return diskScanResult{report: last}
}

func retainDiskReport(slot *atomic.Pointer[diskReport], report *diskReport) {
	for {
		last := slot.Load()
		if (last != nil && last.At.After(report.At)) || slot.CompareAndSwap(last, report) {
			return
		}
	}
}

func (s *Server) writeCachedDiskReport(w http.ResponseWriter, r *http.Request, machine, path string) bool {
	if path == diskScanPath && r.Method == http.MethodGet {
		if slot, ok := s.diskScan.remote.Load(machine); ok {
			if report := slot.(*atomic.Pointer[diskReport]).Load(); report != nil {
				writeDiskReport(w, report)
				return true
			}
		}
	}
	return false
}

func (s *Server) captureDiskReport(body io.ReadCloser, machine string) io.ReadCloser {
	slot, _ := s.diskScan.remote.LoadOrStore(machine, new(atomic.Pointer[diskReport]))
	return &diskScanBody{ReadCloser: body, save: func(report *diskReport) {
		retainDiskReport(slot.(*atomic.Pointer[diskReport]), report)
	}}
}

// Keep the final frame at the hub too, so another browser can see it if the
// node disconnects. Progress frames still stream straight through.
type diskScanBody struct {
	io.ReadCloser
	pending []byte
	save    func(*diskReport)
}

func (b *diskScanBody) Read(dst []byte) (int, error) {
	n, err := b.ReadCloser.Read(dst)
	chunk := dst[:n]
	for len(chunk) > 0 {
		i := bytes.IndexByte(chunk, '\n')
		if i < 0 {
			b.pending = append(b.pending, chunk...)
			break
		}
		frame := append(b.pending, chunk[:i]...)
		if !bytes.HasPrefix(frame, []byte(`{"progress":`)) {
			var report diskReport
			if decodeErr := json.Unmarshal(frame, &report); decodeErr == nil && !report.At.IsZero() {
				b.save(&report)
			}
		}
		b.pending = b.pending[:0]
		chunk = chunk[i+1:]
	}
	return n, err
}
