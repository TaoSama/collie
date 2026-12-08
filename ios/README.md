# Duomu iOS Client

Native SwiftUI companion for self-hosted Duomu Hub, with ActivityKit Dynamic Island / Lock Screen Live Activities, interactive WidgetKit home & lock screen widgets, and APNs remote push + remote Live Activity (`push-to-start` & `pushTokenUpdates`).

## Architecture

- **Zero third-party dependencies**: Built 100% with Apple native frameworks (`SwiftUI`, `ActivityKit`, `WidgetKit`, `AppIntents`, `UserNotifications`, `AVFoundation`, `SafariServices`, `Security`, `Network`, `BackgroundTasks`).
- **`Packages/DuomuCore`**: Pure Swift package containing Hub REST/SSE client, APNs registration models, snapshot projection, 4-action decision verification (`CheckProtocol`), 7-minute freshness `LiveNoticePolicy`, Keychain storage (`ThisDeviceOnly`), App Group atomic JSON snapshot store, and deterministic offline `DemoHubClient`.
- **`Duomu/`**: Main iOS 17.0+ SwiftUI app target (QR scan + link + manual URL pairing, offline Demo Mode, Home dashboard aligned with Web & Android, native decision actions, session/task/delivery detail views, read-only Inbox/Computers/Timers overviews, Settings & iOS Self-Check Diagnostics).
- **`DuomuWidgets/`**: WidgetKit + ActivityKit extension target (Dynamic Island Compact/Minimal/Expanded, Lock Screen Live Activity with `context.isStale` 7-minute safety & privacy redaction, interactive one-tap "已看", and Small/Medium/Large/Lock Screen Mailbox widgets).

## Configuration for Your Own Apple Developer Team & TestFlight

Bundle ID, App Group, Keychain Access Group, and Apple Developer Team ID are parameterized in `Config/Base.xcconfig`:

1. Copy the local config template (git-ignored):
   ```bash
   cp ios/Config/Local.xcconfig.example ios/Config/Local.xcconfig
   ```
2. Edit `ios/Config/Local.xcconfig` with your real `DEVELOPMENT_TEAM` and `DUOMU_BUNDLE_ID` (default placeholder: `site.taoai.duomu`).
   - Widget Bundle ID (`$(DUOMU_BUNDLE_ID).widgets`), App Group (`group.$(DUOMU_BUNDLE_ID)`), Keychain group, `Info.plist`, and `.entitlements` all derive automatically from `DUOMU_BUNDLE_ID`.
3. In Apple Developer Portal, register:
   - App ID `<DUOMU_BUNDLE_ID>` with **App Groups** and **Push Notifications**
   - App ID `<DUOMU_BUNDLE_ID>.widgets` with **App Groups**
   - App Group `group.<DUOMU_BUNDLE_ID>` bound to both App IDs

## Build & Verify on macOS (Xcode 16+ / Xcode 26+)

You can open the pre-generated `ios/Duomu.xcodeproj` directly, or regenerate it from `ios/project.yml` with `xcodegen generate`.

```bash
cd ios

# 1. Run pure Swift unit tests
swift test --package-path Packages/DuomuCore

# 2. Verify iOS Simulator build (Main App + Widget/Live Activity Extension)
xcodebuild -project Duomu.xcodeproj \
  -scheme Duomu \
  -configuration Debug \
  -destination 'generic/platform=iOS Simulator' \
  CODE_SIGNING_ALLOWED=NO \
  build

# 3. Archive for TestFlight (after setting DEVELOPMENT_TEAM in Config/Local.xcconfig)
xcodebuild -project Duomu.xcodeproj \
  -scheme Duomu \
  -configuration Release \
  -destination 'generic/platform=iOS' \
  -archivePath build/Duomu.xcarchive \
  archive
```

## Regenerating Assets & Project Files

- Regenerate 1024×1024 opaque sRGB B1 Paw App Icons (no alpha channel):
  ```bash
  python3 ios/scripts/generate-icons.py
  ```
- Regenerate `Duomu.xcodeproj` from source tree (or use `xcodegen generate`):
  ```bash
  python3 ios/scripts/generate-xcodeproj.py
  ```
- Run repository-side static & compliance checks (works on Linux & macOS):
  ```bash
  python3 ios/scripts/validate-ios.py
  ```
