package collie

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- devices and pairing

// A Device is something allowed in: a phone or browser (cookie) or a computer
// running `collie node` (bearer token, may also use the CLI).
type Device struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // "browser" | "machine"
	Name      string    `json:"name"`
	OS        string    `json:"os,omitempty"`
	Hash      string    `json:"hash"`
	CreatedAt time.Time `json:"created_at"`
	LastSeen  time.Time `json:"last_seen"`
}

type pairCode struct {
	kind    string
	expires time.Time
}

type Auth struct {
	db     *sql.DB
	master string

	saveMu  sync.Mutex // serializes kv.devices SQLite writes (lock order: saveMu -> mu)
	mu      sync.Mutex
	devices map[string]*Device // by hash
	codes   map[string]pairCode
	dirty   bool
	rev     uint64
}

func newAuth(db *sql.DB, master string) *Auth {
	a := &Auth{db: db, master: master, devices: map[string]*Device{}, codes: map[string]pairCode{}}
	var raw string
	if db.QueryRow(`SELECT v FROM kv WHERE k='devices'`).Scan(&raw) == nil {
		var list []*Device
		json.Unmarshal([]byte(raw), &list)
		for _, d := range list {
			a.devices[d.Hash] = d
		}
	}
	return a
}

func hashToken(t string) string { h := sha256.Sum256([]byte(t)); return hex.EncodeToString(h[:]) }

func randomToken() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// has reports whether a device with this token hash is still paired.
func (a *Auth) has(hash string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.devices[hash] != nil
}

// who identifies a token: the master token, a device, or nothing.
func (a *Auth) who(token string) (master bool, d *Device) {
	if token == "" {
		return false, nil
	}
	x, y := sha256.Sum256([]byte(token)), sha256.Sum256([]byte(a.master))
	if subtle.ConstantTimeCompare(x[:], y[:]) == 1 {
		return true, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	d = a.devices[hashToken(token)]
	if d != nil && time.Since(d.LastSeen) > time.Minute {
		d.LastSeen = time.Now()
		a.dirty = true
		a.rev++
	}
	return false, d
}

func (a *Auth) newCode(kind string) (string, time.Time) {
	b := make([]byte, 5)
	rand.Read(b)
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b) // 8 chars
	exp := time.Now().Add(10 * time.Minute)
	a.mu.Lock()
	defer a.mu.Unlock()
	for c, p := range a.codes {
		if time.Now().After(p.expires) {
			delete(a.codes, c)
		}
	}
	a.codes[code] = pairCode{kind, exp}
	return code, exp
}

// redeem turns a one-time code into a device with its own token.
func (a *Auth) redeem(code, kind, name, osName string) (*Device, string, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.codes[code]
	if !ok || time.Now().After(p.expires) {
		return nil, "", fmt.Errorf("配对码无效或已过期")
	}
	if p.kind != kind {
		return nil, "", fmt.Errorf("这个配对码不是给%s用的", map[string]string{"browser": "手机或浏览器", "machine": "电脑"}[kind])
	}
	delete(a.codes, code)
	token := randomToken()
	d := &Device{ID: a.uniqueID(kind, name), Kind: kind, Name: name, OS: osName, Hash: hashToken(token), CreatedAt: time.Now(), LastSeen: time.Now()}
	a.devices[d.Hash] = d
	a.dirty = true
	a.rev++
	return d, token, nil
}

var slugRe = regexp.MustCompile(`[^a-z0-9-]+`)

func (a *Auth) uniqueID(kind, name string) string {
	base := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(base) > 20 {
		base = base[:20]
	}
	if base == "" {
		base = kind
	}
	taken := map[string]bool{}
	for _, d := range a.devices {
		taken[d.ID] = true
	}
	id := base
	for i := 2; taken[id]; i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	return id
}

func (a *Auth) list() []Device {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []Device{}
	for _, d := range a.devices {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

func (a *Auth) hasMachine(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range a.devices {
		if d.Kind == "machine" && d.ID == id {
			return true
		}
	}
	return false
}

func (a *Auth) find(id string) *Device {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range a.devices {
		if d.ID == id {
			cp := *d
			return &cp
		}
	}
	return nil
}

func (a *Auth) remove(id string) *Device {
	a.mu.Lock()
	defer a.mu.Unlock()
	for h, d := range a.devices {
		if d.ID == id {
			delete(a.devices, h)
			a.dirty = true
			a.rev++
			return d
		}
	}
	return nil
}

func (a *Auth) removeByHash(id, hash string) *Device {
	a.mu.Lock()
	defer a.mu.Unlock()
	d, ok := a.devices[hash]
	if !ok || d.ID != id {
		return nil
	}
	delete(a.devices, hash)
	a.dirty = true
	a.rev++
	return d
}

func (a *Auth) persistDevices(list []*Device) error {
	if a.db == nil {
		return nil
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	_, err = a.db.Exec(`INSERT INTO kv(k,v) VALUES('devices',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
	return err
}

// removeByHashAndSave persists the device removal to herd.db before mutating
// live in-memory state so a persistence failure leaves both intact and retryable.
func (a *Auth) removeByHashAndSave(id, hash string) (*Device, error) {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	d, ok := a.devices[hash]
	if !ok || d.ID != id {
		return nil, nil
	}
	list := make([]*Device, 0, len(a.devices)-1)
	for h, dev := range a.devices {
		if h != hash {
			list = append(list, dev)
		}
	}
	if err := a.persistDevices(list); err != nil {
		return nil, err
	}
	delete(a.devices, hash)
	a.rev++
	a.dirty = false
	return d, nil
}

// restoreAndSave re-inserts a removed device into herd.db and live state if a
// paired downstream commit fails after removeByHashAndSave succeeded.
func (a *Auth) restoreAndSave(d *Device) error {
	if d == nil {
		return nil
	}
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	list := make([]*Device, 0, len(a.devices)+1)
	exists := false
	for h, dev := range a.devices {
		if h == d.Hash {
			exists = true
		}
		list = append(list, dev)
	}
	if !exists {
		list = append(list, d)
	}
	if err := a.persistDevices(list); err != nil {
		return err
	}
	a.devices[d.Hash] = d
	a.rev++
	a.dirty = false
	return nil
}

func (a *Auth) save() {
	if err := a.saveErr(); err != nil {
		log.Printf("save devices: %v", err)
	}
}

func (a *Auth) saveErr() error {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	a.mu.Lock()
	if !a.dirty {
		a.mu.Unlock()
		return nil
	}
	rev := a.rev
	list := make([]*Device, 0, len(a.devices))
	for _, d := range a.devices {
		list = append(list, d)
	}
	a.mu.Unlock()
	if err := a.persistDevices(list); err != nil {
		return err
	}
	a.mu.Lock()
	if a.rev == rev {
		a.dirty = false
	}
	a.mu.Unlock()
	return nil
}
