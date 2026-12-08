#!/usr/bin/env python3
"""Static, structural, compliance, and sanitization validator for Duomu iOS.

Runs on both Linux and macOS CI with zero external dependencies.
Checks:
1. All plist / entitlements / xcprivacy XML files parse cleanly.
2. PrivacyInfo.xcprivacy compliance in both Duomu and DuomuWidgets (no CA92.1 in widget extension).
3. Info.plist export compliance (ITSAppUsesNonExemptEncryption=False), Live Activities flags,
   BGTaskScheduler identifiers, URL scheme `duomu`, and permission descriptions.
4. AppIcon.appiconset 1024x1024 opaque RGB PNGs (IHDR color_type == 2, zero alpha channel).
5. JSON validity for Assets.xcassets and .xcstrings catalogs.
6. Duomu.xcodeproj/project.pbxproj integrity (every Swift file in Duomu/ and DuomuWidgets/ referenced,
   balanced braces/parens, all referenced paths exist on disk).
7. Swift syntax sanity (balanced braces/brackets/parens, zero upstream attribution in App UI,
   zero hardcoded personal Hub URLs or forbidden internal identifiers).
"""

from __future__ import annotations

import json
import plistlib
import re
import struct
import sys
from pathlib import Path

IOS_ROOT = Path(__file__).resolve().parent.parent

# Generic sanity check: forbid hardcoded personal/private Hub URLs or upstream attribution in App UI.
FORBIDDEN_PATTERNS = [
    re.compile(r"https?://(?:10\.|192\.168\.|172\.(?:1[6-9]|2\d|3[01])\.)"),
    re.compile(r"署名上游|MIT\s+License", re.IGNORECASE),
]


def fail(msg: str, errors: list[str]) -> None:
    errors.append(msg)


def check_plists(errors: list[str]) -> None:
    plist_paths = [
        IOS_ROOT / "Duomu/Info.plist",
        IOS_ROOT / "Duomu/Duomu.entitlements",
        IOS_ROOT / "Duomu/Resources/PrivacyInfo.xcprivacy",
        IOS_ROOT / "DuomuWidgets/Info.plist",
        IOS_ROOT / "DuomuWidgets/DuomuWidgets.entitlements",
        IOS_ROOT / "DuomuWidgets/Resources/PrivacyInfo.xcprivacy",
    ]
    parsed: dict[str, dict] = {}
    for p in plist_paths:
        if not p.is_file():
            fail(f"Missing plist: {p.relative_to(IOS_ROOT)}", errors)
            continue
        try:
            parsed[p.relative_to(IOS_ROOT).as_posix()] = plistlib.loads(p.read_bytes())
        except Exception as exc:
            fail(f"Invalid plist {p.relative_to(IOS_ROOT)}: {exc}", errors)

    app_info = parsed.get("Duomu/Info.plist", {})
    if app_info.get("ITSAppUsesNonExemptEncryption") is not False:
        fail("Duomu/Info.plist must set ITSAppUsesNonExemptEncryption = false", errors)
    if app_info.get("NSSupportsLiveActivities") is not True:
        fail("Duomu/Info.plist must set NSSupportsLiveActivities = true", errors)
    for key in ("NSCameraUsageDescription", "NSLocalNetworkUsageDescription", "DuomuAppGroupID", "DuomuMainBundleID"):
        if not app_info.get(key):
            fail(f"Duomu/Info.plist missing required key {key}", errors)
    bg_modes = set(app_info.get("UIBackgroundModes", []))
    if not {"fetch", "remote-notification"}.issubset(bg_modes):
        fail(f"Duomu/Info.plist UIBackgroundModes missing fetch/remote-notification: {bg_modes}", errors)
    forbidden_bg = bg_modes & {"audio", "location", "voip", "bluetooth-central"}
    if forbidden_bg:
        fail(f"Duomu/Info.plist declares disallowed background modes: {forbidden_bg}", errors)

    app_ent = parsed.get("Duomu/Duomu.entitlements", {})
    if not app_ent.get("aps-environment"):
        fail("Duomu/Duomu.entitlements missing aps-environment", errors)
    if not app_ent.get("com.apple.security.application-groups"):
        fail("Duomu/Duomu.entitlements missing application-groups", errors)

    app_priv = parsed.get("Duomu/Resources/PrivacyInfo.xcprivacy", {})
    if app_priv.get("NSPrivacyTracking") is not False:
        fail("Duomu PrivacyInfo must set NSPrivacyTracking = false", errors)
    app_reasons = {
        r
        for entry in app_priv.get("NSPrivacyAccessedAPITypes", [])
        for r in entry.get("NSPrivacyAccessedAPITypeReasons", [])
    }
    if "CA92.1" not in app_reasons:
        fail("Duomu PrivacyInfo must declare CA92.1 for UserDefaults.standard", errors)

    widget_priv = parsed.get("DuomuWidgets/Resources/PrivacyInfo.xcprivacy", {})
    if widget_priv.get("NSPrivacyTracking") is not False:
        fail("DuomuWidgets PrivacyInfo must set NSPrivacyTracking = false", errors)
    widget_reasons = {
        r
        for entry in widget_priv.get("NSPrivacyAccessedAPITypes", [])
        for r in entry.get("NSPrivacyAccessedAPITypeReasons", [])
    }
    if "CA92.1" in widget_reasons:
        fail("DuomuWidgets PrivacyInfo must NOT misuse CA92.1", errors)


