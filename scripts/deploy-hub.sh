#!/usr/bin/env bash
# Executed over SSH on the hub, inside the temporary release bundle.
set -euo pipefail
version=$1 addr=$2 public_url=$3 dry_run=$4
service=collie-hub
router_path='/api/super?workers=summary&startup=1'
home_dir=${COLLIE_HOME:-"$HOME/.collie"}
fail() {
  local code=$1
  shift
  printf '%s\n' "$*" >&2
  exit "$code"
}
exec 9>"$home_dir/deploy.lock"
flock -n 9 || fail 10 'another deployment owns the hub lock'
[[ -s "$home_dir/token" ]] || fail 30 'hub token file missing'
api() {
  local endpoint=$1
  shift
  # curl reads the header on stdin; the token never appears in process arguments.
  printf 'Authorization: Bearer %s\n' "$(<"$home_dir/token")" |
    curl -fsS --noproxy '*' --connect-timeout 5 --max-time 15 --header @- "$@" "http://$addr$endpoint"
}
ready_router() {
  jq -e '.queued_router == 0 and .router.alive == true and
    (.router.status == "idle" or .router.status == "done") and (.router.handover != true) and (.router.dreaming != true)' >/dev/null
}
wait_router() {
  local state deadline=$((SECONDS + 600))
  while (( SECONDS < deadline )); do
    state=$(api "$router_path") || fail 20 'cannot read Router state'
    if ready_router <<<"$state"; then printf '%s\n' "$state"; return; fi
    sleep 5
  done
  fail 10 'Router did not become idle'
}
pid() { systemctl --user show "$service" -p MainPID --value; }
router_same() {
  api "$router_path" | jq -e --arg pane "$pane" --arg machine "$router_machine" '
    .router.alive == true and .router.pane_id == $pane and (.router.machine // "") == $machine
  ' >/dev/null
}
hub_ready() {
  local deadline=$((SECONDS + 90)) current_pid
  while (( SECONDS < deadline )); do
    current_pid=$(pid) || return 1
    if [[ "$current_pid" != 0 && "$current_pid" != "$old_pid" ]] &&
      api /api/state | jq -e '.ok == true' >/dev/null &&
      api /api/version | jq -e --arg v "$version" '.version == $v' >/dev/null &&
      router_same; then
      printf 'hub PID %s → %s\n' "$old_pid" "$current_pid"
      return
    fi
    sleep 3
  done
  return 1
}

case "$(uname -m)" in
  x86_64) asset=collie-linux-amd64 ;;
  aarch64) asset=collie-linux-arm64 ;;
  *) fail 30 'unsupported hub architecture' ;;
esac
chmod 755 "$asset"
[[ "$(./"$asset" version)" == "collie $version" ]] || fail 30 'candidate version mismatch'
current_release() {
  local latest snapshot deadline=$((SECONDS + 65))
  while (( SECONDS < deadline )); do
    snapshot=$(api '/api/version?refresh=1') || fail 20 'cannot read hub version'
    latest=$(jq -er .latest <<<"$snapshot")
    if [[ "$latest" == "$version" ]]; then printf '%s\n' "$snapshot"; return; fi
    if [[ -n "$latest" && "$(printf '%s\n' "$latest" "$version" | sort -V | tail -1)" == "$latest" ]]; then
      fail 30 "target is older than current release $latest"
    fi
    sleep 5
  done
  fail 20 "hub has not seen release $version"
}
initial=$(current_release)
jq -e 'all(.machines[]; .online == true)' <<<"$initial" >/dev/null ||
  fail 30 'every machine must be online'
