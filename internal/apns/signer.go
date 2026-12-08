package apns

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

const tokenRefreshWindow = 45 * time.Minute

// TokenSigner caches and refreshes Apple APNs ES256 provider JWTs.
// Apple accepts provider tokens for up to 60 minutes and throttles excessive
// regeneration, so we cache each token for 45 minutes.
type TokenSigner struct {
	key    *ecdsa.PrivateKey
	keyID  string
	teamID string
	nowFn  func() time.Time

	mu       sync.Mutex
	cached   string
	issuedAt time.Time
}

// NewTokenSigner parses an Apple .p8 PKCS#8 ECDSA P-256 private key (PEM) and
// returns a thread-safe ES256 JWT signer.
func NewTokenSigner(p8PEM []byte, keyID, teamID string) (*TokenSigner, error) {
	keyID = strings.TrimSpace(keyID)
	teamID = strings.TrimSpace(teamID)
	if keyID == "" {
		return nil, errors.New("apns key_id is required")
	}
	if teamID == "" {
		return nil, errors.New("apns team_id is required")
	}
	// Support single-line env vars where newlines are escaped as "\n".
	normalized := strings.ReplaceAll(strings.TrimSpace(string(p8PEM)), `\n`, "\n")
	block, _ := pem.Decode([]byte(normalized))
	if block == nil {
		return nil, errors.New("apns private key is not valid PEM")
	}
	rawKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		if ecKey, ecErr := x509.ParseECPrivateKey(block.Bytes); ecErr == nil {
			rawKey = ecKey
		} else {
			return nil, fmt.Errorf("parse apns private key: %w", err)
		}
	}
	ecKey, ok := rawKey.(*ecdsa.PrivateKey)
	if !ok || ecKey.Curve != elliptic.P256() {
		return nil, errors.New("apns private key must be ECDSA P-256")
	}
	return &TokenSigner{
		key:    ecKey,
		keyID:  keyID,
		teamID: teamID,
	}, nil
}

// NewTokenSignerFromFile loads an Apple .p8 private key file from disk.
func NewTokenSignerFromFile(path, keyID, teamID string) (*TokenSigner, error) {
	b, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil {
		return nil, fmt.Errorf("read apns key file: %w", err)
	}
	return NewTokenSigner(b, keyID, teamID)
}

func (s *TokenSigner) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

// Token returns a valid cached ES256 JWT or signs a fresh one if expired.
func (s *TokenSigner) Token() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.cached != "" && now.Sub(s.issuedAt) < tokenRefreshWindow && !now.Before(s.issuedAt) {
		return s.cached, nil
	}
	tok, err := s.sign(now)
	if err != nil {
		return "", err
	}
	s.cached = tok
	s.issuedAt = now
	return tok, nil
}

func (s *TokenSigner) sign(now time.Time) (string, error) {
	headBytes, err := json.Marshal(map[string]string{
		"alg": "ES256",
		"kid": s.keyID,
	})
	if err != nil {
		return "", err
	}
	claimBytes, err := json.Marshal(map[string]any{
		"iss": s.teamID,
		"iat": now.Unix(),
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signingInput := enc.EncodeToString(headBytes) + "." + enc.EncodeToString(claimBytes)
	digest := sha256.Sum256([]byte(signingInput))
	r, sv, err := ecdsa.Sign(rand.Reader, s.key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	sv.FillBytes(sig[32:])
	return signingInput + "." + enc.EncodeToString(sig), nil
}
