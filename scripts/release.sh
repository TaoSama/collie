#!/bin/sh
# Build Collie for macOS and Linux and publish a GitHub release.
#
# Tags are vYYYY.MMDD.N: the repository also carries upstream's v0.x tags,
# and a date-based version is always newer than those and never collides.
#
# install.sh downloads releases/latest/download/collie-<os>-<arch>, so the
# asset names below are part of the contract.
#
# Darwin binaries are signed on macOS with a stable certificate and fixed
# identifier so macOS TCC keeps folder/privacy grants across self-updates.
# Configure signing credentials via 1Password:
#   COLLIE_DARWIN_CODESIGN_OP_VAULT          1Password vault name
#   COLLIE_DARWIN_CODESIGN_OP_ITEM           1Password item name or ID
#   COLLIE_DARWIN_CODESIGN_OP_P12_FIELD      attachment name (default: collie-codesign.p12)
#   COLLIE_DARWIN_CODESIGN_OP_PASSWORD_FIELD password field (default: p12_password)
# Or via a local .p12 file:
#   COLLIE_DARWIN_CODESIGN_P12               path to .p12 file
#   COLLIE_DARWIN_CODESIGN_P12_PASSWORD      .p12 password (or COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE)
# Optional overrides:
#   COLLIE_DARWIN_CODESIGN_ID                fixed identifier (default: io.github.taosama.collie)
#   COLLIE_DARWIN_CODESIGN_CERT              signing identity / CN (default: Collie Code Signing)
set -eu

