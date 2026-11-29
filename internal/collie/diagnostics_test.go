package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDiagnosticProxyRedaction(t *testing.T) {
	raw, err := url.Parse("https://user:secret@[::1]/private?token=secret#fragment")
	if err != nil {
		t.Fatal(err)
	}
	proxy := diagnosticProxyRoute(raw)
	if got, want := proxy.String(), "https://[::1]:443"; got != want {
		t.Fatalf("proxy = %q, want %q", got, want)
	}
	req, err := http.NewRequest(http.MethodHead, "https://example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	state, _, result, _ := probeDiagnosticHTTP(req, proxy, true, time.Second)
	if state != "warn" || strings.Contains(result, "secret") {
		t.Fatalf("authenticated proxy state = %q, result = %q", state, result)
	}
}

func TestDiagnosticHTTPResponses(t *testing.T) {
	handler := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/unauthorized":
			w.WriteHeader(http.StatusUnauthorized)
		case "/unavailable":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/slow":
			<-r.Context().Done()
		default:
			http.Error(w, "sensitive upstream text", http.StatusProxyAuthRequired)
		}
	}))
	defer handler.Close()
	for _, tc := range []struct{ name, wantState, wantEvidence string }{
		{"unauthorized", "ok", "HTTP 401"},
		{"unavailable", "bad", "HTTP 503"},
		{"slow", "bad", "超时"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodHead, handler.URL+"/"+tc.name, nil)
			if err != nil {
				t.Fatal(err)
			}
			state, _, result, _ := probeDiagnosticHTTP(req, nil, false, 80*time.Millisecond)
			if state != tc.wantState || !strings.Contains(result, tc.wantEvidence) {
				t.Fatalf("state = %s, evidence = %s", state, result)
			}
		})
	}

	proxy, err := url.Parse(handler.URL)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodHead, "https://example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	state, _, result, cause := probeDiagnosticHTTP(req, proxy, false, time.Second)
	if state != "warn" || cause != "" || !strings.Contains(result, "HTTP 407") || strings.Contains(result, "sensitive") {
		t.Fatalf("proxy state = %s, evidence = %s, cause = %s", state, result, cause)
	}
}

func TestDiagnosticsKeepsLastCompleteReportWhenNodeGoesOffline(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{auths: newAuth(db, "test"), herdr: newHerdr("", "hub", t.TempDir())}
	id := "test-node"
	s.auths.devices[id] = &Device{ID: id, Kind: "machine", Hash: id, CreatedAt: time.Now()}
	path := diagnosticsPath + "?machine=" + id

	get := func() *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		s.getDiagnostics(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	if w := get(); w.Code != 200 || strings.TrimSpace(w.Body.String()) != "null" {
		t.Fatalf("initial report: %d %s", w.Code, w.Body)
	}

	var complete atomic.Bool
	complete.Store(true)
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != nodeDiagnosticsPath {
			http.NotFound(w, r)
			return
		}
		send, err := diagnosticFrames(w)
		if err != nil {
			t.Error(err)
			return
		}
		if !complete.Load() {
			return
		}
		for i := range diagnosticProbeCount {
			if err := send(diagnosticCheck{ID: string(rune('a' + i)), State: "ok"}); err != nil {
				t.Error(err)
				return
			}
		}
	}))
	defer node.Close()
	client := &http.Client{Transport: diagnosticTestTransport(func(r *http.Request) (*http.Response, error) {
		r.URL.Host = strings.TrimPrefix(node.URL, "http://")
		return node.Client().Transport.RoundTrip(r)
	})}
	m := &Machine{ID: id, Version: "v0.2.41", Online: true, client: client}
	s.herdr.attach(m)
	post := func(ctx context.Context) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		s.runDiagnostics(w, httptest.NewRequest(http.MethodPost, path, nil).WithContext(ctx))
		return w
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := httptest.NewRecorder()
	writer := cancelDiagnosticWriter{w, cancel, []byte(`"id":"` + string(rune('a'+diagnosticProbeCount-1)) + `"`)}
	s.runDiagnostics(writer, httptest.NewRequest(http.MethodPost, path, nil).WithContext(ctx))
	if w.Code != 200 {
		t.Fatalf("run report: %d %s", w.Code, w.Body)
	}
	dec := json.NewDecoder(w.Body)
	for i := range diagnosticProbeCount + 2 {
		var f struct{ Progress *diagnosticCheck }
		if err := dec.Decode(&f); err != nil || f.Progress == nil {
			t.Fatalf("progress %d: %+v, %v", i, f.Progress, err)
		}
	}
	var finished diagnosticReport
	if err := dec.Decode(&finished); err != nil || len(finished.Checks) != diagnosticProbeCount+2 {
		t.Fatalf("complete report: %+v, %v", finished, err)
	}

	complete.Store(false)
	w = post(context.Background())
	if !strings.Contains(w.Body.String(), "自检没有测完") {
		t.Fatalf("interrupted report: %s", w.Body)
	}
	s.herdr.detach(id, m)
	if w = post(context.Background()); w.Code != 409 || !strings.Contains(w.Body.String(), "offline") {
		t.Fatalf("offline run: %d %s", w.Code, w.Body)
	}
	w = get()
	var cached diagnosticReport
	if err := json.NewDecoder(w.Body).Decode(&cached); err != nil || !reflect.DeepEqual(cached, finished) {
		t.Fatalf("offline report: %+v, %v", cached, err)
	}
	removed := s.auths.remove(id)
	newPair := &Device{ID: id, Kind: "machine", Hash: "new-pair", CreatedAt: removed.CreatedAt.Add(time.Second)}
	s.auths.devices[newPair.Hash] = newPair
	if err := s.saveDiagnosticReport(context.Background(), *removed, finished); err == nil {
		t.Fatal("removed pairing could still write a report")
	}
	if w = get(); w.Code != 200 || strings.TrimSpace(w.Body.String()) != "null" {
		t.Fatalf("new pairing inherited old report: %d %s", w.Code, w.Body)
	}

}

// Cancel the browser request as soon as the last progress frame is sent.
type cancelDiagnosticWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
	last   []byte
}

func (w cancelDiagnosticWriter) Write(b []byte) (int, error) {
	if bytes.Contains(b, w.last) {
		w.cancel()
	}
	return w.ResponseRecorder.Write(b)
}

type diagnosticTestTransport func(*http.Request) (*http.Response, error)

func (f diagnosticTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDiagnosticVersionAndResource(t *testing.T) {
	if check := diagnosticVersion("v2026.1129.1", "v2026.1130.1"); check.State != "warn" {
		t.Fatalf("outdated release: %+v", check)
	}
	for _, tc := range []struct {
		used, total uint64
		state       string
	}{{79, 100, "ok"}, {80, 100, "warn"}, {90, 100, "bad"}, {0, 0, "warn"}} {
		check := diagnosticResource("disk", tc.used, tc.total, nil)
		if check.State != tc.state || (tc.total > 0 && (check.Free == nil || *check.Free != tc.total-tc.used)) {
			t.Errorf("diagnosticResource(%d, %d) = %+v", tc.used, tc.total, check)
		}
	}
}

func TestDiagnosticCLILookupFailureIsNotReportedAsMissing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	check := diagnosticCLI(ctx, t.TempDir(), "collie-diagnostic-cli-fixture")
	if check.State != "warn" {
		t.Fatalf("unavailable login shell: %+v", check)
	}
}
