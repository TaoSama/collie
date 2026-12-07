#!/bin/sh
# Build Collie for macOS and Linux and publish a GitHub release.
#
# Tags are vYYYY.MMDD.N: the repository also carries upstream's v0.x tags,
# and a date-based version is always newer than those and never collides.
#
# install.sh downloads releases/latest/download/collie-<os>-<arch>, so the
# asset names below are part of the contract.
#
# Darwin binaries are signed on macOS with a pinned certificate and fixed
# identifier so macOS TCC keeps folder/privacy grants across self-updates.
# Configure signing credentials via 1Password:
#   COLLIE_DARWIN_CODESIGN_OP_VAULT          1Password vault name
#   COLLIE_DARWIN_CODESIGN_OP_ITEM           1Password item name or ID
#   COLLIE_DARWIN_CODESIGN_OP_P12_FIELD      attachment name (default: collie-codesign.p12)
#   COLLIE_DARWIN_CODESIGN_OP_PASSWORD_FIELD password field (default: p12_password)
# Or via local 0600 files (plaintext password env vars are rejected):
#   COLLIE_DARWIN_CODESIGN_P12               path to .p12 file
#   COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE path to file containing the .p12 password
# Optional overrides:
#   COLLIE_DARWIN_CODESIGN_ID                fixed identifier (default: io.github.taosama.collie)
#   COLLIE_DARWIN_CODESIGN_CERT              signing identity / CN (default: Collie Code Signing)
#   COLLIE_DARWIN_CODESIGN_CERT_SHA1         pinned leaf SHA-1 fingerprint (40 hex chars)
#   COLLIE_DARWIN_CODESIGN_REQUIRED          set to 1 to require darwin signing during --dry
set -eu

usage() {
  echo 'usage: scripts/release.sh VERSION [--dry|--publish]'
  echo '  --dry      build only (into dist/); signs darwin binaries when signing env is set'
  echo '  --publish  publish the verified, signed dist/ assets without rebuilding'
  echo '  default    build, sign, and publish'
}

fail() {
  echo "$1" >&2
  exit 1
}

usage_error() {
  usage >&2
  exit 2
}

case "${1:-}" in -h|--help) usage; exit 0 ;; esac
[ "$#" -ge 1 ] && [ "$#" -le 2 ] || usage_error
version=$1
shift
case "${1:-}" in
  --dry) set -- -d ;;
  --publish) set -- -p ;;
  --help) set -- -h ;;
esac
mode=release
if getopts ':dph' option; then
  case "$option" in
    d) mode=dry ;;
    p) mode=publish ;;
    h) usage; exit 0 ;;
    *) usage_error ;;
  esac
fi
shift "$((OPTIND - 1))"
[ "$#" -eq 0 ] || usage_error

cd "$(dirname "$0")/.."
case "$version" in v[0-9]*) ;; *) echo 'version must look like v0.1.0' >&2; exit 2 ;; esac
tag=refs/tags/$version
git check-ref-format "$tag" || fail "invalid release tag: $version"

set -- collie-darwin-amd64 collie-darwin-arm64 collie-linux-amd64 collie-linux-arm64
revision=$(git rev-parse HEAD)

codesign_id=${COLLIE_DARWIN_CODESIGN_ID:-io.github.taosama.collie}
codesign_cert=${COLLIE_DARWIN_CODESIGN_CERT:-Collie Code Signing}
codesign_leaf_sha1=$(printf '%s' "${COLLIE_DARWIN_CODESIGN_CERT_SHA1:-32e2de5b44691296a57169e4e94f319cc616c9cc}" | tr 'A-F' 'a-f')
codesign_op_p12_field=${COLLIE_DARWIN_CODESIGN_OP_P12_FIELD:-collie-codesign.p12}
codesign_op_password_field=${COLLIE_DARWIN_CODESIGN_OP_PASSWORD_FIELD:-p12_password}

case "$codesign_leaf_sha1" in
  [0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]) ;;
  *) fail "invalid COLLIE_DARWIN_CODESIGN_CERT_SHA1 (expected 40 hex chars): $codesign_leaf_sha1" ;;
esac

sign_tmp=''
sign_iso_home=''
sign_kc=''
sign_child_pid=''
sign_feeder_pid=''
sign_old_umask=''
sign_active=0