usage() {
  echo 'usage: scripts/release.sh VERSION [--dry|--publish]'
  echo '  --dry      build only (into dist/)'
  echo '  --publish  publish the verified dist/ assets without rebuilding'
  echo '  default    build and publish'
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
codesign_op_p12_field=${COLLIE_DARWIN_CODESIGN_OP_P12_FIELD:-collie-codesign.p12}
codesign_op_password_field=${COLLIE_DARWIN_CODESIGN_OP_PASSWORD_FIELD:-p12_password}

require_clean_tree() {
  status=$(git status --porcelain)
  [ -z "$status" ] || fail 'commit your changes first: a release is built from what is committed'
}

require_darwin_codesign_verify_tools() {
  [ "$(uname -s)" = Darwin ] || fail 'darwin code signing requires macOS (codesign); run release.sh on macOS'
  command -v codesign >/dev/null 2>&1 || fail 'codesign not found'
}

require_darwin_codesign_env() {
  require_darwin_codesign_verify_tools
  command -v security >/dev/null 2>&1 || fail 'security not found'
  command -v openssl >/dev/null 2>&1 || fail 'openssl not found'
  if [ -n "${COLLIE_DARWIN_CODESIGN_P12:-}" ]; then
    [ -r "$COLLIE_DARWIN_CODESIGN_P12" ] || fail "cannot read COLLIE_DARWIN_CODESIGN_P12: $COLLIE_DARWIN_CODESIGN_P12"
    if [ -n "${COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE:-}" ]; then
      [ -r "$COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE" ] || fail 'cannot read COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE'
    elif [ -z "${COLLIE_DARWIN_CODESIGN_P12_PASSWORD:-}" ]; then
      fail 'set COLLIE_DARWIN_CODESIGN_P12_PASSWORD or COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE'
    fi
  elif [ -n "${COLLIE_DARWIN_CODESIGN_OP_VAULT:-}" ] && [ -n "${COLLIE_DARWIN_CODESIGN_OP_ITEM:-}" ]; then
    command -v op >/dev/null 2>&1 || fail '1Password CLI (op) not found'
  else
    fail 'darwin code signing credentials not configured: set COLLIE_DARWIN_CODESIGN_OP_VAULT and COLLIE_DARWIN_CODESIGN_OP_ITEM (or COLLIE_DARWIN_CODESIGN_P12 and COLLIE_DARWIN_CODESIGN_P12_PASSWORD)'
  fi
}

sign_darwin_assets() {
  (
    set -eu
    umask 077
    sign_tmp=$(mktemp -d "${TMPDIR:-/tmp}/collie-codesign.XXXXXX")
    kc="$sign_tmp/sign.keychain-db"
    orig_kcs="$sign_tmp/orig_keychains.txt"
    kc_created=0
    kc_added=0
    cleaned=0

    cleanup_signing() {
      [ "$cleaned" -eq 1 ] && return 0
      cleaned=1
      if [ "$kc_added" -eq 1 ] && [ -s "$orig_kcs" ]; then
        tr '\n' '\0' < "$orig_kcs" | xargs -0 security list-keychains -d user -s >/dev/null 2>&1 || true
      fi
      if [ "$kc_created" -eq 1 ]; then
        security delete-keychain "$kc" >/dev/null 2>&1 || true
      fi
      rm -rf -- "$sign_tmp"
    }
    trap cleanup_signing EXIT
    trap 'cleanup_signing; exit 130' INT
    trap 'cleanup_signing; exit 143' TERM

    if [ -n "${COLLIE_DARWIN_CODESIGN_P12:-}" ]; then
      p12=$COLLIE_DARWIN_CODESIGN_P12
      if [ -n "${COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE:-}" ]; then
        p12_pass=$(tr -d '\r\n' < "$COLLIE_DARWIN_CODESIGN_P12_PASSWORD_FILE")
      else
        p12_pass=$COLLIE_DARWIN_CODESIGN_P12_PASSWORD
      fi
    else
      p12="$sign_tmp/cert.p12"
      op read --out-file "$p12" --force \
        "op://${COLLIE_DARWIN_CODESIGN_OP_VAULT}/${COLLIE_DARWIN_CODESIGN_OP_ITEM}/${codesign_op_p12_field}" >/dev/null \
        || fail 'failed to read .p12 from 1Password'
      p12_pass=$(op read -n \
        "op://${COLLIE_DARWIN_CODESIGN_OP_VAULT}/${COLLIE_DARWIN_CODESIGN_OP_ITEM}/${codesign_op_password_field}") \
        || fail 'failed to read .p12 password from 1Password'
    fi
    [ -n "$p12_pass" ] || fail 'empty .p12 password'

    kc_pass=$(openssl rand -hex 16)
    security list-keychains -d user | sed -n 's/^[[:space:]]*"\(.*\)"[[:space:]]*$/\1/p' > "$orig_kcs"
    security create-keychain -p "$kc_pass" "$kc"
    kc_created=1
    security set-keychain-settings -lut 300 "$kc"
    security unlock-keychain -p "$kc_pass" "$kc"
    security import "$p12" -k "$kc" -P "$p12_pass" -T /usr/bin/codesign -T /usr/bin/security >/dev/null
    unset p12_pass
    security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$kc_pass" "$kc" >/dev/null
    unset kc_pass

    if [ -s "$orig_kcs" ]; then
      { printf '%s\n' "$kc"; cat "$orig_kcs"; } | tr '\n' '\0' | xargs -0 security list-keychains -d user -s
    else
      security list-keychains -d user -s "$kc"
    fi
    kc_added=1

    for asset do
      case "$asset" in
        collie-darwin-*)
          echo "signing dist/$asset"
          codesign --force --timestamp=none --keychain "$kc" --sign "$codesign_cert" --identifier "$codesign_id" "dist/$asset"
          ;;
      esac
    done
  )
}

verify_darwin_codesign() {
  bin=$1
  require_darwin_codesign_verify_tools
  codesign --verify --strict "$bin" || fail "$bin failed codesign --verify"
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
  if ! printf '%s\n' "$cs_dr" | awk -v id="$codesign_id" '
    index($0, "designated => identifier \"" id "\" and certificate leaf = H\"") > 0 { ok = 1 }
    END { exit !ok }
  '; then
    printf '%s\n' "$cs_dr" >&2
    fail "$bin designated requirement does not pin identifier \"$codesign_id\" and certificate leaf"
  fi
}

build_assets() {
  require_darwin_codesign_env
  rm -rf dist
  mkdir -p dist
  for asset do
    target=${asset#collie-}
    os=${target%-*} arch=${target##*-}
    echo "building dist/$asset"
    GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$version" -o "dist/$asset" .
  done
  sign_darwin_assets "$@"
  for asset do
    case "$asset" in
      collie-darwin-*) verify_darwin_codesign "dist/$asset" ;;
    esac
  done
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
