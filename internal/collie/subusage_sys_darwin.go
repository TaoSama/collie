//go:build darwin

package collie

import (
	"context"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

var darwinProxyCache struct {
	mu    sync.Mutex
	at    time.Time
	http  *url.URL
	https *url.URL
}

// subUsageProxyFunc respects environment proxy variables first, then falls back
// to macOS System Proxy (scutil --proxy) so launchd background nodes work
// seamlessly when the user runs a local proxy client.
func subUsageProxyFunc(req *http.Request) (*url.URL, error) {
	if u, err := http.ProxyFromEnvironment(req); err != nil || u != nil {
		return u, err
	}
	hp, sp := readDarwinSystemProxy()
	if req.URL != nil && strings.EqualFold(req.URL.Scheme, "https") && sp != nil {
		return sp, nil
	}
	return hp, nil
}

func readDarwinSystemProxy() (httpProxy, httpsProxy *url.URL) {
	darwinProxyCache.mu.Lock()
	defer darwinProxyCache.mu.Unlock()
	if time.Since(darwinProxyCache.at) < time.Minute {
		return darwinProxyCache.http, darwinProxyCache.https
	}
	darwinProxyCache.at = time.Now()
	darwinProxyCache.http = nil
	darwinProxyCache.https = nil

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		return nil, nil
	}
	kv := keyValues(string(out), ":")
	if kv["HTTPEnable"] == "1" {
		if u := buildLocalProxyURL(kv["HTTPProxy"], kv["HTTPPort"]); u != nil {
			darwinProxyCache.http = u
		}
	}
	if kv["HTTPSEnable"] == "1" {
		if u := buildLocalProxyURL(kv["HTTPSProxy"], kv["HTTPSPort"]); u != nil {
			darwinProxyCache.https = u
		}
	}
	if darwinProxyCache.https == nil {
		darwinProxyCache.https = darwinProxyCache.http
	}
	return darwinProxyCache.http, darwinProxyCache.https
}

func buildLocalProxyURL(host, port string) *url.URL {
	port = strings.TrimSpace(port)
	if n, err := strconv.Atoi(port); err != nil || n <= 0 || n > 65535 {
		return nil
	}
	host = strings.TrimSpace(host)
	if host == "" {
		host = "127.0.0.1"
	}
	u, err := url.Parse("http://" + host + ":" + port)
	if err != nil {
		return nil
	}
	return u
}

const darwinSecItemStatusJXA = `ObjC.import("Foundation");
ObjC.import("Security");
function run(argv) {
  var q = $.NSMutableDictionary.alloc.init;
  q.setObjectForKey($.kSecClassGenericPassword || $("genp"), $.kSecClass || $("class"));
  q.setObjectForKey($(argv[0]), $.kSecAttrService || $("svce"));
  if (argv.length > 1 && argv[1]) {
    q.setObjectForKey($(argv[1]), $.kSecAttrAccount || $("acct"));
  }
  q.setObjectForKey($.kSecMatchLimitOne || $("m_LimitOne"), $.kSecMatchLimit || $("m_Limit"));
  q.setObjectForKey($.kCFBooleanTrue, $.kSecReturnAttributes || $("r_Attributes"));
  var out = Ref();
  return String($.SecItemCopyMatching(q, out));
}`

func probeDarwinKeychainOSStatus(ctx context.Context, service, account string) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	args := []string{"-l", "JavaScript", "-e", darwinSecItemStatusJXA, "--", service}
	if account != "" {
		args = append(args, account)
	}
	out, err := exec.CommandContext(cctx, "/usr/bin/osascript", args...).Output()
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

func keychainExitState(ctx context.Context, service, account string, err error) subUsageCredState {
	return darwinKeychainExitState(err, func() (int, error) {
		return probeDarwinKeychainOSStatus(ctx, service, account)
	})
}

// readLocalKeychainSecret reads a generic password from macOS Keychain.
// Never prints or logs the returned bytes.
func readLocalKeychainSecret(ctx context.Context, service string) ([]byte, bool) {
	b, st := readLocalKeychainAccountSecretStatus(ctx, service, "")
	return b, st == credOK
}

// readLocalKeychainAccountSecret reads a generic password from macOS Keychain,
// optionally narrowed to a specific account (-a). Never prints or logs the returned bytes.
func readLocalKeychainAccountSecret(ctx context.Context, service, account string) ([]byte, bool) {
	b, st := readLocalKeychainAccountSecretStatus(ctx, service, account)
	return b, st == credOK
}

func readLocalKeychainAccountSecretStatus(ctx context.Context, service, account string) ([]byte, subUsageCredState) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil, credFailed
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	args := []string{"find-generic-password", "-s", service}
	if account != "" {
		args = append(args, "-a", account)
	}
	args = append(args, "-w")
	out, err := exec.CommandContext(cctx, "/usr/bin/security", args...).Output()
	if err != nil {
		return nil, keychainExitState(ctx, service, account, err)
	}
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		return nil, credFailed
	}
	return []byte(trimmed), credOK
}

// readLocalKeychainMeta reads non-secret metadata (cdat/mdat) for a generic
// password without -w, so macOS does not display an authorization prompt.
func readLocalKeychainMeta(ctx context.Context, service, account string) (keychainMeta, bool) {
	m, st := readLocalKeychainMetaStatus(ctx, service, account)
	return m, st == credOK
}

func readLocalKeychainMetaStatus(ctx context.Context, service, account string) (keychainMeta, subUsageCredState) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return keychainMeta{}, credFailed
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	args := []string{"find-generic-password", "-s", service}
	if account != "" {
		args = append(args, "-a", account)
	}
	out, err := exec.CommandContext(cctx, "/usr/bin/security", args...).Output()
	if err != nil {
		return keychainMeta{}, keychainExitState(ctx, service, account, err)
	}
	return parseKeychainMetaOutput(string(out)), credOK
}
