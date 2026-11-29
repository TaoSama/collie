package collie

import (
	"log"
	"net/http"
	"path/filepath"
	"strings"
)

// marketView is a marketplace with what is installed from it.
type marketView struct {
	ExtMarket
	HasToken  bool              `json:"has_token"`
	Installed map[string]string `json:"installed"` // id → installed version
}

func (s *Server) marketViews(ms []ExtMarket) []marketView {
	toks, err := s.ext.marketTokens()
	if err != nil {
		log.Printf("ext: %v", err)
	}
	out := []marketView{}
	for _, m := range ms {
		v := marketView{ExtMarket: m, HasToken: toks[m.Repo] != "", Installed: map[string]string{}}
		for _, e := range m.Index {
			if x := s.ext.manifest(e.ID); x != nil && x.Market != nil && sameMarketRepo(x.Market.Repo, m.Repo) {
				v.Installed[e.ID] = x.Version
			}
		}
		out = append(out, v)
	}
	return out
}

func (s *Server) extMarkets(w http.ResponseWriter, r *http.Request) {
	ms, err := s.ext.readMarkets()
	fresh := r.URL.Query().Has("fresh")
	if err == nil && (fresh || defaultMarketNeedsIndex(ms)) {
		ms, err = s.ext.refreshMarkets(r.Context(), !fresh)
	}
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"markets": s.marketViews(ms)})
}

func (s *Server) extAddMarket(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Repo  string `json:"repo"`
		Ref   string `json:"ref"`
		Token string `json:"token"` // kept on the hub only, never sent back
	}
	if !decode(w, r, &body) {
		return
	}
	if _, err := s.ext.addMarket(r.Context(), strings.TrimSpace(body.Repo), strings.TrimSpace(body.Ref), strings.TrimSpace(body.Token)); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error(), "markets": s.marketViews(s.ext.markets())})
		return
	}
	writeJSON(w, 200, map[string]any{"markets": s.marketViews(s.ext.markets())})
}

func (s *Server) extRemoveMarket(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Repo string `json:"repo"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.ext.removeMarket(body.Repo); err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"markets": s.marketViews(s.ext.markets())})
}

func (s *Server) extMarketState(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Repo     string `json:"repo"`
		Disabled *bool  `json:"disabled"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Disabled == nil {
		writeJSON(w, 400, map[string]any{"error": "请选择启用或停用"})
		return
	}
	if err := s.ext.setMarketDisabled(r.Context(), body.Repo, *body.Disabled); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"markets": s.marketViews(s.ext.markets())})
}

func (s *Server) extInstall(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Repo string `json:"repo"`
		ID   string `json:"id"`
	}
	if !decode(w, r, &body) {
		return
	}
	m, err := s.ext.installFromMarket(r.Context(), body.Repo, body.ID)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"view": s.ext.view(m.ID)})
}

func (s *Server) extUninstall(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Purge bool `json:"purge"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := s.ext.uninstall(r.Context(), r.PathValue("id"), body.Purge); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "webhook_cleanup": s.ext.gitHubWebhookFailures(r.PathValue("id"))})
}

// extPackageFile serves one file of a marketplace package from the hub's
// copy, only files the package lists.
func (s *Server) extPackageFile(w http.ResponseWriter, r *http.Request) {
	m := s.ext.manifest(r.PathValue("id"))
	rel := r.PathValue("path")
	if m == nil || m.Market == nil || m.Version != r.PathValue("version") || m.Market.Files[rel] == "" {
		writeJSON(w, 404, map[string]any{"error": "no such package file"})
		return
	}
	http.ServeFile(w, r, filepath.Join(marketPackagesDir(s.ext.home), m.ID, m.Version, filepath.FromSlash(rel)))
}