cleanup_signing() {
  strict=${1:-0}
  [ "$sign_active" -eq 1 ] || return 0
  sign_active=0
  rc=0
  if [ -n "$sign_kc" ] && [ -e "$sign_kc" ]; then
    if ! HOME="$sign_iso_home" security delete-keychain "$sign_kc" >/dev/null 2>&1; then
      rc=1
    fi
  fi
  if [ -n "$sign_tmp" ] && [ -e "$sign_tmp" ]; then
    if ! rm -rf -- "$sign_tmp"; then
      rc=1
    fi
  fi
  if [ -n "$sign_old_umask" ]; then
    umask "$sign_old_umask"
    sign_old_umask=''
  fi
  sign_tmp=''
  sign_iso_home=''
  sign_kc=''
  if [ "$strict" -eq 1 ] && [ "$rc" -ne 0 ]; then
    fail 'failed to clean up temporary signing keychain or directory'
  fi
  return "$rc"
}

on_signal() {
  sig=$1
  code=$2
  if [ -n "$sign_child_pid" ]; then
    kill -TERM "$sign_child_pid" 2>/dev/null || true
    wait "$sign_child_pid" 2>/dev/null || true
    sign_child_pid=''
  fi
  if [ -n "$sign_feeder_pid" ]; then
    kill -TERM "$sign_feeder_pid" 2>/dev/null || true
    wait "$sign_feeder_pid" 2>/dev/null || true
    sign_feeder_pid=''
  fi
  cleanup_signing 0 || true
  trap - "$sig" EXIT
  exit "$code"
}

trap 'cleanup_signing 0 || true' EXIT
trap 'on_signal INT 130' INT
trap 'on_signal TERM 143' TERM

run_signing_cmd() {
  "$@" &
  sign_child_pid=$!
  set +e
  wait "$sign_child_pid"
  cmd_rc=$?
  set -e
  sign_child_pid=''
  return "$cmd_rc"
}

require_clean_tree() {
  status=$(git status --porcelain)
  [ -z "$status" ] || fail 'commit your changes first: a release is built from what is committed'
}

has_any_codesign_cred_env() {
  [ -n "${COLLIE_DARWIN_CODESIGN_OP_VAULT:-}" ] \
    || [ -n "${COLLIE_DARWIN_CODESIGN_OP_ITEM:-}" ] \
    || [ -n "${COLLIE_DARWIN_CODESIGN_P12:-}" ] \
    || [ -n "${COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE:-}" ] \
    || [ -n "${COLLIE_DARWIN_CODESIGN_P12_PASSWORD:-}" ]
}

should_sign_darwin() {
  [ "$mode" != dry ] || [ "${COLLIE_DARWIN_CODESIGN_REQUIRED:-0}" = 1 ] || has_any_codesign_cred_env
}

require_darwin_codesign_verify_tools() {
  [ "$(uname -s)" = Darwin ] || fail 'darwin code signing requires macOS (codesign); run release.sh on macOS'
  command -v codesign >/dev/null 2>&1 || fail 'codesign not found'
}

require_darwin_codesign_env() {
  { set +x; } 2>/dev/null
  [ -z "${COLLIE_DARWIN_CODESIGN_P12_PASSWORD:-}" ] \
    || fail 'COLLIE_DARWIN_CODESIGN_P12_PASSWORD is not supported; pass a 0600 file via COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE or use 1Password'
  require_darwin_codesign_verify_tools
  command -v security >/dev/null 2>&1 || fail 'security not found'
  command -v openssl >/dev/null 2>&1 || fail 'openssl not found'
  command -v awk >/dev/null 2>&1 || fail 'awk not found'
  if [ -n "${COLLIE_DARWIN_CODESIGN_P12:-}" ] || [ -n "${COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE:-}" ]; then
    [ -n "${COLLIE_DARWIN_CODESIGN_P12:-}" ] && [ -r "$COLLIE_DARWIN_CODESIGN_P12" ] \
      || fail 'set readable COLLIE_DARWIN_CODESIGN_P12'
    [ -n "${COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE:-}" ] && [ -r "$COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE" ] \
      || fail 'set readable COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE'
  elif [ -n "${COLLIE_DARWIN_CODESIGN_OP_VAULT:-}" ] && [ -n "${COLLIE_DARWIN_CODESIGN_OP_ITEM:-}" ]; then
    command -v op >/dev/null 2>&1 || fail '1Password CLI (op) not found'
  else
    fail 'darwin code signing credentials not configured: set COLLIE_DARWIN_CODESIGN_OP_VAULT and COLLIE_DARWIN_CODESIGN_OP_ITEM (or COLLIE_DARWIN_CODESIGN_P12 and COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE)'
  fi
}

