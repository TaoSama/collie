package collie

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
