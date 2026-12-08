package collie

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/TaoSama/collie/internal/apns"
)

// apnsTestMaxDelay caps optional delay_sec on POST /api/push/apns/test.
var apnsTestMaxDelay = 10 * time.Second

func (s *Server) apnsRoutes(mux *http.ServeMux) {
	api := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.auth(h)) }
	api("GET /api/push/apns", s.apnsStatus)
	api("POST /api/push/apns/register", s.apnsRegister)
	api("POST /api/push/apns/heartbeat", s.apnsHeartbeat)
	api("POST /api/push/apns/unregister", s.apnsUnregister)
	api("POST /api/push/apns/test", s.apnsTest)
}

func (s *Server) apnsRegID(r *http.Request, fallbackToken string) (id, device string) {
	device = s.pushDevice(r)
	if device != "" {
		return device, device
	}
	if fallbackToken != "" {
		return "master:" + fallbackToken, ""
	}
	return "", ""
}

func (s *Server) apnsStatus(w http.ResponseWriter, r *http.Request) {
	ap := s.sup.apns
	if ap == nil {
		writeJSON(w, 200, map[string]any{"configured": false, "mode": apnsModeDisabled, "registered": false})
		return
	}
	id, _ := s.apnsRegID(r, strings.ToLower(strings.TrimSpace(r.URL.Query().Get("device_token"))))
	reg := ap.get(id)
	out := map[string]any{
		"configured": ap.enabled(),
		"mode":       ap.mode,
		"registered": reg != nil && reg.hasAnyToken(),
	}
	if ap.mode == apnsModeRelay {
		out["relay_url"] = ap.relayURL
	}
	if reg != nil {
		out["has_device_token"] = reg.DeviceToken != ""
		out["has_push_to_start_token"] = reg.ActivityPushToStartToken != ""
		out["has_activity_update_token"] = reg.ActivityUpdateToken != ""
		out["environment"] = reg.Environment
		out["bundle_id"] = reg.BundleID
		out["privacy_lockscreen"] = reg.PrivacyLockscreen
		out["live_activity_enabled"] = reg.LiveActivityEnabled
		out["alerts_enabled"] = reg.AlertsEnabled
		out["activity_id"] = reg.ActivityID
		out["last_seen"] = reg.LastHeartbeatAt
	}
	if last := ap.lastResult(id); last != nil {
		out["last"] = last
	}
	writeJSON(w, 200, out)
}

type apnsRegisterBody struct {
	DeviceToken              string `json:"device_token"`
	ActivityPushToStartToken string `json:"activity_push_to_start_token"`
	ActivityUpdateToken      string `json:"activity_update_token"`
	ActivityID               string `json:"activity_id"`
	Environment              string `json:"environment"`
	BundleID                 string `json:"bundle_id"`
	PrivacyLockscreen        *bool  `json:"privacy_lockscreen"`
	LiveActivityEnabled      *bool  `json:"live_activity_enabled"`
	AlertsEnabled            *bool  `json:"alerts_enabled"`
	ClearActivityUpdate      bool   `json:"clear_activity_update"`
}

