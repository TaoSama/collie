package collie

import (
	"encoding/json"
	"fmt"
	"github.com/TaoSama/collie/web"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFileDirectoryPages(t *testing.T) {
	home := t.TempDir()
	for _, dir := range []string{"docs", "docs/sub", "elsewhere"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 101 {
		name := filepath.Join(home, "docs", fmt.Sprintf("file-%03d", i))
		if err := os.WriteFile(name, []byte("abc"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "docs", ".hidden"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"alias": "sub", "dangling": "absent", "loop": "."} {
		if err := os.Symlink(target, filepath.Join(home, "docs", name)); err != nil {
			t.Fatal(err)
		}
	}

	s := &Server{home: home, token: "test-token", web: web.FS}
	request := func(p, cursor string, authenticated bool) *httptest.ResponseRecorder {
		q := url.Values{"path": {p}, "cursor": {cursor}}
		r := httptest.NewRequest(http.MethodGet, fileDirectoryPath+"?"+q.Encode(), nil)
		if authenticated {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: s.token})
		}
		w := httptest.NewRecorder()
		s.Routes().ServeHTTP(w, r)
		return w
	}
	parse := func(w *httptest.ResponseRecorder, status int) (page struct {
		Path, Real, Next, Code string
		Items                  []directoryItem
	}) {
		t.Helper()
		if w.Code != status {
			t.Fatalf("status=%d, want %d: %s", w.Code, status, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return
	}
	if w := request("~/docs", "", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated directory: status %d", w.Code)
	}
	first := parse(request("~/docs", "", true), http.StatusOK)
	if len(first.Items) != directoryPageSize || first.Path != "~/docs" || first.Next == "" {
		t.Fatalf("first page size=%d path=%q next=%q", len(first.Items), first.Path, first.Next)
	}
	for i, name := range []string{"alias", "loop", "sub", ".hidden"} {
		if first.Items[i].Name != name {
			t.Fatalf("item %d: %+v, want %s", i, first.Items[i], name)
		}
	}
	if first.Items[0].Kind != "directory" || first.Items[0].Real != filepath.Join(first.Real, "sub") ||
		first.Items[1].Real != first.Real || first.Items[3].Size == nil || *first.Items[3].Size != 0 ||
		first.Items[4].Kind != "broken" {
		t.Fatalf("incorrect directory types or sizes: %+v", first.Items[:5])
	}
	if err := os.WriteFile(filepath.Join(home, "docs", "aardvark"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	next := parse(request("~/docs", first.Next, true), http.StatusOK)
	if len(next.Items) != 6 || next.Next != "" || next.Items[0].Name != "file-095" ||
		next.Items[0].Size == nil || *next.Items[0].Size != 3 {
		t.Fatalf("unexpected continuation: %+v", next)
	}
	if got := parse(request("~/elsewhere", first.Next, true), http.StatusGone).Code; got != "expired" {
		t.Fatalf("cross-directory cursor code = %q", got)
	}
	expired := s.directories.pages[first.Next]
	expired.expires = time.Now().Add(-time.Second)
	s.directories.pages[first.Next] = expired
	parse(request("~/docs", first.Next, true), http.StatusGone)
	if got := parse(request("~/missing", "", true), http.StatusNotFound).Code; got != "missing" {
		t.Fatalf("missing directory code = %q", got)
	}
	empty := parse(request("~/elsewhere", "", true), http.StatusOK)
	if empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("empty directory items = %+v", empty.Items)
	}
}
