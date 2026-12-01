package collie

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeDeleteClaudeFixture(t *testing.T, home, session string) string {
	t.Helper()
	dir := filepath.Join(home, ".claude", "projects", "-fixture")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, session+".jsonl")
	body := fmt.Sprintf("{\"sessionId\":%q,\"cwd\":%q}\n", session, home)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestArchiveDeleteAcrossNodes(t *testing.T) {
	s := lifecycleFixture(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	s.auths = newAuth(s.sup.db, "master-test-token")
	s.token = "master-test-token"
	s.web = os.DirFS(s.home)
	history.Lock()
	oldList, oldLoaded := history.list, history.loaded
	history.list, history.loaded = nil, true
	history.Unlock()
	t.Cleanup(func() {
		history.Lock()
		history.list, history.loaded = oldList, oldLoaded
		history.Unlock()
	})
	node := &Server{home: t.TempDir(), node: true}
	fake := newFakeHerdr(t)
	node.herdr = newHerdr("", "node", node.home)
	node.herdr.local.conn.dial = fake.dial
	var connected *Machine
	s.herdr, connected = remoteNode(t, fake, node.NodeRoutes(), true)
	now := time.Now()
	for _, machine := range []string{"mac", "offline"} {
		s.auths.devices[machine] = &Device{ID: machine, Kind: "machine", Name: machine, CreatedAt: now}
	}
	ids := map[string]string{
		"one": "a75d80eb-f2f9-45a8-bf0a-071ee2f24d12", "locked": "21b505ea-4ab4-45bc-9bbe-25c571c5c652",
		"two": "0a993b44-42a1-4e6e-b6ce-f9a5e5993350", "offline": "9bc32676-601c-4f72-8720-9104560a4391",
		"stopped": "4921d4d8-1010-4767-97b8-8a9c125fb0d6", "later": "ea5f343c-60ec-442a-85dc-cf71afc1ea3c",
	}
	paths := map[string]string{}
	archive := func(name string) string {
		t.Helper()
		machine, home := "mac", node.home
		if name == "offline" {
			machine, home = "offline", s.home
		}
		key := sessionKey(machine, "claude", ids[name])
		paths[name] = writeDeleteClaudeFixture(t, home, ids[name])
		if err := writeLocalArchive(t.Context(), s.sup.db, key, &sessionArchive{Name: name, Cwd: home}, now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
		return lifecycleID(key)
	}
	one, locked, two, offline := archive("one"), archive("locked"), archive("two"), archive("offline")
	paths["stopped"] = writeDeleteClaudeFixture(t, node.home, ids["stopped"])
	s.recordStopped(&Ended{Machine: "mac", Kind: "claude", Session: ids["stopped"], Ended: now})
	node.headless.mu.Lock()
	node.headless.slotLocked(ids["locked"]).running = true
	node.headless.mu.Unlock()

	mux := http.NewServeMux()
	s.hubRoutes(mux)
	req := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		r.Header.Set("Authorization", "Bearer "+s.token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	plan := func(query string) (string, []archivePlanItem) {
		t.Helper()
		w := req(http.MethodGet, sessionLifecyclePath+"/deletion-plan"+query, nil)
		var plan struct {
			Token    string
			Sessions []archivePlanItem
		}
		if err := json.Unmarshal(w.Body.Bytes(), &plan); w.Code != 200 || err != nil || plan.Token == "" {
			t.Fatalf("plan: %d %s (%v)", w.Code, w.Body, err)
		}
		return plan.Token, plan.Sessions
	}
	execute := func(token string) map[string]archiveDeleteResult {
		t.Helper()
		w := req(http.MethodPost, sessionLifecyclePath+"/delete", map[string]string{"token": token})
		if w.Code != 200 || w.Header().Get("Content-Type") != machineReportContentType {
			t.Fatalf("delete: %d %s", w.Code, w.Body)
		}
		dec := json.NewDecoder(w.Body)
		results := map[string]archiveDeleteResult{}
		for {
			var frame struct {
				Progress *archiveDeleteResult
				Done     bool
			}
			if err := dec.Decode(&frame); err != nil {
				t.Fatal(err)
			}
			if frame.Done {
				if err := dec.Decode(&frame); err != io.EOF {
					t.Fatalf("extra frames: %v", err)
				}
				return results
			}
			if frame.Progress == nil {
				t.Fatal("missing progress")
			}
			results[frame.Progress.ID] = *frame.Progress
		}
	}
	token, items := plan("?id=" + one)
	if len(items) != 1 || items[0].ID != one || items[0].Bytes == nil || *items[0].Bytes == 0 {
		t.Fatalf("single plan: %+v", items)
	}
	if got := execute(token)[one]; got.Status != "deleted" || got.Bytes == nil || *got.Bytes != *items[0].Bytes {
		t.Fatalf("single delete: %+v", got)
	}
	if w := req(http.MethodPost, sessionLifecyclePath+"/delete", map[string]string{"token": token}); w.Code != 409 {
		t.Fatalf("reused confirmation: %d %s", w.Code, w.Body)
	}

	token, items = plan("")
	if len(items) != 3 {
		t.Fatalf("bulk scope: %+v", items)
	}
	archive("later")
	// A node that was shown offline is excluded from this confirmation,
	// even if it reconnects while the dialog is open.
	reconnected := *connected
	reconnected.ID = "offline"
	s.herdr.attach(&reconnected)
	results := execute(token)
	if len(results) != 3 || results[locked].Status != "occupied" || results[offline].Status != "offline" || results[two].Status != "deleted" {
		t.Fatalf("bulk results: %+v", results)
	}
	s.remember(&Ended{Machine: "mac", Kind: "claude", Session: ids["one"], Ended: time.Now()})
	stopped, _ := lifecyclePage(t, s, "stopped", "", "")
	if len(stopped) != 1 || stopped[0].Session != ids["stopped"] {
		t.Fatalf("late report brought back a deleted session: %+v", stopped)
	}
	for name, path := range paths {
		_, err := os.Stat(path)
		wantRemoved := name == "one" || name == "two"
		if wantRemoved && !errors.Is(err, os.ErrNotExist) || !wantRemoved && err != nil {
			t.Errorf("%s removed=%t: %v", name, wantRemoved, err)
		}
	}
	seen := map[string]bool{}
	for _, row := range mustArchiveDeleteEntries(t, s) {
		seen[row.Session] = true
	}
	if len(seen) != 3 || !seen[ids["locked"]] || !seen[ids["offline"]] || !seen[ids["later"]] {
		t.Fatalf("remaining archive: %v", seen)
	}
}

func mustArchiveDeleteEntries(t *testing.T, s *Server) []sessionLifecycle {
	t.Helper()
	current, err := s.archivedDeleteEntries(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	return current
}

func TestArchiveDeleteRejectsStalePlan(t *testing.T) {
	s := lifecycleFixture(t)
	entry := sessionLifecycle{Ended: Ended{
		ID:      lifecycleID("|claude|db28a4d8-1010-4767-97b8-8a9c125fb0d6"),
		Session: "db28a4d8-1010-4767-97b8-8a9c125fb0d6", Kind: "claude",
	}, ArchivedAt: time.UnixMilli(1), Version: 1}
	key := sessionKey(entry.Machine, entry.Kind, entry.Session)
	if err := writeLocalArchive(t.Context(), s.sup.db, key, nil, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.currentDeleteArchive(t.Context(), entry); err != nil {
		t.Fatal(err)
	}
	if err := writeLocalArchive(t.Context(), s.sup.db, key, nil, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.currentDeleteArchive(t.Context(), entry); !errors.Is(err, errArchiveVersion) {
		t.Fatalf("unarchived target accepted: %v", err)
	}
	if err := writeLocalArchive(t.Context(), s.sup.db, key, nil, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.currentDeleteArchive(t.Context(), entry); !errors.Is(err, errArchiveVersion) {
		t.Fatalf("re-archived target accepted: %v", err)
	}
}

func TestClaudeArchiveDeleteRejectsWrongFile(t *testing.T) {
	s := lifecycleFixture(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	id := "860fff59-1f6b-4201-8f4a-8f3ad4b64296"
	e := sessionLifecycle{Ended: Ended{Session: id, Kind: "claude"}, ArchivedAt: time.Now()}
	outside := writeDeleteClaudeFixture(t, t.TempDir(), id)
	inside := writeDeleteClaudeFixture(t, s.home, id)
	if err := os.Remove(inside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, inside); err != nil {
		t.Fatal(err)
	}
	if err := s.deleteArchivedClaude(t.Context(), e); !errors.Is(err, errArchiveIdentity) {
		t.Fatalf("symlink target accepted: %v", err)
	}
	if err := os.Remove(inside); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inside, []byte("{\"sessionId\":\"some-other-session\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.deleteArchivedClaude(t.Context(), e); !errors.Is(err, errArchiveIdentity) {
		t.Fatalf("unrelated transcript accepted: %v", err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal(err)
	}
	traversal := e
	traversal.Session = "../" + e.Session
	if validDeleteArchive(traversal) {
		t.Fatal("path traversal accepted")
	}
}

func TestArchiveDeleteConfirmationIsBoundToItsOwner(t *testing.T) {
	store := archivePlanStore{}
	token := store.save(archivePlan{owner: "browser-a", at: time.Now()})
	if _, ok := store.take(token, "browser-b"); ok {
		t.Fatal("another browser consumed the confirmation")
	}
	if _, ok := store.take(token, "browser-a"); !ok {
		t.Fatal("owner could not redeem the confirmation")
	}
	if _, ok := store.take(token, "browser-a"); ok {
		t.Fatal("confirmation can be replayed")
	}
}