while IFS= read -r current; do
  [[ "$current" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail 30 "unsupported installed version $current"
  [[ "$(printf '%s\n' "$current" "$version" | sort -V | tail -1)" == "$version" ]] ||
    fail 30 "target would downgrade $current"
done < <(jq -r '.machines[].version' <<<"$initial")
initial_ids=$(jq -c '[.machines[] | select(.local == false) | .id] | sort' <<<"$initial")
old_pid=$(pid)
[[ "$old_pid" =~ ^[1-9][0-9]*$ ]] || fail 30 'hub service is not running'
binary=$(readlink -e "/proc/$old_pid/exe")
[[ "${binary##*/}" == collie && -w "${binary%/*}" ]] || fail 30 'unexpected hub executable'
router=$(wait_router)
pane=$(jq -er '.router.pane_id | select(length > 0)' <<<"$router")
router_machine=$(jq -r '.router.machine // ""' <<<"$router")
[[ "$(pid)" == "$old_pid" ]] || fail 30 'hub PID changed during preflight'
if [[ "$dry_run" == 1 ]]; then
  printf 'preflight passed for %s (%s nodes)\n' "$version" "$(jq length <<<"$initial_ids")"
  exit 0
fi

if [[ "$(jq -er .version <<<"$initial")" != "$version" ]]; then
  cp -p "$binary" previous-collie
  COLLIE_BIN_DIR="${binary%/*}" COLLIE_BINARY="$PWD/$asset" COLLIE_NO_HERDR=1 COLLIE_NO_OPEN=1 sh install.sh
  if ! systemctl --user restart "$service" || ! hub_ready; then
    COLLIE_BIN_DIR="${binary%/*}" COLLIE_BINARY="$PWD/previous-collie" COLLIE_NO_HERDR=1 COLLIE_NO_OPEN=1 sh install.sh &&
      systemctl --user restart "$service" || fail 30 'hub failed and rollback could not restart prior binary'
    fail 30 'hub did not pass startup checks; restored the previous binary'
  fi
fi

while read -r name; do
  curl -fsS --retry 2 --max-time 15 "$public_url/$name" -o "$name" ||
    fail 20 "public asset request failed for $name"
done < <(awk '{print $2}' static.sha256)
sha256sum --check static.sha256 || fail 30 'public assets do not match the release commit'
curl -fsS --retry 2 --max-time 15 "$public_url/" -o public-index || fail 20 'public index request failed'
curl -fsS --noproxy '*' --max-time 15 "http://$addr/" -o hub-index || fail 20 'hub index request failed'
cmp -s hub-index public-index || fail 30 'public index does not match the hub index'

nodes=$(jq -r --arg router "$router_machine" '
  [.machines[] | select(.local == false)] | sort_by(.id == $router) | .[].id
' <<<"$initial")
for machine in $nodes; do
  machine_query=$(jq -nr --arg id "$machine" '$id | @uri')
  current=$(api /api/version) || fail 20 'cannot read machine versions'
  if jq -e --arg id "$machine" --arg v "$version" '
    any(.machines[]; .id == $id and .online and .version == $v)
  ' <<<"$current" >/dev/null; then
    continue
  fi
  if [[ "$machine" == "$router_machine" ]]; then
    router=$(wait_router)
    jq -e --arg pane "$pane" --arg machine "$router_machine" '
      .router.pane_id == $pane and .router.machine == $machine
    ' <<<"$router" >/dev/null || fail 30 'Router moved before its node update'
  fi
  # The node may exec before replying. Poll before declaring failure, never resend.
  if ! api "/api/update?machine=$machine_query&tag=$version" -X POST --max-time 310 >/dev/null; then
    printf 'no successful update response for %s; checking reconnect\n' "$machine" >&2
  fi
  deadline=$((SECONDS + 330))
  until api /api/version | jq -e --arg id "$machine" --arg v "$version" '
    any(.machines[]; .id == $id and .online and .version == $v)
  ' >/dev/null; do
    (( SECONDS < deadline )) || fail 20 "node $machine did not reconnect at $version"
    sleep 5
  done
  printf 'node %s at %s\n' "$machine" "$version"
done

api /api/state | jq -e '.ok == true' >/dev/null || fail 30 'hub state check failed'
api /api/version | jq -e --arg v "$version" --argjson ids "$initial_ids" '
  .version == $v and ([.machines[] | select(.local == false) | .id] | sort) == $ids and
  all(.machines[]; .online and .version == $v)
' >/dev/null || fail 30 'fleet verification failed'
router_same || fail 30 'Router verification failed'
printf 'deployment verified at %s\n' "$version"
