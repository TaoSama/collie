import Foundation

/// Reads parameterized Bundle ID, App Group ID, and Keychain Access Group from Info.plist
/// so changing `DUOMU_BUNDLE_ID` in `Config/Local.xcconfig` propagates cleanly to App + Widgets.
public enum DuomuRuntimeConfig {
    public static let defaultBundleID = "site.taoai.duomu"

    public static var appGroupID: String {
        if let value = Bundle.main.object(forInfoDictionaryKey: "DuomuAppGroupID") as? String,
           !value.isEmpty, !value.contains("$(") {
            return value
        }
        return "group.\(defaultBundleID)"
    }

    public static var teamID: String? {
        sanitizePlistValue(Bundle.main.object(forInfoDictionaryKey: "DuomuTeamID") as? String)
    }

    public static var keychainAccessGroup: String? {
        resolveKeychainAccessGroup(
            rawGroup: Bundle.main.object(forInfoDictionaryKey: "DuomuKeychainGroup") as? String,
            teamID: Bundle.main.object(forInfoDictionaryKey: "DuomuTeamID") as? String,
            mainBundleID: Bundle.main.object(forInfoDictionaryKey: "DuomuMainBundleID") as? String
        )
    }

    /// Resolves a fully qualified `<TeamID>.<group>` Keychain access group from Info.plist values.
    /// Xcode only expands `$(AppIdentifierPrefix)` when processing `.entitlements`, not `Info.plist`,
    /// so `DuomuKeychainGroup` typically arrives without the `<TeamID>.` prefix and must be combined
    /// with `DuomuTeamID` (`$(DEVELOPMENT_TEAM)`). Returns `nil` when no TeamID prefix is available
    /// (e.g. unsigned Simulator builds) so Keychain queries omit `kSecAttrAccessGroup` instead of
    /// failing with `errSecMissingEntitlement` (-34018).
    public static func resolveKeychainAccessGroup(
        rawGroup: String?,
        teamID: String?,
        mainBundleID: String? = nil
    ) -> String? {
        let cleanTeam = sanitizePlistValue(teamID)
        let cleanRaw = sanitizePlistValue(rawGroup)
        let cleanBundle = sanitizePlistValue(mainBundleID)

        if let raw = cleanRaw {
            let trimmed = raw.hasPrefix(".") ? String(raw.drop(while: { $0 == "." })) : raw
            guard !trimmed.isEmpty else { return nil }
            if let team = cleanTeam, trimmed.hasPrefix("\(team).") {
                return trimmed
            }
            if hasAppIdentifierPrefix(trimmed) {
                return trimmed
            }
            if let team = cleanTeam {
                return "\(team).\(trimmed)"
            }
            return nil
        }

        if let team = cleanTeam, let bundle = cleanBundle {
            return "\(team).\(bundle)"
        }
        return nil
    }

    private static func sanitizePlistValue(_ raw: String?) -> String? {
        guard let raw else { return nil }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !trimmed.contains("$(") else { return nil }
        return trimmed
    }

    private static func hasAppIdentifierPrefix(_ value: String) -> Bool {
        guard let dotIndex = value.firstIndex(of: ".") else { return false }
        let prefix = value[..<dotIndex]
        let suffix = value[value.index(after: dotIndex)...]
        guard prefix.count == 10, !suffix.isEmpty else { return false }
        return prefix.unicodeScalars.allSatisfy { scalar in
            (scalar >= "A" && scalar <= "Z") || (scalar >= "0" && scalar <= "9")
        }
    }

    public static var mainBundleID: String {
        if let value = Bundle.main.object(forInfoDictionaryKey: "DuomuMainBundleID") as? String,
           !value.isEmpty, !value.contains("$(") {
            return value
        }
        if let id = Bundle.main.bundleIdentifier, !id.isEmpty {
            if id.hasSuffix(".widgets") {
                return String(id.dropLast(".widgets".count))
            }
            return id
        }
        return defaultBundleID
    }
}
