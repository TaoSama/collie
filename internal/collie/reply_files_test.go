package collie

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/TaoSama/collie/web"
)

func TestChatReplyFilesAPIAndPersistence(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	st, err := loadState(db)
	if err != nil {
		t.Fatal(err)
	}
	machine := &Machine{ID: "node-1", Name: "Build report host"}
	s := &Server{
		token: "master", auths: newAuth(db, "master"), home: dir, web: web.FS,
		herdr: newHerdr(filepath.Join(dir, "herdr.sock"), "hub", dir),
	}
	s.herdr.local.conn.dial = newFakeHerdr(t).dial
	s.herdr.remote[machine.ID] = machine
	s.auths.devices[hashToken("node-token")] = &Device{ID: machine.ID, Kind: "machine"}
	s.sup = &Super{s: s, db: db, dir: dir, st: st}
	mux := http.NewServeMux()
	s.superRoutes(mux)
	call := func(method, url, token string, body any) *httptest.ResponseRecorder {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, url, bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	serve := func(want int, token string, body map[string]any) {
		t.Helper()
		rec := call("POST", "/api/super/reply", token, body)
		if rec.Code != want {
			t.Fatalf("status %d, want %d: %s", rec.Code, want, rec.Body)
		}
	}

	file := filepath.Join(dir, "report & notes.md")
	if err := os.WriteFile(file, []byte("file body kept on disk"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	local := link + "/./report & notes.md"
	remote := machine.Name + ":/work/./build.html"
	body, err := parseReply([]string{"--file", local, "Report", "--file", remote}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if body["files"] != nil || !slices.Equal(body["file_paths"].([]string), []string{local, remote}) {
		t.Fatalf("expected file paths only, got %+v", body)
	}
	serve(200, "master", body)
	serve(200, "node-token", map[string]any{"text": "Node report", "thread": "chat:other", "file_paths": []string{"/work/test.md", "hub:" + local}})

	for _, invalid := range []string{"", "/./", dir, filepath.Join(dir, "missing"), "relative.md", "node-1:", "node-1:relative", "no-such-machine:/report.md", "/bad\x00path"} {
		t.Run(invalid, func(t *testing.T) {
			serve(400, "master", map[string]any{"text": "Invalid", "file_paths": []string{local, invalid}})
		})
	}
	for _, prefix := range []string{"hub:", "local:"} {
		for _, invalid := range []string{dir, filepath.Join(dir, "missing")} {
			serve(400, "node-token", map[string]any{"text": "Invalid", "file_paths": []string{prefix + invalid}})
		}
	}
	for _, thread := range []string{"ext:wechat:test", "draft:e1", "workbench:asks"} {
		serve(400, "master", map[string]any{"text": "Invalid", "thread": thread, "file_paths": []string{local}})
	}
	serve(400, "master", map[string]any{"text": "Invalid", "to": "wechat", "file_paths": []string{local}})

	want := []replyFile{
		{Name: "report & notes.md", Path: filepath.Clean(local)},
		{Name: "build.html", Path: "/work/build.html", Machine: machine.ID},
	}
	rec := call("GET", "/api/super", "master", nil)
	var view superView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Entries) == 0 || !slices.Equal(view.Entries[0].Files, want) || strings.Contains(rec.Body.String(), "file body kept on disk") {
		t.Fatalf("unexpected snapshot: %s", rec.Body)
	}
	s.sup.mu.Lock()
	err = s.sup.flushLocked()
	s.sup.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := loadState(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Entries) != 2 || !slices.Equal(reloaded.Entries[0].Files, want) ||
		!slices.Equal(reloaded.Entries[1].Files, []replyFile{{Name: "test.md", Path: "/work/test.md", Machine: machine.ID}, want[0]}) {
		t.Fatalf("unexpected stored entries: %+v", reloaded.Entries)
	}
}
