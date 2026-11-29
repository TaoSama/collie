package collie

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestRehome(t *testing.T) {
	for _, c := range []struct{ p, home, want string }{
		{"/Users/luwentao/Workspaces/collie", "/home/luwentao", "/home/luwentao/Workspaces/collie"},
		{"/home/luwentao/Workspaces/collie", "/Users/luwentao", "/Users/luwentao/Workspaces/collie"},
		{"/data00/home/luwentao/x", "/Users/me", "/Users/me/x"},
		{"/root/x", "/home/me", "/home/me/x"},
		{"/Users/luwentao", "/home/luwentao", "/home/luwentao"},
		{"/home/me/x", "/home/me", ""}, // already this home
		{"/opt/x", "/home/me", ""},     // not under a home
		{"/Users", "/home/me", ""},
	} {
		if got := rehome(c.p, c.home); got != c.want {
			t.Errorf("rehome(%q, %q) = %q, want %q", c.p, c.home, got, c.want)
		}
	}
}

func TestResolveDir(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "Workspaces", "collie")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"~/Workspaces/collie", "Workspaces/collie", repo,
		"/Users/collie-nobody/Workspaces/collie", "/home/collie-nobody/Workspaces/collie"} {
		if got, err := resolveDir(home, p); err != nil || got != repo {
			t.Errorf("resolveDir(%q) = %q, %v; want %s", p, got, err, repo)
		}
	}
	if got, err := resolveDir(home, "~"); err != nil || got != home {
		t.Errorf("resolveDir(~) = %q, %v", got, err)
	}
	// A path that is there stays, even under another home.
	if real, err := os.UserHomeDir(); err == nil && homePrefixRe.MatchString(real) && isDir(real) {
		if got, err := resolveDir(home, real); err != nil || got != real {
			t.Errorf("resolveDir(%q) = %q, %v; want it unchanged", real, got, err)
		}
	}
	// Missing either way: say both places, start nowhere.
	_, err := resolveDir(home, "/Users/collie-nobody/nope")
	if err == nil || !strings.Contains(err.Error(), "/Users/collie-nobody/nope") || !strings.Contains(err.Error(), filepath.Join(home, "nope")) {
		t.Errorf("missing dir: %v", err)
	}
	if _, err := resolveDir(home, "/opt/collie-nobody"); err == nil {
		t.Error("missing dir outside any home: no error")
	}
}

func TestResolveDirOnNode(t *testing.T) {
	nodeHome := t.TempDir()
	repo := filepath.Join(nodeHome, "Workspaces", "collie")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	nodeHTTP := httptest.NewServer((&Server{home: nodeHome, node: true, web: fstest.MapFS{}}).NodeRoutes())
	defer nodeHTTP.Close()
	nodeURL, _ := url.Parse(nodeHTTP.URL)

	h := newHerdr(filepath.Join(t.TempDir(), "missing.sock"), "hub", "/root")
	box := &Machine{ID: "box", Name: "devbox", Home: nodeHome, Online: true, client: &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cp := req.Clone(req.Context())
			cp.URL.Scheme, cp.URL.Host, cp.RequestURI = nodeURL.Scheme, nodeURL.Host, ""
			return http.DefaultTransport.RoundTrip(cp)
		}),
	}}
	h.attach(box)
	// A computer whose home no pattern knows; the hub knows it.
	h.attach(&Machine{ID: "odd", Name: "odd", Home: "/srv/people/me", Online: true})
	s := &Server{herdr: h, home: "/root"}

	for _, p := range []string{"~/Workspaces/collie", repo, "/Users/collie-nobody/Workspaces/collie", "/srv/people/me/Workspaces/collie"} {
		if got, err := s.resolveDirOn(box, p); err != nil || got != repo {
			t.Errorf("resolveDirOn(%q) = %q, %v; want %s", p, got, err, repo)
		}
	}
	_, err := s.resolveDirOn(box, "/Users/collie-nobody/nope")
	if err == nil || !strings.Contains(err.Error(), "directory not found") || !strings.Contains(err.Error(), "devbox") {
		t.Errorf("missing dir on devbox: %v", err)
	}
}

func TestOrHome(t *testing.T) {
	if dir, fb := orHome("/h", "/h/x", nil); dir != "/h/x" || fb != "" {
		t.Errorf("found: %q %q", dir, fb)
	}
	dir, fb := orHome("/h", "", errors.New("directory not found: /h/nope"))
	if dir != "/h" || !strings.Contains(fb, "/h/nope") || !strings.Contains(fb, "home directory /h") {
		t.Errorf("missing: %q %q", dir, fb)
	}
	v := withCwd(map[string]any{"warning": "agent 停在对话框上"}, "/h", fb)
	if v["cwd"] != "/h" || !strings.HasPrefix(v["warning"].(string), fb) || !strings.HasSuffix(v["warning"].(string), "agent 停在对话框上") {
		t.Errorf("withCwd = %v", v)
	}
	if v := withCwd(map[string]any{}, "/h/x", ""); v["cwd"] != "/h/x" || v["warning"] != nil {
		t.Errorf("withCwd, no fallback = %v", v)
	}
}

