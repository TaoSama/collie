package collie

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/TaoSama/collie/internal/extproto"
)

const (
	managedGitHubID       = "github"
	managedGitHubPath     = "/hooks/managed/github/"
	managedIdentityKey    = "github_webhook_identity"
	managedIdentityMaxAge = 15 * time.Minute
)

var (
	githubAccountName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	errWebhookCleanup = errors.New("GitHub Webhook 清理失败")
)

type managedWebhookIdentity struct {
	extproto.WebhookIdentity
	VerifiedAt time.Time `json:"verified_at"`
}

func (m *ExtManifest) hasManagedWebhook() bool {
	return m.ID == managedGitHubID && m.has(extproto.CapManagedWebhook)
}

func (r *extRun) cleanupWebhook() error {
	if r == nil {
		return fmt.Errorf("%w：扩展尚未运行，请稍后重试", errWebhookCleanup)
	}
	ctx, cancel := context.WithTimeout(context.Background(), extCallWait)
	defer cancel()
	if err := r.call(ctx, extproto.MWebhookCleanup, r.contribution(), nil); err != nil {
		return fmt.Errorf("%w：%v", errWebhookCleanup, err)
	}
	return nil
}

func (s *Server) managedWebhookDigest(label string) []byte {
	mac := hmac.New(sha256.New, []byte(s.token))
	mac.Write([]byte("collie-managed-webhook/github/" + label))
	return mac.Sum(nil)
}

func (s *Server) managedWebhookInstance() string {
	return hex.EncodeToString(s.managedWebhookDigest("instance")[:12])
}

func (s *Server) managedWebhookSecret() string {
	return hex.EncodeToString(s.managedWebhookDigest("secret"))
}

func (s *Server) githubWebhookEndpoint() (extproto.WebhookEndpoint, error) {
	for _, raw := range s.publicURLs {
		base, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil ||
			base.RawQuery != "" || base.ForceQuery || base.Fragment != "" || strings.Trim(base.Path, "/") != "" {
			continue
		}
		host := strings.ToLower(strings.TrimSuffix(base.Hostname(), "."))
		if ip := net.ParseIP(host); ip != nil {
			if !ip.IsGlobalUnicast() || ip.IsPrivate() {
				continue
			}
		} else if !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") {
			continue
		}
		base.Path = managedGitHubPath + s.managedWebhookInstance()
		base.RawPath = ""
		return extproto.WebhookEndpoint{URL: base.String(), Secret: s.managedWebhookSecret()}, nil
	}
	return extproto.WebhookEndpoint{}, extproto.Errorf(extproto.ErrNotReady, "请用 --url 为 Collie Hub 配置公网 HTTPS 地址")
}

func (r *extRun) webhookEndpoint(params json.RawMessage) (any, error) {
	h := r.h
	if !r.man.hasManagedWebhook() || r.set.Machine != "" || h.s.token == "" {
		return nil, extproto.Errorf(extproto.ErrUnknownMethod, "managed webhook is unavailable to this extension")
	}
	var identity extproto.WebhookIdentity
	if len(params) > 64<<10 || json.Unmarshal(params, &identity) != nil || !githubAccountName.MatchString(identity.Login) ||
		len(identity.TeamIDs) > 4000 || slices.ContainsFunc(identity.TeamIDs, func(id int64) bool { return id <= 0 }) {
		return nil, extproto.Errorf(extproto.ErrInvalidParams, "invalid GitHub account or team IDs")
	}
	endpoint, err := h.s.githubWebhookEndpoint()
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(managedWebhookIdentity{WebhookIdentity: identity, VerifiedAt: time.Now()})
	if err != nil {
		return nil, extproto.Errorf(extproto.ErrInternal, "could not encode GitHub account")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.runs[r.man.ID] != r || !h.sets[r.man.ID].Enabled {
		return nil, extproto.Errorf(extproto.ErrHubUnavailable, "extension connection is no longer active")
	}
	if err := h.store.writeKV(managedIdentityKey, string(raw)); err != nil {
		return nil, extproto.Errorf(extproto.ErrInternal, "could not save GitHub account")
	}
	return endpoint, nil
}
