package collie

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	previewTTL       = 10 * time.Minute
	previewMaxLeases = 128
)

type previewScope struct {
	root        *os.Root
	machine     string
	ticket      string
	origin      string
	assetOrigin string
}

type previewLease struct {
	previewScope
	expires time.Time
	timer   *time.Timer
}

type previewStore struct {
	mu     sync.Mutex
	leases map[string]previewLease
}

func (s *previewStore) issue(scope previewScope) string {
	token := randomToken()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leases == nil {
		s.leases = make(map[string]previewLease)
	}
	if len(s.leases) >= previewMaxLeases {
		var oldest string
		for key, lease := range s.leases {
			if oldest == "" || lease.expires.Before(s.leases[oldest].expires) {
				oldest = key
			}
		}
		s.remove(oldest)
	}
	s.leases[token] = previewLease{
		previewScope: scope,
		expires:      time.Now().Add(previewTTL),
		timer: time.AfterFunc(previewTTL, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.remove(token)
		}),
	}
	return token
}

// Holding the mutex until the file is open keeps eviction from closing the
// root mid-open. The returned file has its own descriptor.
func (s *previewStore) open(token, rel string, origin string) (previewScope, *os.File, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lease, ok := s.leases[token]
	if !ok || lease.origin != origin {
		return previewScope{}, nil, http.StatusNotFound
	}
	if !time.Now().Before(lease.expires) {
		s.remove(token)
		return previewScope{}, nil, http.StatusNotFound
	}
	if lease.root == nil {
		return lease.previewScope, nil, http.StatusOK
	}
	file, status := openPreviewAsset(lease.root, rel)
	return lease.previewScope, file, status
}

func (s *previewStore) remove(token string) {
	lease, ok := s.leases[token]
	if !ok {
		return
	}
	delete(s.leases, token)
	lease.timer.Stop()
	if lease.root != nil {
		closePreviewRoot(lease.root)
	}
}

func closePreviewRoot(root *os.Root) {
	if err := root.Close(); err != nil {
		log.Printf("close preview directory: %v", err)
	}
}

var previewTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".json": "application/json", ".map": "application/json", ".txt": "text/plain; charset=utf-8",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp", ".ico": "image/x-icon",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".wav": "audio/wav", ".mp4": "video/mp4", ".webm": "video/webm",
	".wasm": "application/wasm",
}

func previewType(rel string) string { return previewTypes[strings.ToLower(path.Ext(rel))] }

// Residual escapes are not decoded again. Reject encoded path syntax
// and nested encodings as well, including paths from the node query API.
var previewPathEscape = regexp.MustCompile(`(?i)%(?:00|25|2e|2f|3a|5c)`)

func validPreviewPath(rel string) bool {
	return rel != "." && fs.ValidPath(rel) && !strings.ContainsAny(rel, "\\:\x00") && !previewPathEscape.MatchString(rel)
}

func openPreviewAsset(root *os.Root, rel string) (*os.File, int) {
	if !validPreviewPath(rel) || previewType(rel) == "" {
		return nil, http.StatusNotFound
	}
	// os.Root checks symlink containment during the open, including when
	// components are renamed or replaced between the stat and the open.
	info, err := root.Stat(rel)
	if err != nil || !info.Mode().IsRegular() {
		return nil, http.StatusNotFound
	}
	if info.Size() > fileHTMLMax {
		return nil, http.StatusRequestEntityTooLarge
	}
	file, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, http.StatusNotFound
	}
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		closePreviewFile(file)
		return nil, http.StatusNotFound
	}
	return file, http.StatusOK
}

func closePreviewFile(file *os.File) {
	if err := file.Close(); err != nil {
		log.Printf("close preview file: %v", err)
	}
}

func readPreviewBytes(r io.Reader) ([]byte, int) {
	body, err := io.ReadAll(io.LimitReader(r, fileHTMLMax+1))
	if err != nil {
		return nil, http.StatusBadGateway
	}
	if len(body) > fileHTMLMax {
		return nil, http.StatusRequestEntityTooLarge
	}
	return body, http.StatusOK
}

func (s *Server) openPreviewRoot(raw string) (*os.Root, previewResult, int) {
	p := s.expand(raw)
	rel := path.Base(p)
	if !isHTMLPath(raw) || !isHTMLPath(p) || !validPreviewPath(rel) || strings.ContainsRune(p, 0) {
		return nil, previewResult{}, http.StatusBadRequest
	}
	root, err := os.OpenRoot(path.Dir(p))
	if err != nil {
		return nil, previewResult{}, http.StatusNotFound
	}
	f, status := openPreviewAsset(root, rel)
	if status != http.StatusOK {
		closePreviewRoot(root)
		return nil, previewResult{}, status
	}
	defer closePreviewFile(f)
	body, status := readPreviewBytes(f)
	if status != http.StatusOK || bytes.IndexByte(body, 0) >= 0 {
		closePreviewRoot(root)
		if status == http.StatusOK {
			status = http.StatusBadRequest
		}
		return nil, previewResult{}, status
	}
	return root, previewResult{Path: s.tilde(p), Size: len(body), File: rel}, http.StatusOK
}

// Use the close result on response bodies, since a failed node stream should
// leave a diagnostic without logging its ticket or local paths.
func closePreviewBody(body io.Closer) {
	if err := body.Close(); err != nil && !errors.Is(err, fs.ErrClosed) {
		log.Printf("close preview response: %v", err)
	}
}
