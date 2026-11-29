package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"time"
)

const (
	diagnosticsPath       = "/api/diagnostics"
	nodeDiagnosticsPath   = "/api/node/diagnostics"
	nodeDiagnosticsHeader = "X-Collie-Diagnostics"
	diagnosticsKey        = "diagnostics:"
)

type diagnosticReport struct {
	At     time.Time         `json:"at"`
	MS     int64             `json:"ms"`
	Checks []diagnosticCheck `json:"checks"`
}

func diagnosticError(w http.ResponseWriter, status int, message, code string) {
	writeJSON(w, status, map[string]string{"error": message, "code": code})
}

func diagnosticFrames(w http.ResponseWriter) (func(any) error, error) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	flush := http.NewResponseController(w).Flush
	if err := flush(); err != nil {
		return nil, err
	}
	enc := json.NewEncoder(w)
	return func(frame any) error {
		if err := enc.Encode(frame); err != nil {
			return err
		}
		return flush()
	}, nil
}

func (s *Server) diagnosticsDevice(r *http.Request) (Device, bool) {
	id := r.URL.Query().Get("machine")
	if id == "" {
		return Device{}, true
	}
	for _, d := range s.auths.list() {
		if d.ID == id && d.Kind == "machine" {
			return d, true
		}
	}
	return Device{}, false
}

func diagnosticReportKey(d Device) string {
	if d.ID == "" {
		return diagnosticsKey
	}
	// A removed device's name and ID can be reused by a different pairing.
	return diagnosticsKey + d.ID + ":" + d.CreatedAt.UTC().Format(time.RFC3339Nano)
}

func (s *Server) getDiagnostics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	device, ok := s.diagnosticsDevice(r)
	if !ok {
		diagnosticError(w, 404, "找不到这台电脑", "unknown_machine")
		return
	}
	var raw []byte
	err := s.auths.db.QueryRowContext(r.Context(), "SELECT v FROM kv WHERE k=?", diagnosticReportKey(device)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, 200, nil)
		return
	}
	var report diagnosticReport
	if err == nil {
		err = json.Unmarshal(raw, &report)
	}
	if err != nil {
		log.Printf("diagnostics: read report: %v", err)
		diagnosticError(w, 500, "读不到上次自检结果", "")
		return
	}
	writeJSON(w, 200, report)
}

func (s *Server) runDiagnostics(w http.ResponseWriter, r *http.Request) {
	device, ok := s.diagnosticsDevice(r)
	if !ok {
		diagnosticError(w, 404, "找不到这台电脑", "unknown_machine")
		return
	}
	id := device.ID
	machine, err := s.herdr.machine(id)
	if err != nil {
		diagnosticError(w, 409, "电脑离线，现在测不了", "offline")
		return
	}
	if _, running := s.diagnosticRuns.LoadOrStore(id, true); running {
		diagnosticError(w, 409, "这台电脑正在自检", "running")
		return
	}
	defer s.diagnosticRuns.Delete(id)

	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), diagnosticLimit)
	defer cancel()
	heartbeat := diagnosticCheck{ID: "heartbeat", State: "ok", Value: "本机",
		Evidence: [][2]string{{"方式", "Hub 在这台电脑上运行"}}}
	var remote *json.Decoder
	have := version
	if id != "" {
		have = machine.Version
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://node"+nodeDiagnosticsPath, nil)
		if err != nil {
			diagnosticError(w, 500, "无法发起节点自检", "")
			return
		}
		resp, err := machine.client.Do(req)
		if err != nil {
			diagnosticError(w, 502, "节点没有回应自检请求", "")
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			diagnosticError(w, 409, "这台电脑的 Collie 还不会自检", "old_node")
			return
		}
		if resp.StatusCode != http.StatusOK {
			diagnosticError(w, 502, "节点无法开始自检", "")
			return
		}
		heartbeat.Value = fmt.Sprintf("%d ms", time.Since(start).Milliseconds())
		heartbeat.Evidence = [][2]string{{"方式", "Collie 隧道往返"}, {"最近一次", time.Now().Format(time.RFC3339)}}
		remote = json.NewDecoder(resp.Body)
	}

	send, err := diagnosticFrames(w)
	if err != nil {
		log.Printf("diagnostics: start report: %v", err)
		return
	}
	report := diagnosticReport{At: start}
	progress := func(check diagnosticCheck) bool {
		report.Checks = append(report.Checks, check)
		return send(map[string]any{"progress": check}) == nil
	}
	fail := func(message string) {
		if err := send(map[string]string{"error": message}); err != nil && r.Context().Err() == nil {
			log.Printf("diagnostics: send error: %v", err)
		}
	}
	if !progress(heartbeat) || !progress(diagnosticVersion(have, latestVersion(false))) {
		return
	}
	if remote == nil {
		for check := range s.collectDiagnostics(ctx) {
			if !progress(check) {
				return
			}
		}
		if r.Context().Err() != nil && len(report.Checks) < len(diagnosticProbeIDs)+2 {
			return
		}
	} else {
		seen := make(map[string]bool)
		for {
			var check diagnosticCheck
			err := remote.Decode(&check)
			if err != nil {
				if r.Context().Err() != nil {
					if len(seen) < len(diagnosticProbeIDs) {
						return // The user stopped an unfinished run.
					}
				} else if !errors.Is(err, io.EOF) && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
					fail("节点自检中断，请重试")
					return
				}
				break
			}
			if !slices.Contains(diagnosticProbeIDs, check.ID) || seen[check.ID] {
				continue
			}
			seen[check.ID] = true
			if !progress(check) {
				return
			}
		}
		for _, check := range missingDiagnosticChecks(seen, errors.Is(ctx.Err(), context.DeadlineExceeded)) {
			if !progress(check) {
				return
			}
		}
	}
	report.MS = time.Since(start).Milliseconds()
	// A finished report should survive a browser closing before it reads it.
	saveCtx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
	defer stop()
	if err := s.saveDiagnosticReport(saveCtx, device, report); err != nil {
		log.Printf("diagnostics: save report: %v", err)
		fail("自检结果保存失败")
		return
	}
	if err := send(report); err != nil && r.Context().Err() == nil {
		log.Printf("diagnostics: send report: %v", err)
	}
}

func (s *Server) saveDiagnosticReport(ctx context.Context, device Device, report diagnosticReport) error {
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	a := s.auths
	if device.ID != "" && !a.has(device.Hash) {
		return errors.New("diagnostic device removed")
	}
	key := diagnosticReportKey(device)
	_, err = a.db.ExecContext(ctx, `INSERT INTO kv(k,v) VALUES(?,?)
		ON CONFLICT(k) DO UPDATE SET v=excluded.v`, key, string(raw))
	if err == nil && device.ID != "" && !a.has(device.Hash) {
		// Removal can race the unlocked write. This key belongs to that pairing.
		_, err = a.db.ExecContext(ctx, "DELETE FROM kv WHERE k=?", key)
	}
	return err
}

func (s *Server) nodeDiagnostics(w http.ResponseWriter, r *http.Request) {
	send, err := diagnosticFrames(w)
	if err != nil {
		log.Printf("diagnostics: start node checks: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), nodeDiagnosticLimit)
	defer cancel()
	for check := range s.collectDiagnostics(ctx) {
		if err := send(check); err != nil {
			if ctx.Err() == nil {
				log.Printf("diagnostics: send node check: %v", err)
			}
			return
		}
	}
}
