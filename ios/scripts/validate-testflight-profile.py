#!/usr/bin/env python3
"""Validate and identify an App Store provisioning profile decoded to plist XML."""

import argparse
import plistlib
import re
import sys
from datetime import datetime, timezone
from pathlib import Path


def fail(message):
    print(f"error: {message}", file=sys.stderr)
    raise SystemExit(1)


def keychain_group_allows(groups, expected_application_id, team_id):
    team_wildcard = f"{team_id}.*"
    return any(group in (expected_application_id, team_wildcard) for group in groups)


def validate_profile(path, bundle_id, team_id, app_group, require_push):
    with path.open("rb") as handle:
        profile = plistlib.load(handle)
    entitlements = profile.get("Entitlements", {})
    expected_application_id = f"{team_id}.{bundle_id}"
    if entitlements.get("application-identifier") != expected_application_id:
        fail(f"{path.name}: application-identifier must be {expected_application_id}")
    if team_id not in profile.get("TeamIdentifier", []):
        fail(f"{path.name}: team {team_id} is not present")
    if entitlements.get("get-task-allow") is not False:
        fail(f"{path.name}: get-task-allow must be false")
    if entitlements.get("beta-reports-active") is not True:
        fail(f"{path.name}: beta-reports-active must be true")
    if app_group not in entitlements.get("com.apple.security.application-groups", []):
        fail(f"{path.name}: missing app group {app_group}")
    if not keychain_group_allows(
        entitlements.get("keychain-access-groups", []),
        expected_application_id,
        team_id,
    ):
        fail(f"{path.name}: missing keychain group {expected_application_id}")
    if require_push and entitlements.get("aps-environment") != "production":
        fail(f"{path.name}: aps-environment must be production")
    expiration = profile.get("ExpirationDate")
    if not isinstance(expiration, datetime):
        fail(f"{path.name}: ExpirationDate is missing")
    if expiration.tzinfo is None:
        expiration = expiration.replace(tzinfo=timezone.utc)
    if expiration <= datetime.now(timezone.utc):
        fail(f"{path.name}: provisioning profile has expired")
    uuid = profile.get("UUID", "")
    if not re.fullmatch(r"[0-9A-Fa-f-]{36}", uuid):
        fail(f"{path.name}: invalid profile UUID")
    name = profile.get("Name", "")
    if not name or any(character in name for character in "\t\r\n"):
        fail(f"{path.name}: invalid profile name")
    return uuid, name


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("profile", type=Path, help="Decoded provisioning profile plist")
    parser.add_argument("--bundle-id", required=True)
    parser.add_argument("--team-id", required=True)
    parser.add_argument("--app-group", required=True)
    parser.add_argument("--require-push", action="store_true")
    args = parser.parse_args()
    uuid, name = validate_profile(args.profile, args.bundle_id, args.team_id, args.app_group, args.require_push)
    print(f"{uuid}\t{name}")


if __name__ == "__main__":
    main()