func (s *Server) apnsRegister(w http.ResponseWriter, r *http.Request) {
	ap := s.sup.apns
	if ap == nil {
		writeJSON(w, 503, map[string]any{"error": "apns unavailable"})
		return
	}
	var body apnsRegisterBody
	if !decode(w, r, &body) {
		return
	}

	var devTok, startTok, updateTok string
	var err error
	if strings.TrimSpace(body.DeviceToken) != "" {
		if devTok, err = apns.ValidateToken(body.DeviceToken); err != nil {
			writeJSON(w, 400, map[string]any{"error": "device_token: " + err.Error()})
			return
		}
	}
	if strings.TrimSpace(body.ActivityPushToStartToken) != "" {
		if startTok, err = apns.ValidateToken(body.ActivityPushToStartToken); err != nil {
			writeJSON(w, 400, map[string]any{"error": "activity_push_to_start_token: " + err.Error()})
			return
		}
	}
	if strings.TrimSpace(body.ActivityUpdateToken) != "" {
		if updateTok, err = apns.ValidateToken(body.ActivityUpdateToken); err != nil {
			writeJSON(w, 400, map[string]any{"error": "activity_update_token: " + err.Error()})
			return
		}
	}
	env, err := apns.NormalizeEnvironment(body.Environment)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	bundleID := strings.TrimSpace(body.BundleID)
	if bundleID != "" {
		if bundleID, err = apns.ValidateBundleID(bundleID); err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
	}

	firstTok := devTok
	if firstTok == "" {
		firstTok = startTok
	}
	if firstTok == "" {
		firstTok = updateTok
	}
	id, device := s.apnsRegID(r, firstTok)
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "at least one apns token is required"})
		return
	}

	now := ap.now()
	ap.mu.Lock()
	var reg apnsReg
	if cur := ap.regs[id]; cur != nil {
		reg = *cur
	} else {
		reg = apnsReg{
			ID:                  id,
			Device:              device,
			Environment:         apns.EnvProduction,
			LiveActivityEnabled: true,
			AlertsEnabled:       true,
			CreatedAt:           now,
		}
	}
	if devTok != "" {
		reg.DeviceToken = devTok
	}
	if startTok != "" {
		if reg.ActivityPushToStartToken != startTok {
			ap.resetDeviceLiveLocked(id)
		}
		reg.ActivityPushToStartToken = startTok
	}
	if body.ClearActivityUpdate {
		reg.ActivityUpdateToken = ""
		reg.ActivityID = ""
		reg.ActivityStartedAt = time.Time{}
		ap.resetDeviceLiveLocked(id)
	}
	if updateTok != "" {
		if reg.ActivityUpdateToken != updateTok || reg.ActivityStartedAt.IsZero() {
			reg.ActivityStartedAt = now
		}
		reg.ActivityUpdateToken = updateTok
		if aid := strings.TrimSpace(body.ActivityID); aid != "" {
			reg.ActivityID = clip(aid, 80)
		}
		ap.resetDeviceLiveLocked(id)
	} else if aid := strings.TrimSpace(body.ActivityID); aid != "" && !body.ClearActivityUpdate {
		reg.ActivityID = clip(aid, 80)
	}
	if strings.TrimSpace(body.Environment) != "" {
		reg.Environment = env
	}
	if bundleID != "" {
		reg.BundleID = bundleID
	}
	if body.PrivacyLockscreen != nil {
		if reg.PrivacyLockscreen != *body.PrivacyLockscreen {
			ap.resetDeviceLiveLocked(id)
		}
		reg.PrivacyLockscreen = *body.PrivacyLockscreen
	}
	if body.LiveActivityEnabled != nil {
		if reg.LiveActivityEnabled != *body.LiveActivityEnabled {
			ap.resetDeviceLiveLocked(id)
		}
		reg.LiveActivityEnabled = *body.LiveActivityEnabled
	}
	if body.AlertsEnabled != nil {
		reg.AlertsEnabled = *body.AlertsEnabled
	}
	if !reg.hasAnyToken() {
		ap.mu.Unlock()
		writeJSON(w, 400, map[string]any{"error": "at least one apns token is required"})
		return
	}
	reg.UpdatedAt = now
	reg.LastHeartbeatAt = now
	if err := ap.saveLocked(&reg); err != nil {
		ap.mu.Unlock()
		fail(w, err)
		return
	}
	ap.regs[id] = &reg
	ap.mu.Unlock()

	writeJSON(w, 200, map[string]any{
		"ok":         true,
		"registered": true,
		"configured": ap.enabled(),
		"mode":       ap.mode,
		"last_seen":  reg.LastHeartbeatAt,
	})
}

func (s *Server) apnsHeartbeat(w http.ResponseWriter, r *http.Request) {
	ap := s.sup.apns
	if ap == nil {
		writeJSON(w, 503, map[string]any{"error": "apns unavailable"})
		return
	}
	var body struct {
		DeviceToken         string `json:"device_token"`
		ActivityUpdateToken string `json:"activity_update_token"`
		ActivityID          string `json:"activity_id"`
		ClearActivityUpdate bool   `json:"clear_activity_update"`
		PrivacyLockscreen   *bool  `json:"privacy_lockscreen"`
		LiveActivityEnabled *bool  `json:"live_activity_enabled"`
		AlertsEnabled       *bool  `json:"alerts_enabled"`
	}
	if r.ContentLength != 0 {
		if !decode(w, r, &body) {
			return
		}
	}
	var updateTok string
	var err error
	if strings.TrimSpace(body.ActivityUpdateToken) != "" {
		if updateTok, err = apns.ValidateToken(body.ActivityUpdateToken); err != nil {
			writeJSON(w, 400, map[string]any{"error": "activity_update_token: " + err.Error()})
			return
		}
	}
	fallback := strings.ToLower(strings.TrimSpace(body.DeviceToken))
	id, _ := s.apnsRegID(r, fallback)
	if id == "" {
		writeJSON(w, 404, map[string]any{"error": "apns registration not found"})
		return
	}

	now := ap.now()
	ap.mu.Lock()
	cur := ap.regs[id]
	if cur == nil {
		ap.mu.Unlock()
		writeJSON(w, 404, map[string]any{"error": "apns registration not found"})
		return
	}
	reg := *cur
	if body.ClearActivityUpdate {
		reg.ActivityUpdateToken = ""
		reg.ActivityID = ""
		reg.ActivityStartedAt = time.Time{}
		ap.resetDeviceLiveLocked(id)
	}
	if updateTok != "" {
		if reg.ActivityUpdateToken != updateTok || reg.ActivityStartedAt.IsZero() {
			reg.ActivityStartedAt = now
		}
		reg.ActivityUpdateToken = updateTok
		if aid := strings.TrimSpace(body.ActivityID); aid != "" {
			reg.ActivityID = clip(aid, 80)
		}
		ap.resetDeviceLiveLocked(id)
	}
	if body.PrivacyLockscreen != nil {
		if reg.PrivacyLockscreen != *body.PrivacyLockscreen {
			ap.resetDeviceLiveLocked(id)
		}
		reg.PrivacyLockscreen = *body.PrivacyLockscreen
	}
	if body.LiveActivityEnabled != nil {
		if reg.LiveActivityEnabled != *body.LiveActivityEnabled {
			ap.resetDeviceLiveLocked(id)
		}
		reg.LiveActivityEnabled = *body.LiveActivityEnabled
	}
	if body.AlertsEnabled != nil {
		reg.AlertsEnabled = *body.AlertsEnabled
	}
	reg.LastHeartbeatAt = now
	reg.UpdatedAt = now
	if err := ap.saveLocked(&reg); err != nil {
		ap.mu.Unlock()
		fail(w, err)
		return
	}
	ap.regs[id] = &reg
	ap.mu.Unlock()

	writeJSON(w, 200, map[string]any{
		"ok":         true,
		"registered": true,
		"last_seen":  reg.LastHeartbeatAt,
	})
}

