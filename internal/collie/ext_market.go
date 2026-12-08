package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Marketplaces (extensions/README.md §9): a GitHub repository, private or
// not, with collie-marketplace.json at its root listing the extensions in it.
// The hub reads the index, installs a package (a directory at a pinned
// commit, or an archive attached to a release, ext_market_pkg.go) into
// COLLIE_HOME/market/pkgs/<id>/<version>/ with every file's sha256, and the
// computer that runs it downloads the package from the hub (with its own
// device token) and checks each file. Only the hub holds the repository token.

const (
	marketIndexFile = "collie-marketplace.json"

	marketWait      = 2 * time.Minute
	marketTarMost   = 256 << 20
	marketSourceHub = "collie-hub:" // a package's source.base: from the hub's cache
)

// ExtMarketRef is where an installed extension came from.
type ExtMarketRef struct {
	Repo    string            `json:"repo"`
	Commit  string            `json:"commit"`
	Path    string            `json:"path,omitempty"`
	Package string            `json:"package,omitempty"` // release:<tag>/<file>
	Files   map[string]string `json:"files"`             // relative path → sha256
}

// ExtMarket is one configured marketplace (kv "ext_markets"; its token is
// in COLLIE_HOME/market/secrets.json).
type ExtMarket struct {
	Repo     string        `json:"repo"` // owner/name
	Ref      string        `json:"ref"`  // branch or tag, "" for the default branch
	Name     string        `json:"name,omitempty"`
	Disabled bool          `json:"disabled,omitempty"`
	Commit   string        `json:"commit,omitempty"`
	Checked  time.Time     `json:"checked,omitempty"`
	Error    string        `json:"error,omitempty"`
	Index    []MarketEntry `json:"index,omitempty"`
}

// MarketEntry is one line of collie-marketplace.json.
type MarketEntry struct {
	ID          string         `json:"id"`
	Path        string         `json:"path,omitempty"`    // a directory of the repository
	Package     *MarketPackage `json:"package,omitempty"` // or a built archive in a release
	Version     string         `json:"version"`
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
}

type marketIndex struct {
	Name       string        `json:"name"`
	Extensions []MarketEntry `json:"extensions"`
}

func marketDir(home string) string { return filepath.Join(home, "market") }

func marketPackagesDir(home string) string {
	return filepath.Join(marketDir(home), "pkgs")
}

func validRepo(r string) bool {
	o, n, ok := strings.Cut(r, "/")
	return ok && o != "" && n != "" && !strings.ContainsAny(r, " ?#@:") && strings.Count(r, "/") == 1 && !strings.Contains(r, "..")
}

// addMarket adds or changes a marketplace; token "" keeps the one saved.
func (h *extHost) addMarket(ctx context.Context, repo, ref, token string) (ExtMarket, error) {
	repo = marketRepoName(repo)
	if !validRepo(repo) {
		return ExtMarket{}, fmt.Errorf("仓库写成 owner/name")
	}
	h.marketMu.Lock()
	defer h.marketMu.Unlock()
	ms, err := h.readMarkets()
	if err != nil {
		return ExtMarket{}, err
	}
	i := indexOfMarket(ms, repo)
	if i < 0 {
		ms = append(ms, ExtMarket{Repo: repo})
		i = len(ms) - 1
	}
	m := &ms[i]
	if token != "" {
		toks, err := h.marketTokens()
		if err != nil {
			return ExtMarket{}, err
		}
		toks[m.Repo] = token
		if err := h.saveMarketTokens(toks); err != nil {
			return ExtMarket{}, err
		}
	}
	m.Ref = ref
	if !m.Disabled {
		h.readIndex(ctx, m)
	}
	if err := h.saveMarkets(ms); err != nil {
		return *m, err
	}
	if !m.Disabled && m.Error != "" {
		return *m, fmt.Errorf("%s", m.Error)
	}
	return *m, nil
}

func (h *extHost) removeMarket(repo string) error {
	h.marketMu.Lock()
	defer h.marketMu.Unlock()
	ms, err := h.readMarkets()
	if err != nil {
		return err
	}
	i := indexOfMarket(ms, repo)
	if i < 0 {
		return nil
	}
	repo = ms[i].Repo
	if sameMarketRepo(repo, defaultMarketRepo) {
		if err := h.initDefaultMarket(); err != nil {
			return err
		}
	}
	toks, err := h.marketTokens()
	if err != nil {
		return fmt.Errorf("删除市场 Token：%w", err)
	}
	token, hasToken := toks[repo]
	if hasToken {
		delete(toks, repo)
		if err := h.saveMarketTokens(toks); err != nil {
			return fmt.Errorf("删除市场 Token：%w", err)
		}
	}
	if err := h.saveMarkets(append(ms[:i], ms[i+1:]...)); err != nil {
		if hasToken {
			toks[repo] = token
			if restoreErr := h.saveMarketTokens(toks); restoreErr != nil {
				return errors.Join(err, fmt.Errorf("恢复市场 Token：%w", restoreErr))
			}
		}
		return err
	}
	return nil
}