def check_icons(errors: list[str]) -> None:
    appicon_dir = IOS_ROOT / "Duomu/Resources/Assets.xcassets/AppIcon.appiconset"
    contents_path = appicon_dir / "Contents.json"
    if not contents_path.is_file():
        fail("Missing AppIcon.appiconset/Contents.json", errors)
        return
    contents = json.loads(contents_path.read_text(encoding="utf-8"))
    images = contents.get("images", [])
    if len(images) < 3:
        fail(f"Expected Light/Dark/Tinted AppIcons in Contents.json, found {len(images)}", errors)
    for img in images:
        fname = img.get("filename")
        if not fname:
            fail("AppIcon entry missing filename", errors)
            continue
        p = appicon_dir / fname
        if not p.is_file():
            fail(f"Missing AppIcon image file: {fname}", errors)
            continue
        data = p.read_bytes()
        if data[:8] != b"\x89PNG\r\n\x1a\n":
            fail(f"{fname} is not a valid PNG", errors)
            continue
        w, h, bd, ct = struct.unpack(">IIBB", data[16:26])
        if (w, h) != (1024, 1024):
            fail(f"{fname} dimensions must be 1024x1024, got {w}x{h}", errors)
        if bd != 8 or ct != 2:
            fail(f"{fname} must be 8-bit opaque RGB (color_type=2, no alpha), got bd={bd}, ct={ct}", errors)


def check_json_catalogs(errors: list[str]) -> None:
    json_files = [
        IOS_ROOT / "Duomu/Resources/Assets.xcassets/Contents.json",
        IOS_ROOT / "Duomu/Resources/Assets.xcassets/AppIcon.appiconset/Contents.json",
        IOS_ROOT / "Duomu/Resources/Localizable.xcstrings",
        IOS_ROOT / "Duomu/Resources/InfoPlist.xcstrings",
    ]
    for jf in json_files:
        if not jf.is_file():
            fail(f"Missing JSON resource: {jf.relative_to(IOS_ROOT)}", errors)
            continue
        try:
            json.loads(jf.read_text(encoding="utf-8"))
        except Exception as exc:
            fail(f"Invalid JSON {jf.relative_to(IOS_ROOT)}: {exc}", errors)


def check_pbxproj(errors: list[str]) -> None:
    pbx_path = IOS_ROOT / "Duomu.xcodeproj/project.pbxproj"
    if not pbx_path.is_file():
        fail("Missing Duomu.xcodeproj/project.pbxproj", errors)
        return
    text = pbx_path.read_text(encoding="utf-8")
    if text.count("{") != text.count("}"):
        fail(f"Unbalanced braces in project.pbxproj: {{={text.count('{')} }}={text.count('}')}", errors)
    if text.count("(") != text.count(")"):
        fail(f"Unbalanced parens in project.pbxproj: (={text.count('(')} )={text.count(')')}", errors)

    # Verify every Swift file in Duomu/ and DuomuWidgets/ is referenced in project.pbxproj
    for folder in ("Duomu", "DuomuWidgets"):
        for swift_file in sorted((IOS_ROOT / folder).rglob("*.swift")):
            rel = swift_file.relative_to(IOS_ROOT).as_posix()
            if rel not in text:
                fail(f"Swift source not referenced in project.pbxproj: {rel}", errors)

    # Verify all SOURCE_ROOT file paths in project.pbxproj exist on disk
    for match in re.finditer(r'path = (?:"([^"]+)"|([A-Za-z0-9_./-]+)); sourceTree = SOURCE_ROOT;', text):
        rel = match.group(1) or match.group(2)
        if not (IOS_ROOT / rel).exists():
            fail(f"project.pbxproj references missing path: {rel}", errors)

    # Verify LiveActivityIntents.swift is compiled into BOTH Duomu and DuomuWidgets targets
    live_intent_refs = re.findall(r"LiveActivityIntents\.swift in Sources", text)
    if len(live_intent_refs) < 2:
        fail(
            f"LiveActivityIntents.swift must belong to both Duomu and DuomuWidgets targets (found {len(live_intent_refs)} PBXBuildFile refs)",
            errors,
        )

    # Verify per-target provisioning profile specifiers for manual TestFlight archive
    for specifier in ("DUOMU_APP_PROVISIONING_PROFILE", "DUOMU_WIDGETS_PROVISIONING_PROFILE"):
        if specifier not in text:
            fail(f"project.pbxproj missing per-target profile specifier: {specifier}", errors)

    # Verify shared schemes XML
    for scheme in ("Duomu.xcscheme", "DuomuWidgets.xcscheme"):
        sp = IOS_ROOT / "Duomu.xcodeproj/xcshareddata/xcschemes" / scheme
        if not sp.is_file():
            fail(f"Missing shared scheme: {scheme}", errors)