func (s *Server) apnsUnregister(w http.ResponseWriter, r *http.Request) {
	ap := s.sup.apns
	if ap == nil {
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}
	var body struct {
		DeviceToken  string `json:"device_token"`
		ActivityOnly bool   `json:"activity_only"`
	}
	if r.ContentLength != 0 {
		if !decode(w, r, &body) {
			return
		}
	}
	id, _ := s.apnsRegID(r, strings.ToLower(strings.TrimSpace(body.DeviceToken)))
	if id != "" {
		if body.ActivityOnly {
			ap.clearActivity(id)
		} else {
			ap.remove(id)
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) apnsTest(w http.ResponseWriter, r *http.Request) {
	ap := s.sup.apns
	if ap == nil || !ap.enabled() {
		writeJSON(w, 503, map[string]any{"error": "APNs 未启用（COLLIE_APNS_RELAY=off）"})
		return
	}
	var body struct {
		DeviceToken string `json:"device_token"`
		Kind        string `json:"kind"` // "" | "alert" | "live_activity"
		DelaySec    int    `json:"delay_sec"`
	}
	if r.ContentLength != 0 {
		if !decode(w, r, &body) {
			return
		}
	}
	id, _ := s.apnsRegID(r, strings.ToLower(strings.TrimSpace(body.DeviceToken)))
	reg := ap.get(id)
	if reg == nil || !reg.hasAnyToken() {
		writeJSON(w, 404, map[string]any{"error": "hub 上没有这台设备的 APNs 登记，请重新开启通知权限"})
		return
	}
	delay := time.Duration(max(body.DelaySec, 0)) * time.Second
	if delay > apnsTestMaxDelay {
		delay = apnsTestMaxDelay
	}
	if delay > 0 {
		time.Sleep(delay)
	}
	ctx, cancel := context.WithTimeout(context.Background(), apnsTimeout)
	defer cancel()

	var err error
	switch strings.ToLower(strings.TrimSpace(body.Kind)) {
	case "live_activity":
		state := apns.LiveState{
			Kind:      "decision",
			Title:     "APNs 实况测试",
			Summary:   "灵动岛远程更新链路正常",
			Route:     "#/prefs",
			Decisions: 1,
			UpdatedAt: ap.now().Unix(),
		}
		if reg.ActivityUpdateToken != "" {
			_, err = ap.deliverLive(ctx, *reg, apns.LiveEventUpdate, state, nil)
		} else if reg.ActivityPushToStartToken != "" {
			_, err = ap.deliverLive(ctx, *reg, apns.LiveEventStart, state, &apns.AlertData{
				Title: pushTitle,
				Body:  "灵动岛远程启动测试成功",
			})
		} else {
			writeJSON(w, 404, map[string]any{"error": "设备尚未登记 Live Activity 令牌"})
			return
		}
	default:
		if reg.DeviceToken == "" {
			writeJSON(w, 404, map[string]any{"error": "设备尚未登记 APNs 通知令牌"})
			return
		}
		n := pushNote{
			Title:  pushTitle,
			Body:   "APNs 推送已连通：锁屏也能收到待确认提醒",
			Tag:    "apns-test",
			Hash:   "#/prefs",
			Always: true,
		}
		err = ap.deliverAlert(ctx, *reg, n)
	}

	if err != nil {
		cur := ap.get(id)
		writeJSON(w, 502, map[string]any{
			"error": apns.RedactTokens(err.Error()),
			"gone":  cur == nil || !cur.hasAnyToken(),
			"last":  ap.lastResult(id),
		})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "last": ap.lastResult(id)})
}
