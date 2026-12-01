package collie

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"mime"
	"net/http"
	"strings"
	"sync"
)

// Keep the policy for the embedded report aligned with the static demo's meta CSP.
const htmlViewerCSP = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; " +
	"img-src data:; font-src data:; connect-src 'none'; frame-src 'none'; worker-src 'none'; " +
	"object-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'"

var webBuildOnce struct {
	sync.Once
	v string
}

// shellFiles are what a launch needs before it can draw anything. The
// service worker keeps them, so an installed app starts without the network.
var shellFiles = []string{
	"/", "/icon.svg", "/icon-512.png", "/manifest.webmanifest",
	"/vendor/xterm.css", "/vendor/katex/katex.min.css",
	"/archive-delete.css", "/archive-delete.js",
	"/app.css", "/app-layout.css", "/app-task-panel.css", "/app-terminal.css",
	"/app-messages.css", "/app-decisions-search.css", "/app-composer.css", "/app-automation.css",
	"/app-dialogs.css", "/app-reader.css", "/app-responsive.css", "/app-pickers.css",
	"/app-memory.css", "/app-settings.css", "/app-session-states.css", "/app-devices.css",
	"/app-inbox-list.css", "/app-inbox-detail.css", "/app-extensions.css", "/app-header-status.css",
	"/app-compact-layout.css", "/app-extension-status.css", "/app-inbox-filter.css", "/app-router.css",
	"/diagnostics.css", "/machine-disk.css", "/delivery-receipts.css", "/media.css", "/file-quotes.css", "/rich-text.css", "/inbox-message.css", "/inbox-group-receipts.css", "/inbox-github.css", "/workbench.css", "/workbench-view.css", "/workbench-today.css", "/workbench-triage.css", "/workbench-tools.css", "/workbench-messages.css", "/icons.css", "/skins.css", "/share.css",
	"/vendor/katex/katex.min.js",
	"/imgedit.js", "/icons.js", "/threads.js", "/tasks.js", "/task-delivery.js", "/machines.js", "/diagnostics.js", "/machine-disk.js", "/ext.js", "/lark-bot-settings.js",
	"/header_status.js", "/wheel.js", "/screencache.js", "/workbench.js", "/workbench-shell.js", "/workbench-views.js", "/workbench-today.js", "/workbench-triage.js", "/workbench-add.js", "/workbench-text.js", "/workbench-readouts.js", "/workbench-tools.js", "/workbench-messages.js", "/rich-content.js", "/markdown.js", "/rich-text.js",
	"/inbox-message.js", "/inbox-group-receipts.js", "/inbox-lark.js", "/inbox-list.js", "/inbox-filters.js", "/inbox-history.js", "/inbox-read-progress.js", "/inbox-github.js", "/highlight.js", "/chat-unread.js", "/delivery-receipts.js", "/html-selection.js", "/image-zoom.js", "/file-quotes.js", "/share-storage.js", "/share.js", "/app.js",
	"/rich-diagram.js", "/vendor/mermaid/mermaid.tiny.js", "/vendor/mermaid/LICENSE", "/vendor/mermaid/THIRD_PARTY_NOTICES",
	"/workbench-today-data.js", "/workbench-today-status.js", "/workbench-today-status.css",
}

// xterm loads on the first visit to a terminal. The worker caches vendor
// requests on demand and the hash still invalidates that cached copy.
const xtermScript = "/vendor/xterm.js"

// webBuild fingerprints the web app's files, the service worker's included.
func (s *Server) webBuild() string {
	webBuildOnce.Do(func() {
		h := sha256.New()
		for _, p := range append([]string{"/sw.js", "/html-viewer.html", xtermScript}, shellFiles...) {
			if p == "/" {
				p = "/index.html"
			}
			b, _ := fs.ReadFile(s.web, p[1:])
			h.Write(b)
		}
		webBuildOnce.v = hex.EncodeToString(h.Sum(nil)[:6])
	})
	return webBuildOnce.v
}

func init() {
	_ = mime.AddExtensionType(".woff2", "font/woff2")
}

func (s *Server) static() http.Handler {
	files := http.FileServerFS(s.web)
	// Embedded files have no modification time, so browsers would guess how
	// long to keep them and run an old app.js after an upgrade. Tag each file
	// by its content and have the browser revalidate every time.
	var etags sync.Map
	etag := func(p string) string {
		if v, ok := etags.Load(p); ok {
			return v.(string)
		}
		b, err := fs.ReadFile(s.web, p)
		if err != nil {
			return ""
		}
		sum := sha256.Sum256(b)
		tag := `"` + hex.EncodeToString(sum[:8]) + `"`
		etags.Store(p, tag)
		return tag
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if p == "sw.js" {
			s.serviceWorker(w, r)
			return
		}
		if p == "html-viewer.html" {
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
			w.Header().Set("Content-Security-Policy", htmlViewerCSP)
		}
		if tag := etag(p); tag != "" {
			w.Header().Set("ETag", tag)
			w.Header().Set("Cache-Control", "no-cache")
			// Compressed responses carry the tag as weak (W/"…").
			if strings.TrimPrefix(r.Header.Get("If-None-Match"), "W/") == tag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		files.ServeHTTP(w, r)
	})
}

// serviceWorker serves web/sw.js stamped with this build and its file list.
// A new build changes the script's bytes, which is how the browser learns to
// fetch the new app shell.
func (s *Server) serviceWorker(w http.ResponseWriter, r *http.Request) {
	b, err := fs.ReadFile(s.web, "sw.js")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	list, err := json.Marshal(shellFiles)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	b = bytes.Replace(b, []byte(`"__BUILD__"`), []byte(`"`+s.webBuild()+`"`), 1)
	b = bytes.Replace(b, []byte(`["__SHELL__"]`), list, 1)
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(b)
}
