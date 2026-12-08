package collie

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TaoSama/collie/internal/apns"
)

const (
	// defaultAPNSRelayURL is the public stateless APNs relay used by default
	// when an iOS device registers and no custom relay or direct .p8 key is set.
	// Hub makes zero relay requests unless at least one iOS device is registered.
	defaultAPNSRelayURL = "https://push.taoai.site/v1/apns"

	apnsModeRelay    = "relay"
	apnsModeDirect   = "direct"
	apnsModeDisabled = "disabled"

	apnsTimeout                = 10 * time.Second
	apnsLiveFreshness          = 7 * time.Minute
	apnsLiveRefreshInterval    = 5 * time.Minute
	apnsLiveMaxAge             = 7*time.Hour + 30*time.Minute
	apnsLiveMinInterval        = 5 * time.Second
	apnsLiveStartCooldown      = 60 * time.Second
	apnsAnomalyExclusiveWindow = 15 * time.Minute
	apnsMaxPendingAlerts       = 16
)

var (
	apnsLiveRetryBase = 5 * time.Second
	apnsLiveRetryMax  = 60 * time.Second
)

// apnsReg is one iOS device's APNs registration (alert token + optional
// ActivityKit push-to-start and active Live Activity update tokens).
type apnsReg struct {
	ID                       string           `json:"id"`
	Device                   string           `json:"device"` // paired Device.ID, "" for master token
	DeviceToken              string           `json:"device_token,omitempty"`
	ActivityPushToStartToken string           `json:"activity_push_to_start_token,omitempty"`
	ActivityUpdateToken      string           `json:"activity_update_token,omitempty"`
	ActivityID               string           `json:"activity_id,omitempty"`
	ActivityStartedAt        time.Time        `json:"activity_started_at,omitzero"`
	Environment              apns.Environment `json:"environment"`
	BundleID                 string           `json:"bundle_id,omitempty"`
	PrivacyLockscreen        bool             `json:"privacy_lockscreen,omitempty"`
	LiveActivityEnabled      bool             `json:"live_activity_enabled"`
	AlertsEnabled            bool             `json:"alerts_enabled"`
	CreatedAt                time.Time        `json:"created_at"`
	UpdatedAt                time.Time        `json:"updated_at"`
	LastHeartbeatAt          time.Time        `json:"last_heartbeat_at"`
}

func (r apnsReg) hasAnyToken() bool {
	return r.DeviceToken != "" || r.ActivityPushToStartToken != "" || r.ActivityUpdateToken != ""
}

// apnsDeviceLiveState tracks confirmed Live Activity deliveries and backoff per device.
type apnsDeviceLiveState struct {
	lastSig         string
	lastEvent       apns.LiveEvent
	lastDeliveredAt time.Time
	lastStartAt     time.Time
	retryAfter      time.Time
	failCount       int
}

// apnsPush manages iOS APNs registrations, alert delivery, and Live Activity syncing.
type apnsPush struct {
	db     *sql.DB
	client *http.Client
	hubID  string

	mode        string
	relayURL    string
	relayToken  string
	relaySecret string
	direct      *apns.DirectSender
	nowFn       func() time.Time

	mu               sync.Mutex
	regs             map[string]*apnsReg
	last             map[string]pushResult
	pendingAlerts    []pushNote // APNs-only completion / error alerts
	deviceLive       map[string]*apnsDeviceLiveState
	anomalyEnteredAt map[string]time.Time
	liveSyncing      bool
}

func apnsHubID(vapidPub string) string {
	sum := sha256.Sum256([]byte("duomu-apns-hub:" + vapidPub))
	return hex.EncodeToString(sum[:16])
}

