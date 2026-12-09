#!/usr/bin/env bash
# Remove all signing secrets installed by testflight-release.sh. Safe to rerun.
set -euo pipefail

STATE_DIR="${RUNNER_TEMP:?RUNNER_TEMP is required}/duomu-testflight-secrets"
KEYCHAIN_PATH="$STATE_DIR/signing.keychain-db"
PROFILES_DIR="$HOME/Library/MobileDevice/Provisioning Profiles"

if [[ -f "$STATE_DIR/profile-paths" ]]; then
    while IFS= read -r profile_path; do
        [[ -n "$profile_path" ]] || continue
        case "$profile_path" in
            "$PROFILES_DIR"/*.mobileprovision)
                rm -f -- "$profile_path"
                ;;
            *)
                printf 'Refusing to remove unexpected profile path: %s\n' "$profile_path" >&2
                exit 1
                ;;
        esac
    done < "$STATE_DIR/profile-paths"
fi

if [[ -e "$KEYCHAIN_PATH" ]]; then
    security delete-keychain "$KEYCHAIN_PATH"
fi
security list-keychains -d user -s login.keychain-db
rm -rf -- "$STATE_DIR"
printf 'Temporary TestFlight signing material removed.\n'
