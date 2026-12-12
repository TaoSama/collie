package collie

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

func TestCLIReportV2PersistsThenRecovers(t *testing.T) {
	instance, report := uuid.NewString(), newReportID(t)
	var available atomic.Bool
	var mu sync.Mutex
	var reportIDs []string
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		mu.Lock()
		reportIDs = append(reportIDs, body["report_id"])
		mu.Unlock()
		if !available.Load() {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "temporarily unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, reportAck{"ok": true, "instance_id": instance, "report_id": report,
			"request_id": report, "trigger_id": "t1", "entry_id": "e2", "replayed": false})
	}))
	defer hub.Close()
	useCLITestHub(t, hub.URL)
	req := reportRequest{InstanceID: instance, RequestID: report, Worker: "worker-1", Text: "offline then online"}
	if err := cliReportV2(req); err != nil {
		t.Fatalf("save offline report: %v", err)
	}
	store := openTestOutbox(t, collieDir())
	if item, err := store.get(instance, report); err != nil || item.State != reportOutboxPending || item.Attempts != 1 {
		t.Fatalf("saved report: %+v, %v", item, err)
	}

	available.Store(true)
	if err := cliReportV2(req); err != nil {
		t.Fatalf("resend saved report: %v", err)
	}
	if _, err := store.get(instance, report); err == nil {
		t.Fatal("accepted report remains in outbox")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reportIDs) != 2 || reportIDs[0] != report || reportIDs[1] != report {
		t.Fatalf("request IDs %v", reportIDs)
	}
}

func TestCLIReportV2LostReplyCommitsOneEntry(t *testing.T) {
	sp, instance := newV2ReportFixture(t)
	sp.s.token = "test-token"
	report := newReportID(t)
	var mu sync.Mutex
	var reportIDs []string
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		var body map[string]string
		if err := json.Unmarshal(payload, &body); err != nil {
			t.Error(err)
		}
		r.Body = io.NopCloser(bytes.NewReader(payload))
		mu.Lock()
		reportIDs = append(reportIDs, body["report_id"])
		attempt := len(reportIDs)
		mu.Unlock()
		if attempt == 1 {
			// Commit through the real handler and real SQLite, then lose the reply.
			sp.s.superReportV2(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		}
		sp.s.superReportV2(w, r)
	}))
	defer hub.Close()
	useCLITestHub(t, hub.URL)
	t.Setenv(workerInstanceEnv, instance)

	if err := cliReport([]string{"--worker", "worker-1", "--request-id", report, "committed once"}); err != nil {
		t.Fatal(err)
	}
	if triggers, entries, receipts := reportCounts(t, sp.db); triggers != 1 || entries != 1 || receipts != 1 {
		t.Fatalf("after lost reply: triggers=%d entries=%d receipts=%d", triggers, entries, receipts)
	}
	if got := sp.st.Workers["worker-1"].LastReport; got != "committed once" {
		t.Fatalf("last report %q", got)
	}
	if source := sp.st.Entries[0].ReportSource; source == nil || source.Title != "Fix pagination regression" {
		t.Fatalf("missing source snapshot: %+v", source)
	}
	store := openTestOutbox(t, collieDir())
	var queued int
	if err := store.db.QueryRow(`SELECT count(*) FROM report_outbox`).Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("outbox rows=%d, %v", queued, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reportIDs) != 2 || reportIDs[0] != report || reportIDs[1] != report {
		t.Fatalf("request IDs %v", reportIDs)
	}
}