func newAPNSPush(db *sql.DB, hubID string) (*apnsPush, error) {
	ap := &apnsPush{
		db:               db,
		client:           &http.Client{Timeout: apnsTimeout},
		hubID:            hubID,
		regs:             map[string]*apnsReg{},
		last:             map[string]pushResult{},
		deviceLive:       map[string]*apnsDeviceLiveState{},
		anomalyEnteredAt: map[string]time.Time{},
	}
	if err := ap.configureFromEnv(); err != nil {
		log.Printf("apns: %v; falling back to disabled", err)
		ap.mode = apnsModeDisabled
	}
	if db != nil {
		if err := loadRows(db, `SELECT data FROM apns_tokens`, func(r *apnsReg) {
			if r.ID != "" && r.hasAnyToken() {
				ap.regs[r.ID] = r
			}
		}); err != nil {
			return nil, err
		}
	}
	return ap, nil
}

func (ap *apnsPush) configureFromEnv() error {
	relayRaw := strings.TrimSpace(os.Getenv("COLLIE_APNS_RELAY"))
	keyPath := strings.TrimSpace(os.Getenv("COLLIE_APNS_KEY_PATH"))
	keyPEM := strings.TrimSpace(os.Getenv("COLLIE_APNS_KEY_PEM"))
	keyID := strings.TrimSpace(os.Getenv("COLLIE_APNS_KEY_ID"))
	teamID := strings.TrimSpace(os.Getenv("COLLIE_APNS_TEAM_ID"))
	bundleID := strings.TrimSpace(os.Getenv("COLLIE_APNS_BUNDLE_ID"))
	if bundleID == "" {
		bundleID = apns.DefaultBundleID
	}

	switch strings.ToLower(relayRaw) {
	case "off", "none", "disabled", "0", "false":
		ap.mode = apnsModeDisabled
		return nil
	}

	// Direct APNs mode when a .p8 key is explicitly configured and no relay URL overrides it.
	if (keyPath != "" || keyPEM != "") && (relayRaw == "" || strings.EqualFold(relayRaw, "direct")) {
		var (
			signer *apns.TokenSigner
			err    error
		)
		if keyPEM != "" {
			signer, err = apns.NewTokenSigner([]byte(keyPEM), keyID, teamID)
		} else {
			signer, err = apns.NewTokenSignerFromFile(keyPath, keyID, teamID)
		}
		if err != nil {
			return fmt.Errorf("direct config invalid: %w", err)
		}
		var extraBundles []string
		if rawExtra := strings.TrimSpace(os.Getenv("COLLIE_APNS_ALLOWED_BUNDLE_IDS")); rawExtra != "" {
			for _, part := range strings.Split(rawExtra, ",") {
				if part = strings.TrimSpace(part); part != "" {
					extraBundles = append(extraBundles, part)
				}
			}
		}
		sender, err := apns.NewDirectSender(signer, bundleID, extraBundles)
		if err != nil {
			return fmt.Errorf("direct sender invalid: %w", err)
		}
		ap.mode = apnsModeDirect
		ap.direct = sender
		return nil
	}

	// Default stateless relay mode (official public relay or user-specified URL).
	target := relayRaw
	if target == "" {
		target = defaultAPNSRelayURL
	}
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("invalid COLLIE_APNS_RELAY %q", target)
	}
	ap.mode = apnsModeRelay
	ap.relayURL = target
	ap.relayToken = strings.TrimSpace(os.Getenv("COLLIE_APNS_RELAY_TOKEN"))
	ap.relaySecret = strings.TrimSpace(os.Getenv("COLLIE_APNS_RELAY_SECRET"))
	return nil
}

func (ap *apnsPush) now() time.Time {
	if ap != nil && ap.nowFn != nil {
		return ap.nowFn()
	}
	return time.Now()
}

func (ap *apnsPush) enabled() bool {
	return ap != nil && ap.mode != apnsModeDisabled
}

