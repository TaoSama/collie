package collie

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

const githubDeliveryMax = 2 << 20

var (
	githubDeliveryID = regexp.MustCompile(`^[A-Za-z0-9-]{1,80}$`)
	githubBotLogin   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}\[bot\]$`)
)

type githubHookItem struct {
	Number int
	Title  string
	Body   string
}

type githubHookPayload struct {
	Action     string
	Repository struct {
		FullName string `json:"full_name"`
	}
	Issue             githubHookItem
	PullRequest       githubHookItem `json:"pull_request"`
	Sender            struct{ Login string }
	RequestedReviewer struct{ Login string } `json:"requested_reviewer"`
	RequestedTeam     struct{ ID int64 }     `json:"requested_team"`
}

func (s *Server) managedGitHubWebhook(w http.ResponseWriter, r *http.Request) {
	if s.ext == nil || s.token == "" || r.PathValue("instance") != s.managedWebhookInstance() {
		http.NotFound(w, r)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, githubDeliveryMax))
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "could not read webhook payload"})
		return
	}
	if !validGitHubSignature(s.managedWebhookSecret(), r.Header.Get("X-Hub-Signature-256"), raw) {
		writeJSON(w, 401, map[string]string{"error": "invalid webhook signature"})
		return
	}
	var payload githubHookPayload
	if json.Unmarshal(raw, &payload) != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid GitHub payload"})
		return
	}
	kind := r.Header.Get("X-GitHub-Event")
	if kind == "ping" {
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	item, label, err := s.ext.selectGitHubWebhook(kind, payload)
	if err != nil {
		writeJSON(w, 503, map[string]string{"error": "GitHub review identity is unavailable"})
		return
	}
	if label == "" {
		writeJSON(w, 202, map[string]any{"ok": true, "ignored": "event not selected"})
		return
	}
	id := r.Header.Get("X-GitHub-Delivery")
	ref := fmt.Sprintf("%s#%d", payload.Repository.FullName, item.Number)
	if !githubDeliveryID.MatchString(id) || !githubThreadItem.MatchString(ref) || !githubAccountName.MatchString(payload.Sender.Login) &&
		!githubBotLogin.MatchString(payload.Sender.Login) {
		writeJSON(w, 400, map[string]string{"error": "invalid GitHub delivery or item"})
		return
	}
	owner, repo, _ := strings.Cut(payload.Repository.FullName, "/")
	path := "issues"
	if kind == "pull_request" {
		path = "pull"
	}
	link := fmt.Sprintf("https://github.com/%s/%s/%s/%d", url.PathEscape(owner), url.PathEscape(repo), path, item.Number)
	text := fmt.Sprintf("GitHub %s %s\n标题：%q\n操作人：@%s\n链接：%s", label, ref, clip(item.Title, 300), payload.Sender.Login, link)
	if body := strings.TrimSpace(item.Body); body != "" {
		text += "\n\n" + clip(body, 2500)
	}
	s.acceptWebhook(w, managedGitHubID, "github:"+ref, payload.Sender.Login, text, id)
}

func validGitHubSignature(secret, header string, raw []byte) bool {
	value, ok := strings.CutPrefix(header, "sha256=")
	if !ok || len(value) != sha256.Size*2 {
		return false
	}
	sig, err := hex.DecodeString(value)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(raw)
	return hmac.Equal(mac.Sum(nil), sig)
}

func (h *extHost) selectGitHubWebhook(kind string, event githubHookPayload) (githubHookItem, string, error) {
	h.mu.Lock()
	manifest := h.cat[managedGitHubID]
	setting := h.sets[managedGitHubID]
	h.mu.Unlock()
	if manifest == nil || !manifest.hasManagedWebhook() || !setting.Enabled {
		return githubHookItem{}, "", nil
	}
	config := manifest.configWithDefaults(setting.Config)
	repos, _ := config["repos"].(string)
	if !slices.ContainsFunc(strings.FieldsFunc(repos, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }),
		func(repo string) bool { return strings.EqualFold(repo, event.Repository.FullName) }) {
		return githubHookItem{}, "", nil
	}
	review, _ := config["review"].(bool)
	issues, _ := config["new_issues"].(bool)
	switch {
	case issues && kind == "issues" && event.Action == "opened":
		return event.Issue, "新建 Issue", nil
	case review && kind == "pull_request" && event.Action == "review_requested":
		var who managedWebhookIdentity
		raw, err := h.store.readKV(managedIdentityKey)
		if err != nil || json.Unmarshal([]byte(raw), &who) != nil || time.Since(who.VerifiedAt) > managedIdentityMaxAge {
			return githubHookItem{}, "", fmt.Errorf("GitHub webhook account is missing or stale")
		}
		if strings.EqualFold(who.Login, event.RequestedReviewer.Login) || slices.Contains(who.TeamIDs, event.RequestedTeam.ID) {
			return event.PullRequest, "请求评审 PR", nil
		}
	}
	return githubHookItem{}, "", nil
}
