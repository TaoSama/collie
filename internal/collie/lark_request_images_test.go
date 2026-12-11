package collie

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TaoSama/collie/internal/extproto"
)

func TestLarkRequestImagesReachTheDeliveryMachine(t *testing.T) {
	sp, host, _ := newExtTestHub(t)
	t.Setenv("COLLIE_HOME", t.TempDir())
	man := fakeManifest(larkxID, "receive")
	man.Defaults.Conversations = ""
	run := &extRun{h: host, man: man}
	owner := true
	image := []byte("\x89PNG\r\n\x1a\n")
	msg := extproto.Message{
		ID: "93", ChatID: "31", ChatKind: chatGroup, Owner: &owner,
		Text: "/ai 查看截图 " + strings.Repeat("长", deliveryTextLimit),
		Images: []extproto.Blob{
			{Mime: "application/octet-stream", Data: base64.StdEncoding.EncodeToString(image)},
		},
	}
	if err := host.received(t.Context(), run, msg); err != nil {
		t.Fatal(err)
	}
	triggers := extTriggers(sp, larkSource)
	if len(triggers) != 1 {
		t.Fatalf("got %d requests, want one", len(triggers))
	}
	stored, err := triggerByID(sp.db, triggers[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored == nil || len(stored.LarkImages) != 1 {
		t.Fatal("image reference did not survive storage")
	}
	hubPath := stored.LarkImages[0]
	if filepath.Ext(hubPath) != ".png" {
		t.Fatalf("got image path %q without PNG extension", hubPath)
	}

	t.Setenv("COLLIE_HOME", t.TempDir())
	node := &Server{}
	up := httptest.NewServer(http.HandlerFunc(node.upload))
	defer up.Close()
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, up.Listener.Addr().String())
		},
	}
	defer transport.CloseIdleConnections()
	sp.s.herdr.attach(&Machine{ID: "request-node", Online: true, client: &http.Client{Transport: transport}})
	paths, unavailable := sp.larkRequestImages(t.Context(), "request-node", []string{hubPath, hubPath + ".missing"})
	if len(paths) != 1 || paths[0] == hubPath || !unavailable {
		t.Fatalf("got paths %q and unavailable %v", paths, unavailable)
	}
	if got, err := os.ReadFile(paths[0]); err != nil || string(got) != string(image) {
		t.Fatalf("node did not receive the original image bytes: %q, %v", got, err)
	}

	prompt := sp.deliveryPrompt("worker", "collie", []*Trigger{stored}, larkDelivery{
		actor: larkOwner, mode: larkOwner, imagePaths: paths, imagesUnavailable: unavailable,
	}, false, 700)
	for _, want := range []string{"[spilled;", "图片附件：" + paths[0], "部分飞书图片未能复制", "lark-cli im +messages-mget --download-resources"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("owner prompt is missing %q", want)
		}
	}
	restricted := sp.deliveryPrompt("worker", "collie", []*Trigger{stored}, larkDelivery{
		actor: larkMember, mode: larkRestricted, imagePaths: paths,
	}, false, 700)
	if strings.Contains(restricted, "lark-cli") || !strings.Contains(restricted, "图片附件："+paths[0]) {
		t.Fatal("restricted prompt must only offer the provided image")
	}
}

func TestLarkRequestImageUploadRejectsMissingPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := json.NewEncoder(w).Encode(map[string]string{"path": "relative.png"}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "screenshot.png")
	if err := os.WriteFile(path, []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}
	tunnel := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}}
	defer tunnel.CloseIdleConnections()
	if _, err := copyLarkRequestImage(t.Context(), &http.Client{Transport: tunnel}, path); err == nil {
		t.Fatal("accepted a relative node upload path")
	}
}