func marketRepoName(repo string) string {
	if strings.HasSuffix(strings.ToLower(repo), ".git") {
		return repo[:len(repo)-len(".git")]
	}
	return repo
}

func sameMarketRepo(a, b string) bool {
	return strings.EqualFold(canonicalMarketRepo(a), canonicalMarketRepo(b))
}

func indexOfMarket(ms []ExtMarket, repo string) int {
	alias := -1
	for i, m := range ms {
		if strings.EqualFold(m.Repo, repo) {
			return i
		}
		if alias < 0 && sameMarketRepo(m.Repo, repo) {
			alias = i
		}
	}
	return alias
}

// refreshMarkets reads active markets, or just the default on its first visit.
func (h *extHost) refreshMarkets(ctx context.Context, initialOnly bool) ([]ExtMarket, error) {
	h.marketMu.Lock()
	defer h.marketMu.Unlock()
	ms, err := h.readMarkets()
	if err != nil {
		return nil, err
	}
	if initialOnly && !defaultMarketNeedsIndex(ms) {
		return ms, nil
	}
	for i := range ms {
		if ms[i].Disabled || (initialOnly && !sameMarketRepo(ms[i].Repo, defaultMarketRepo)) {
			continue
		}
		h.readIndex(ctx, &ms[i])
	}
	if initialOnly && ctx.Err() != nil {
		return ms, ctx.Err()
	}
	return ms, h.saveMarkets(ms)
}

// readIndex pins the ref to a commit and reads the index there.
func (h *extHost) readIndex(ctx context.Context, m *ExtMarket) {
	m.Checked, m.Error = time.Now(), ""
	toks, err := h.marketTokens()
	if err != nil {
		m.Error = err.Error()
		return
	}
	token := toks[m.Repo]
	repo := marketRepoPath(m.Repo)
	api := marketAPI + "/repos/" + repo
	sha, err := marketGET(ctx, api+"/commits/"+url.PathEscape(refOrHead(m.Ref)), "application/vnd.github.sha", token, marketTarMost)
	if err != nil {
		m.Error = "读不到仓库：" + err.Error()
		return
	}
	commit := strings.TrimSpace(string(sha))
	indexURL := marketRaw + "/" + repo + "/" + url.PathEscape(commit) + "/" + marketIndexFile
	accept := ""
	if token != "" {
		indexURL = api + "/contents/" + marketIndexFile + "?ref=" + url.QueryEscape(commit)
		accept = "application/vnd.github.raw"
	}
	raw, err := marketGET(ctx, indexURL, accept, token, marketTarMost)
	if err != nil {
		m.Error = "读不到 " + marketIndexFile + "：" + err.Error()
		return
	}
	var idx marketIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		m.Error = marketIndexFile + " 不是合法的 JSON"
		return
	}
	var ok []MarketEntry
	for _, e := range idx.Extensions {
		if validEntry(e) {
			ok = append(ok, e)
		}
	}
	sort.Slice(ok, func(i, j int) bool { return ok[i].ID < ok[j].ID })
	m.Name, m.Commit, m.Index = idx.Name, commit, ok
}

func refOrHead(ref string) string {
	if ref == "" {
		return "HEAD"
	}
	return ref
}

func cleanRel(p string) bool {
	c := path.Clean(p)
	return p != "" && c == p && !path.IsAbs(p) && c != "." && !strings.HasPrefix(c, "../")
}