func TestLaunchAgentChecksExplicitDirectory(t *testing.T) {
	f := newFakeHerdr(t)
	s := newRouterTestSuper(t, f).s
	repo := filepath.Join(s.home, "project")
	denied := filepath.Join(s.home, "denied")
	for _, dir := range []string{repo, denied} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(denied, 0o600); err != nil {
		t.Fatal(err)
	}

	for i, tc := range []struct {
		name, cwd, result string
		status            int
	}{
		{"missing", "removed-worktree", "目录不存在", 400},
		{"permission", denied, "没有权限进入目录", 400},
		{"empty", "", s.home, 200},
		{"present", "project", repo, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "permission" && os.Geteuid() == 0 {
				t.Skip("root can enter a directory without execute bits")
			}
			calls := f.count("workspace.create")
			body, err := json.Marshal(map[string]any{
				"kind": "claude", "name": tc.name, "cwd": tc.cwd, "require_cwd": true,
			})
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			s.launchAgent(w, httptest.NewRequest("POST", "/api/agents", bytes.NewReader(body)))
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.result) {
				t.Fatalf("case %d: status = %d, body = %s", i, w.Code, w.Body)
			}
			if created := f.count("workspace.create") - calls; (tc.status == 200 && created != 1) || (tc.status != 200 && created != 0) {
				t.Errorf("created %d workspaces", created)
			}
		})
	}
}

func TestCheckedLaunchRoutesToTargetNode(t *testing.T) {
	f := newFakeHerdr(t)
	s := newRouterTestSuper(t, f).s
	if err := os.Mkdir(filepath.Join(s.home, "project"), 0o700); err != nil {
		t.Fatal(err)
	}
	node := &Server{home: t.TempDir(), node: true}
	var paths []string
	for _, tc := range []struct {
		machine, want string
		handler       http.Handler
		status        int
	}{
		{"node", "目录不存在", node.NodeRoutes(), 400},
		{"offline", "不在线", nil, 503},
		{"older", "需要更新 Collie", http.NewServeMux(), 502},
	} {
		if tc.handler != nil {
			s.herdr.attach(&Machine{ID: tc.machine, Online: true, client: &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					paths = append(paths, r.URL.Path)
					w := httptest.NewRecorder()
					tc.handler.ServeHTTP(w, r)
					return w.Result(), nil
				}),
			}})
		}
		req := httptest.NewRequest("POST", "/api/agents", strings.NewReader(
			`{"kind":"claude","cwd":"project","require_cwd":true,"machine":"`+tc.machine+`"}`))
		w := httptest.NewRecorder()
		s.routed(s.launchAgent)(w, req)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s: status = %d, body = %s", tc.machine, w.Code, w.Body)
		}
	}
	if len(paths) != 2 || paths[0] != nodeLaunchAgentPath || paths[1] != nodeLaunchAgentPath {
		t.Errorf("forwarded paths = %v", paths)
	}
	if f.count("workspace.create") != 0 {
		t.Fatal("started a workspace on the hub")
	}
}

// A directory that isn't there starts the worker in home, and says so.
func TestSpawnMissingDirFallsBackToHome(t *testing.T) {
	f := newFakeHerdr(t)
	sp := newRouterTestSuper(t, f)
	w, started, err := sp.Spawn(SpawnSpec{Kind: "claude", Cwd: "/Users/collie-nobody/nope", Task: "x", Name: "lost", Alias: new(string)})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if err := <-started; err != nil {
		t.Fatalf("start: %v", err)
	}
	if w.Cwd != sp.s.home || !strings.Contains(w.CwdFallback, "/Users/collie-nobody/nope") {
		t.Errorf("cwd = %q, fallback = %q; want home %s and a reason", w.Cwd, w.CwdFallback, sp.s.home)
	}
	sp.flush()
	persisted, err := loadState(sp.db)
	if err != nil {
		t.Fatal(err)
	}
	if restored := persisted.Workers[w.Name]; restored == nil || restored.CwdFallback != w.CwdFallback {
		t.Fatalf("directory fallback was lost on reload: %+v", restored)
	}
	if ev := chatEvents(sp); !strings.Contains(ev, "目录不存在") {
		t.Errorf("chat = %q, want the fallback said", ev)
	}
}