func (ap *apnsPush) hasAlert() bool {
	if !ap.enabled() {
		return false
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	for _, r := range ap.regs {
		if r.AlertsEnabled && r.DeviceToken != "" {
			return true
		}
	}
	return false
}

func (ap *apnsPush) hasLiveActivity() bool {
	if !ap.enabled() {
		return false
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	for _, r := range ap.regs {
		if r.LiveActivityEnabled && (r.ActivityUpdateToken != "" || r.ActivityPushToStartToken != "") {
			return true
		}
	}
	return false
}

func (ap *apnsPush) get(id string) *apnsReg {
	if ap == nil || id == "" {
		return nil
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	if r := ap.regs[id]; r != nil {
		c := *r
		return &c
	}
	return nil
}

func (ap *apnsPush) lastResult(id string) *pushResult {
	if ap == nil || id == "" {
		return nil
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	if res, ok := ap.last[id]; ok {
		return &res
	}
	return nil
}

func (ap *apnsPush) saveLocked(r *apnsReg) error {
	if ap.db == nil {
		return nil
	}
	b, _ := json.Marshal(r)
	_, err := ap.db.Exec(`INSERT INTO apns_tokens(id, device, data) VALUES(?,?,?)
		ON CONFLICT(id) DO UPDATE SET device=excluded.device, data=excluded.data`, r.ID, r.Device, string(b))
	return err
}

func (ap *apnsPush) deleteLocked(id string) {
	if ap.db != nil {
		if _, err := ap.db.Exec(`DELETE FROM apns_tokens WHERE id=?`, id); err != nil {
			log.Printf("apns: forget %s: %v", id, err)
		}
	}
	delete(ap.regs, id)
	delete(ap.last, id)
	delete(ap.deviceLive, id)
}

func (ap *apnsPush) resetDeviceLiveLocked(id string) {
	if st := ap.deviceLive[id]; st != nil {
		st.lastSig = ""
		st.retryAfter = time.Time{}
		st.failCount = 0
	}
}

func (ap *apnsPush) remove(id string) {
	if ap == nil || id == "" {
		return
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	ap.deleteLocked(id)
}

func (ap *apnsPush) clearActivity(id string) bool {
	if ap == nil || id == "" {
		return false
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	r := ap.regs[id]
	if r == nil {
		return false
	}
	r.ActivityPushToStartToken = ""
	r.ActivityUpdateToken = ""
	r.ActivityID = ""
	r.ActivityStartedAt = time.Time{}
	r.UpdatedAt = ap.now()
	delete(ap.deviceLive, id)
	if !r.hasAnyToken() {
		ap.deleteLocked(id)
		return true
	}
	if err := ap.saveLocked(r); err != nil {
		log.Printf("apns: clear activity %s: %v", id, err)
	}
	return true
}

// dropDevice removes all APNs registrations associated with a revoked or evicted device.
func (ap *apnsPush) dropDevice(deviceID string) {
	if ap == nil || deviceID == "" {
		return
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	if ap.db != nil {
		if _, err := ap.db.Exec(`DELETE FROM apns_tokens WHERE device=?`, deviceID); err != nil {
			log.Printf("apns: forget device %s: %v", deviceID, err)
		}
	}
	for id, r := range ap.regs {
		if r.Device == deviceID {
			delete(ap.regs, id)
			delete(ap.last, id)
			delete(ap.deviceLive, id)
		}
	}
}

func (ap *apnsPush) clearInvalidToken(id string, kind string, badToken string) {
	ap.mu.Lock()
	defer ap.mu.Unlock()
	r := ap.regs[id]
	if r == nil {
		return
	}
	changed := false
	switch kind {
	case "device":
		if r.DeviceToken == badToken {
			r.DeviceToken = ""
			changed = true
		}
	case "start":
		if r.ActivityPushToStartToken == badToken {
			r.ActivityPushToStartToken = ""
			changed = true
		}
	case "update":
		if r.ActivityUpdateToken == badToken {
			r.ActivityUpdateToken = ""
			r.ActivityID = ""
			r.ActivityStartedAt = time.Time{}
			ap.resetDeviceLiveLocked(id)
			changed = true
		}
	}
	if !changed {
		return
	}
	r.UpdatedAt = ap.now()
	if !r.hasAnyToken() {
		ap.deleteLocked(id)
		return
	}
	if err := ap.saveLocked(r); err != nil {
		log.Printf("apns: prune token %s: %v", id, err)
	}
}

func (ap *apnsPush) queueAlert(n pushNote) {
	if !ap.hasAlert() {
		return
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	if len(ap.pendingAlerts) >= apnsMaxPendingAlerts {
		ap.pendingAlerts = ap.pendingAlerts[1:]
	}
	ap.pendingAlerts = append(ap.pendingAlerts, n)
}

func (ap *apnsPush) hasPendingAlerts() bool {
	if ap == nil {
		return false
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	return len(ap.pendingAlerts) > 0
}

func (ap *apnsPush) takePendingAlerts() []pushNote {
	if ap == nil {
		return nil
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	out := ap.pendingAlerts
	ap.pendingAlerts = nil
	return out
}

func (ap *apnsPush) sendEnvelope(ctx context.Context, req apns.RelayRequest) (apns.RelayResponse, error) {
	switch ap.mode {
	case apnsModeDirect:
		if ap.direct == nil {
			return apns.RelayResponse{Status: http.StatusServiceUnavailable, Error: "apns direct sender unavailable"}, errors.New("apns direct sender unavailable")
		}
		res, err := ap.direct.Send(ctx, req)
		res.Error = apns.RedactTokens(res.Error)
		res.Reason = apns.RedactTokens(res.Reason)
		if err != nil {
			return res, errors.New(apns.RedactTokens(err.Error()))
		}
		return res, nil

	case apnsModeRelay:
		body, err := json.Marshal(req)
		if err != nil {
			return apns.RelayResponse{Status: http.StatusBadRequest, Error: "encode apns request failed"}, errors.New("encode apns request failed")
		}
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, ap.relayURL, bytes.NewReader(body))
		if err != nil {
			msg := apns.SanitizeTransportError("apns relay", err)
			return apns.RelayResponse{Status: http.StatusBadGateway, Error: msg}, errors.New(msg)
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if ap.hubID != "" {
			httpReq.Header.Set(apns.HeaderHubID, ap.hubID)
		}
		if ap.relayToken != "" {
			httpReq.Header.Set("Authorization", "Bearer "+ap.relayToken)
		}
		if ap.relaySecret != "" {
			ts := ap.now().Unix()
			httpReq.Header.Set(apns.HeaderTimestamp, strconv.FormatInt(ts, 10))
			httpReq.Header.Set(apns.HeaderSignature, apns.SignRelayBody(ap.relaySecret, ts, body))
		}
		resp, err := ap.client.Do(httpReq)
		if err != nil {
			msg := apns.SanitizeTransportError("apns relay", err)
			return apns.RelayResponse{Status: 0, Error: msg}, errors.New(msg)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var out apns.RelayResponse
		_ = json.Unmarshal(raw, &out)
		if out.Status == 0 {
			out.Status = resp.StatusCode
		}
		out.Error = apns.RedactTokens(out.Error)
		out.Reason = apns.RedactTokens(out.Reason)
		if resp.StatusCode == http.StatusOK && out.OK {
			return out, nil
		}
		if resp.StatusCode == http.StatusGone {
			out.Unregister = true
		}
		msg := out.Error
		if msg == "" {
			msg = out.Reason
		}
		if msg == "" {
			msg = resp.Status
		}
		msg = apns.RedactTokens(msg)
		out.Error = msg
		return out, fmt.Errorf("apns relay %d: %s", out.Status, msg)

	default:
		return apns.RelayResponse{Status: http.StatusServiceUnavailable, Error: "apns disabled"}, errors.New("apns disabled")
	}
}

func (ap *apnsPush) recordResult(id string, status int, err error) {
	res := pushResult{At: ap.now(), Status: status}
	if err != nil {
		res.Error = clip(apns.RedactTokens(err.Error()), 200)
	}
	ap.mu.Lock()
	ap.last[id] = res
	ap.mu.Unlock()
}