def strip_swift_comments_and_strings(code: str) -> str:
    """Rough tokenizer to strip comments and string literals before delimiter balance checking."""
    out = []
    i = 0
    n = len(code)
    in_line_comment = False
    block_comment_depth = 0
    in_string = False
    in_multiline_string = False
    while i < n:
        c = code[i]
        nxt = code[i + 1] if i + 1 < n else ""
        tri = code[i : i + 3]
        if in_line_comment:
            if c == "\n":
                in_line_comment = False
                out.append("\n")
            i += 1
            continue
        if block_comment_depth > 0:
            if c == "/" and nxt == "*":
                block_comment_depth += 1
                i += 2
            elif c == "*" and nxt == "/":
                block_comment_depth -= 1
                i += 2
            else:
                i += 1
            continue
        if in_multiline_string:
            if c == "\\":
                i += 2
                continue
            if tri == '"""':
                in_multiline_string = False
                i += 3
                continue
            i += 1
            continue
        if in_string:
            if c == "\\":
                i += 2
                continue
            if c == '"':
                in_string = False
            i += 1
            continue
        if c == "/" and nxt == "/":
            in_line_comment = True
            i += 2
            continue
        if c == "/" and nxt == "*":
            block_comment_depth = 1
            i += 2
            continue
        if tri == '"""':
            in_multiline_string = True
            i += 3
            continue
        if c == '"':
            in_string = True
            i += 1
            continue
        out.append(c)
        i += 1
    return "".join(out)


def check_swift_and_sanitization(errors: list[str]) -> None:
    text_exts = {".swift", ".yml", ".yaml", ".xcconfig", ".plist", ".entitlements", ".xcprivacy", ".xcstrings", ".md", ".pbxproj", ".xcscheme"}
    swift_count = 0
    for p in sorted(IOS_ROOT.rglob("*")):
        if not p.is_file() or p.suffix not in text_exts:
            continue
        # Skip validator itself when scanning forbidden keywords
        if p.resolve() == Path(__file__).resolve():
            continue
        rel = p.relative_to(IOS_ROOT).as_posix()
        content = p.read_text(encoding="utf-8")

        for pattern in FORBIDDEN_PATTERNS:
            if pattern.search(content):
                fail(f"Disallowed pattern '{pattern.pattern}' found in {rel}", errors)

        if p.suffix == ".swift":
            swift_count += 1
            stripped = strip_swift_comments_and_strings(content)
            for open_ch, close_ch in (("{", "}"), ("(", ")"), ("[", "]")):
                if stripped.count(open_ch) != stripped.count(close_ch):
                    fail(
                        f"Unbalanced {open_ch}{close_ch} in {rel}: "
                        f"{open_ch}={stripped.count(open_ch)} {close_ch}={stripped.count(close_ch)}",
                        errors,
                    )

            # Check DuomuWidgets does not call UserDefaults (PrivacyInfo compliance)
            if rel.startswith("DuomuWidgets/") and "UserDefaults" in stripped:
                fail(f"DuomuWidgets must not access UserDefaults ({rel}); use SharedSnapshotStore", errors)

    if swift_count < 20:
        fail(f"Expected >= 20 Swift source files, found {swift_count}", errors)


def main() -> int:
    errors: list[str] = []
    check_plists(errors)
    check_icons(errors)
    check_json_catalogs(errors)
    check_pbxproj(errors)
    check_swift_and_sanitization(errors)

    if errors:
        print("iOS validation FAILED:")
        for e in errors:
            print(f"  - {e}")
        return 1

    swift_files = list(IOS_ROOT.rglob("*.swift"))
    print(f"iOS validation PASSED ({len(swift_files)} Swift files, 3x 1024x1024 RGB icons, plists, privacy manifests, pbxproj, sanitization).")
    return 0


if __name__ == "__main__":
    sys.exit(main())