sign_darwin_assets() {
  # Never trace secret-handling commands even if invoked with `sh -x`.
  { set +x; } 2>/dev/null
  sign_old_umask=$(umask)
  umask 077
  sign_tmp=$(mktemp -d "${TMPDIR:-/tmp}/collie-codesign.XXXXXX")
  sign_iso_home="$sign_tmp/home"
  sign_kc="$sign_iso_home/Library/Keychains/sign.keychain-db"
  sign_active=1

  mkdir -p "$sign_iso_home/Library/Keychains" "$sign_iso_home/Library/Preferences"

  if [ -n "${COLLIE_DARWIN_CODESIGN_P12:-}" ]; then
    p12=$COLLIE_DARWIN_CODESIGN_P12
    p12_pass_file=$COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE
  else
    p12="$sign_tmp/cert.p12"
    p12_pass_file="$sign_tmp/p12.pass"
    run_signing_cmd op read --out-file "$p12" --force \
      "op://${COLLIE_DARWIN_CODESIGN_OP_VAULT}/${COLLIE_DARWIN_CODESIGN_OP_ITEM}/${codesign_op_p12_field}" >/dev/null \
      || fail 'failed to read .p12 from 1Password'
    run_signing_cmd op read --out-file "$p12_pass_file" --force \
      "op://${COLLIE_DARWIN_CODESIGN_OP_VAULT}/${COLLIE_DARWIN_CODESIGN_OP_ITEM}/${codesign_op_password_field}" >/dev/null \
      || fail 'failed to read .p12 password from 1Password'
  fi

  kc_pass_file="$sign_tmp/kc.pass"
  openssl rand -hex 16 > "$kc_pass_file"

  # Import into an isolated HOME keychain via `security -i` over a private FIFO:
  # passwords never enter shell variables or process argv, and the real user's
  # keychain search list is never modified.
  sec_fifo="$sign_tmp/sec.fifo"
  mkfifo -m 600 "$sec_fifo"
  awk -v kc="$sign_kc" -v p12="$p12" '
    function q(s) { gsub(/\\/, "\\\\", s); gsub(/"/, "\\\"", s); return "\"" s "\"" }
    NR == FNR { sub(/\r$/, ""); if (kc_pass == "") kc_pass = $0; next }
    { sub(/\r$/, ""); if (p12_pass == "") p12_pass = $0 }
    END {
      if (kc_pass == "" || p12_pass == "") exit 2
      printf "create-keychain -p %s %s\n", q(kc_pass), q(kc)
      printf "set-keychain-settings -lut 300 %s\n", q(kc)
      printf "unlock-keychain -p %s %s\n", q(kc_pass), q(kc)
      printf "import %s -k %s -P %s -T /usr/bin/codesign -T /usr/bin/security\n", q(p12), q(kc), q(p12_pass)
      printf "set-key-partition-list -S apple-tool:,apple:,codesign: -s -k %s %s\n", q(kc_pass), q(kc)
      printf "list-keychains -d user -s %s\n", q(kc)
    }
  ' "$kc_pass_file" "$p12_pass_file" > "$sec_fifo" &
  sign_feeder_pid=$!

  set +e
  HOME="$sign_iso_home" security -i < "$sec_fifo" >/dev/null &
  sign_child_pid=$!
  wait "$sign_child_pid"
  sec_rc=$?
  sign_child_pid=''
  if [ "$sec_rc" -ne 0 ]; then
    kill -TERM "$sign_feeder_pid" 2>/dev/null || true
  fi
  wait "$sign_feeder_pid"
  feeder_rc=$?
  sign_feeder_pid=''
  set -e

  if [ "$feeder_rc" -eq 2 ]; then
    fail 'empty .p12 or keychain password'
  fi
  [ "$sec_rc" -eq 0 ] || fail 'failed to import signing certificate into temporary keychain'
  [ "$feeder_rc" -eq 0 ] || fail 'failed to prepare temporary keychain commands'

  for asset do
    case "$asset" in
      collie-darwin-*)
        echo "signing dist/$asset"
        run_signing_cmd env HOME="$sign_iso_home" codesign --force --timestamp=none \
          --keychain "$sign_kc" --sign "$codesign_leaf_sha1" --identifier "$codesign_id" "dist/$asset" \
          || fail "codesign failed for dist/$asset"
        ;;
    esac
  done

  cleanup_signing 1
}

