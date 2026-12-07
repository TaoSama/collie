package collie

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
)

// routerReadFile keeps a copy of the ROUTER.md the running Collie read.
const routerReadFile = ".router-read.md"

// routerDocChanged: ROUTER.md was just written (a new build, new settings).
// The running Collie read it when its session began; if it now says
// something else, have it read it again.
func (sp *Super) routerDocChanged(dir string, doc []byte) {
	read, err := os.ReadFile(filepath.Join(dir, routerReadFile))
	if err != nil || bytes.Equal(read, doc) {
		return // no session has read it yet, or nothing changed
	}
	os.WriteFile(filepath.Join(dir, routerReadFile), doc, 0o600)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if t := sp.rereadTrig; t != nil && t.Status == "queued" {
		return // already asked
	}
	sp.rereadTrig = sp.ingestLocked("system", mainThread, "collie", "ROUTER.md changed (a new Collie build or new settings). Re-read it now and work by it from here on. Nothing to tell the human.", "", "", "")
}

// routerReadsFresh: a new session is starting and reads ROUTER.md as it is.
// It returns what it replaced, for routerKept should no session start.
func (sp *Super) routerReadsFresh() (prev routerRead) {
	rs := &sp.rsync
	rs.rereadMu.Lock() // a sync finishing now must not ask about an older one
	defer rs.rereadMu.Unlock()
	rs.rereadGen++
	rs.reread = nil // it reads them anyway
	dir := sp.routerDir()
	prev.marker, _ = os.ReadFile(filepath.Join(dir, routerReadFile))
	if b, err := os.ReadFile(filepath.Join(dir, "ROUTER.md")); err == nil {
		os.WriteFile(filepath.Join(dir, routerReadFile), b, 0o600)
	}
	sp.mu.Lock()
	if t := sp.rereadTrig; t != nil && t.Status == "queued" {
		t.Status = "ignored" // it reads them anyway
		prev.ignored = t
	}
	sp.rereadTrig = nil
	sp.mu.Unlock()
	return prev
}

// routerRead is what routerReadsFresh replaced.
type routerRead struct {
	marker  []byte   // routerReadFile as it was, nil if there was none
	ignored *Trigger // the queued re-read it set aside
}

// routerKept undoes routerReadsFresh when no new session started after it:
// the running Collie, if any, still has only what it read or was asked
// about before, so that goes back, and ROUTER.md as it is now is asked about.
func (sp *Super) routerKept(prev routerRead) {
	dir := sp.routerDir()
	machine := sp.routerOn()
	rs := &sp.rsync
	rs.rereadMu.Lock()
	sp.mu.Lock()
	if t := prev.ignored; t != nil && t.Status == "ignored" && sp.rereadTrig == nil {
		t.Status, sp.rereadTrig = "queued", t
		sp.changed()
	}
	sp.mu.Unlock()
	asked := false
	if prev.marker != nil { // else nothing was on record: it stays as read
		if err := os.WriteFile(filepath.Join(dir, routerReadFile), prev.marker, 0o600); err != nil {
			log.Printf("router reread: %v", err)
		}
		if doc, err := os.ReadFile(filepath.Join(dir, "ROUTER.md")); err != nil {
			log.Printf("router reread: %v", err)
		} else {
			sp.askRereadLocked(dir, doc, machine)
			asked = true
		}
	}
	rs.rereadMu.Unlock()
	if asked && machine != "" {
		sp.syncRouterNow()
	}
}

// askRereadLocked: ROUTER.md now holds doc. Collie on the hub is asked at
// once; on another computer, once a sync has sent it there. The caller holds
// rsync.rereadMu.
func (sp *Super) askRereadLocked(dir string, doc []byte, machine string) {
	rs := &sp.rsync
	rs.rereadGen++
	if machine == "" {
		rs.reread, rs.rereadFor = nil, ""
		sp.routerDocChanged(dir, doc)
	} else { // Collie reads its computer's copy: ask once a sync has sent this one
		rs.reread, rs.rereadFor = doc, machine
	}
}