// installFromMarket installs (or updates) one extension of a marketplace at
// the commit its index was read at.
func (h *extHost) installFromMarket(ctx context.Context, repo, id string) (*ExtManifest, error) {
	h.marketMu.Lock()
	ms, err := h.readMarkets()
	if err != nil {
		h.marketMu.Unlock()
		return nil, err
	}
	i := indexOfMarket(ms, repo)
	if i < 0 {
		h.marketMu.Unlock()
		return nil, fmt.Errorf("没有这个市场：%s", repo)
	}
	if ms[i].Disabled {
		h.marketMu.Unlock()
		return nil, fmt.Errorf("市场已停用：%s", repo)
	}
	repo = ms[i].Repo
	h.readIndex(ctx, &ms[i])
	mk := ms[i]
	err = h.saveMarkets(ms)
	h.marketMu.Unlock()
	if err != nil {
		return nil, err
	}
	if mk.Error != "" {
		return nil, fmt.Errorf("%s", mk.Error)
	}
	var e *MarketEntry
	for j := range mk.Index {
		if mk.Index[j].ID == id {
			e = &mk.Index[j]
		}
	}
	if e == nil {
		return nil, fmt.Errorf("%s 里没有 %s", repo, id)
	}
	if b := h.manifest(id); b != nil && b.Market == nil {
		return nil, fmt.Errorf("%s 和自带或本地的扩展同名", id)
	}
	base := filepath.Join(marketPackagesDir(h.home), id)
	if err := os.MkdirAll(base, 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(base, ".install-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := h.fetchEntry(ctx, repo, mk.Commit, e, tmp); err != nil {
		return nil, err
	}
	m, err := readStrictManifest(filepath.Join(tmp, "collie-extension.json"))
	if err != nil {
		return nil, err
	}
	if m.ID != id || m.Version != e.Version {
		return nil, fmt.Errorf("清单是 %s %s，索引写的是 %s %s", m.ID, m.Version, id, e.Version)
	}
	files, err := hashFiles(tmp)
	if err != nil {
		return nil, err
	}
	m.Market = &ExtMarketRef{Repo: repo, Commit: mk.Commit, Path: e.Path, Files: files}
	if e.Package != nil {
		m.Market.Package = e.Package.URL
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	dir := filepath.Join(base, m.Version)
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, dir); err != nil {
		return nil, err
	}
	if err := writePrivate(filepath.Join(dir, ".market.json"), m.Market); err != nil {
		return nil, err
	}
	h.adopt(m)
	return m, nil
}

// adopt puts a newly installed version in the catalog; one that is on
// restarts with it.
func (h *extHost) adopt(m *ExtManifest) {
	h.mu.Lock()
	h.cat[m.ID] = m
	on := h.sets[m.ID].Enabled
	h.mu.Unlock()
	if on {
		if _, err := h.configureWithRestart(m.ID, true, func(*ExtSetting) {}); err != nil {
			log.Printf("ext %s: restart after install: %v", m.ID, err)
		}
	}
}

// uninstall stops it, forgets its settings and the hub's copy; with purge
// its data and sign-in on the computer it ran on go too.
func (h *extHost) uninstall(ctx context.Context, id string, purge bool) error {
	m := h.manifest(id)
	if m == nil || m.Market == nil {
		return fmt.Errorf("%s 不是从市场装的", id)
	}
	set := h.setting(id)
	if _, err := h.configure(id, func(x *ExtSetting) { x.Enabled = false }); err != nil {
		return err
	}
	if purge {
		if err := h.purge(ctx, m, set.Machine); err != nil {
			return fmt.Errorf("删那台电脑上的数据：%v", err)
		}
	}
	h.mu.Lock()
	delete(h.cat, id)
	delete(h.sets, id)
	if id == larkBotID {
		h.larkBotViews = nil
		h.saveLarkBotViewsLocked()
	}
	h.saveSetsLocked()
	h.mu.Unlock()
	return os.RemoveAll(filepath.Join(marketPackagesDir(h.home), id))
}

// purge asks the computer to delete the extension's folder there.
func (h *extHost) purge(ctx context.Context, m *ExtManifest, machine string) error {
	conn, err := h.dial(ctx, machine)
	if err != nil {
		return err
	}
	defer conn.Close()
	hdr, _ := json.Marshal(extStartHeader{ID: m.ID, Manifest: m, Purge: true})
	if _, err := conn.Write(append(hdr, '\n')); err != nil {
		return err
	}
	line, err := readLineConn(conn)
	if err != nil {
		return err
	}
	if line != "purged" {
		return fmt.Errorf("%s", line)
	}
	return nil
}

func readLineConn(r io.Reader) (string, error) {
	var b []byte
	one := make([]byte, 1)
	for len(b) < 4096 {
		if _, err := r.Read(one); err != nil {
			return "", err
		}
		if one[0] == '\n' {
			return string(b), nil
		}
		b = append(b, one[0])
	}
	return "", fmt.Errorf("answer too long")
}

// loadMarketInstalled reads what was installed from marketplaces.
func (h *extHost) loadMarketInstalled() {
	metas, _ := filepath.Glob(filepath.Join(marketPackagesDir(h.home), "*", "*", ".market.json"))
	for _, f := range metas {
		dir := filepath.Dir(f)
		m, err := readStrictManifest(filepath.Join(dir, "collie-extension.json"))
		if err != nil {
			log.Printf("ext: market %s: %v", dir, err)
			continue
		}
		var ref ExtMarketRef
		b, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(b, &ref) != nil {
			continue
		}
		m.Market = &ref
		if m.validate() != nil {
			continue
		}
		h.mu.Lock()
		if old := h.cat[m.ID]; old == nil || (old.Market != nil && versionLess(old.Version, m.Version)) {
			h.cat[m.ID] = m
		}
		h.mu.Unlock()
	}
}

func readStrictManifest(f string) (*ExtManifest, error) {
	b, err := os.ReadFile(f)
	if err != nil {
		return nil, fmt.Errorf("包里没有 collie-extension.json")
	}
	m, err := decodeExtManifest(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if m.Local || m.Market != nil || m.Source != nil || m.Runtime.Builtin != "" {
		return nil, fmt.Errorf("市场里的扩展不能写 local、market、source 或 runtime.builtin")
	}
	if err := m.loadIcon(os.DirFS(filepath.Dir(f))); err != nil {
		return nil, err
	}
	return m, nil
}

// hashFiles: every regular file under dir, relative path → sha256.
func hashFiles(dir string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s 不是普通文件", p)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = sha256Hex(b)
		return nil
	})
	return out, err
}