verify_darwin_codesign() {
  bin=$1
  require_darwin_codesign_verify_tools
  expected_req="identifier \"$codesign_id\" and certificate leaf = H\"$codesign_leaf_sha1\""
  codesign --verify --strict -R="$expected_req" "$bin" \
    || fail "$bin failed codesign --verify against requirement: $expected_req"
  cs_info=$(codesign -dvv "$bin" 2>&1) || fail "$bin failed codesign -dvv"
  if ! printf '%s\n' "$cs_info" | awk -v id="$codesign_id" -v cert="$codesign_cert" '
    $0 == "Identifier=" id { id_ok = 1 }
    $0 == "Authority=" cert { cert_ok = 1 }
    $0 == "Signature=adhoc" { adhoc = 1 }
    END { exit !(id_ok && cert_ok && !adhoc) }
  '; then
    printf '%s\n' "$cs_info" >&2
    fail "$bin signature must include Identifier=$codesign_id and Authority=$codesign_cert (non-adhoc)"
  fi
  cs_dr=$(codesign -dr - "$bin" 2>&1) || fail "$bin failed codesign -dr -"
  if ! printf '%s\n' "$cs_dr" | awk -v want="designated => $expected_req" '
    $0 == want { ok = 1 }
    END { exit !ok }
  '; then
    printf '%s\n' "$cs_dr" >&2
    fail "$bin designated requirement must exactly equal: designated => $expected_req"
  fi
}

build_assets() {
  sign_darwin=0
  if should_sign_darwin; then
    require_darwin_codesign_env
    sign_darwin=1
  fi
  rm -rf dist
  mkdir -p dist
  for asset do
    target=${asset#collie-}
    os=${target%-*} arch=${target##*-}
    echo "building dist/$asset"
    GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$version" -o "dist/$asset" .
  done
  if [ "$sign_darwin" -eq 1 ]; then
    sign_darwin_assets "$@"
    for asset do
      case "$asset" in
        collie-darwin-*) verify_darwin_codesign "dist/$asset" ;;
      esac
    done
  else
    echo 'note: darwin binaries were not signed (unsigned --dry build; cannot be published)' >&2
  fi
  (cd dist && shasum -a 256 "$@" > checksums.txt)
  printf '%s\n%s\n' "$version" "$revision" > dist/release.txt
  cat dist/checksums.txt
}

verify_assets() {
  if ! printf '%s\n%s\n' "$version" "$revision" | cmp -s - dist/release.txt; then
    fail "dist/ is missing a build for $version at $revision; build it with --dry first"
  fi
  checksums=$(cd dist && shasum -a 256 "$@")
  if ! printf '%s\n' "$checksums" | cmp -s - dist/checksums.txt; then
    fail 'dist/ assets no longer match checksums.txt'
  fi

  for asset do
    target=${asset#collie-}
    os=${target%-*} arch=${target##*-}
    if ! go version -m "dist/$asset" | awk -v rev="$revision" -v os="$os" -v arch="$arch" '
      $1 == "build" && $2 == "vcs.revision=" rev { revision_matches = 1 }
      $1 == "build" && $2 == "vcs.modified=false" { clean = 1 }
      $1 == "build" && $2 == "GOOS=" os { os_matches = 1 }
      $1 == "build" && $2 == "GOARCH=" arch { arch_matches = 1 }
      END { exit !(revision_matches && clean && os_matches && arch_matches) }
    '; then
      fail "dist/$asset was not built for $os/$arch from the clean commit $revision"
    fi
    if [ "$os" = darwin ]; then
      verify_darwin_codesign "dist/$asset"
    fi
  done
}

if [ "$mode" != dry ]; then
  require_clean_tree
fi
if [ "$mode" != publish ]; then
  build_assets "$@"
fi
[ "$mode" = dry ] && exit 0

require_clean_tree
[ "$(git rev-parse HEAD)" = "$revision" ] || fail 'HEAD changed during the release'
verify_assets "$@"
if git show-ref --verify --quiet "$tag"; then
  [ "$(git rev-parse "$tag^{commit}")" = "$revision" ] || fail "tag $version points to a different commit"
else
  git tag -a "$version" "$revision" -m "Collie $version"
fi
git push origin "$tag"
(cd dist && gh release create "$version" "$@" checksums.txt --repo TaoSama/collie \
  --title "Collie $version" \
  --notes "安装：\`curl -fsSL https://collie.taoai.site/install.sh | sh\`（做 hub 加 \`-s -- hub\`，加入电脑见 README）。也可以直接下载下面对应平台的二进制。")
