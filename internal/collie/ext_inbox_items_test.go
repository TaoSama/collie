package collie

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/TaoSama/collie/internal/extproto"
)

func TestInboxItemsChannelRequiresInstalledExtension(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	h.mu.Lock()
	h.cat["github"] = &ExtManifest{ID: "github", Name: "GitHub"}
	h.cat["github"].Contributes.Connector.Capabilities = []string{capStatus, capInboxItems}
	h.sets["github"] = ExtSetting{ID: "github", Machine: "node"}
	h.mu.Unlock()

	channels := h.inboxItemChannels(t.Context())
	if len(channels) != 1 || channels["github"].Label != "GitHub" || channels["github"].On {
		t.Fatalf("unexpected installed channels: %+v", channels)
	}
	if h.setting("github").Machine != "" {
		t.Fatal("inbox item extensions must run on hub")
	}

	call := func(id, operation string) int {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{}"))
		req.SetPathValue("ext", id)
		req.SetPathValue("op", operation)
		rec := httptest.NewRecorder()
		sp.s.inboxItemChannel(rec, req)
		return rec.Code
	}
	if got := call("github", "sync"); got != http.StatusNotFound {
		t.Fatalf("disabled extension: got %d", got)
	}
	h.mu.Lock()
	h.sets["github"] = ExtSetting{ID: "github", Enabled: true, NoWrites: true}
	h.mu.Unlock()
	if got := call("github", "comment"); got != http.StatusForbidden {
		t.Fatalf("writes disabled: got %d", got)
	}
	if got := call("github", "initialize"); got != http.StatusNotFound {
		t.Fatalf("unexpected operation reached extension: got %d", got)
	}
	if got := call("fake", "detail"); got != http.StatusNotFound {
		t.Fatalf("non-inbox extension: got %d", got)
	}
}

func TestInboxCommentUncertain(t *testing.T) {
	for _, code := range []string{extproto.ErrTimeout, extproto.ErrClosed, extproto.ErrUncertain} {
		if !inboxCommentUncertain(extproto.Errorf(code, "test")) {
			t.Errorf("%s should require checking GitHub", code)
		}
	}
	for _, code := range []string{extproto.ErrHubUnavailable, extproto.ErrInvalidParams, extproto.ErrInternal} {
		if inboxCommentUncertain(extproto.Errorf(code, "test")) {
			t.Errorf("%s should retain the actual error", code)
		}
	}
}

func TestGitHubInboxPatchPreservesExtensionSettings(t *testing.T) {
	sp, h, _ := newExtTestHub(t)
	m := fakeManifest(managedGitHubID, "actions")
	m.Configuration.Properties["new_issues"] = ExtConfigProp{Type: "boolean", Default: false}
	m.Configuration.Properties["assign"] = ExtConfigProp{Type: "boolean", Default: true}
	m.Contributes.Connector.Capabilities = append(m.Contributes.Connector.Capabilities, extproto.CapManagedWebhook)
	h.cat[m.ID] = m
	config := map[string]any{"mode": "custom", "new_issues": true, "assign": true}
	h.sets[m.ID] = ExtSetting{ID: m.ID, Enabled: true, Config: config}
	req := httptest.NewRequest(http.MethodPost, "/api/ext/github", strings.NewReader(`{"config":{"assign":false},"merge_config":true}`))
	req.SetPathValue("id", m.ID)
	w := httptest.NewRecorder()
	sp.s.extConfigure(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("save config: %d %s", w.Code, w.Body.String())
	}
	set := h.setting(m.ID)
	if !set.Enabled || set.Config["mode"] != "custom" || set.Config["new_issues"] != true || set.Config["assign"] != false || h.githubWebhook.Revoked {
		t.Fatalf("configuration patch replaced existing settings: %+v", set)
	}
	if config["assign"] != true {
		t.Fatal("configuration patch mutated the previous settings")
	}
}
