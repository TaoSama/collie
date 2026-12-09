import Foundation
import XCTest
#if canImport(Security)
import Security
#endif
@testable import DuomuCore

final class KeychainCredentialStoreTests: XCTestCase {
    func testResolveKeychainAccessGroupCombinesTeamIDWithUnprefixedGroup() {
        XCTAssertEqual(
            DuomuRuntimeConfig.resolveKeychainAccessGroup(
                rawGroup: "site.taoai.duomu",
                teamID: "ABCDE12345",
                mainBundleID: "site.taoai.duomu"
            ),
            "ABCDE12345.site.taoai.duomu"
        )
    }

    func testResolveKeychainAccessGroupPreservesAlreadyPrefixedGroupWithoutDoubling() {
        XCTAssertEqual(
            DuomuRuntimeConfig.resolveKeychainAccessGroup(
                rawGroup: "ABCDE12345.site.taoai.duomu",
                teamID: "ABCDE12345",
                mainBundleID: "site.taoai.duomu"
            ),
            "ABCDE12345.site.taoai.duomu"
        )
        XCTAssertEqual(
            DuomuRuntimeConfig.resolveKeychainAccessGroup(
                rawGroup: "ABCDE12345.site.taoai.duomu",
                teamID: nil,
                mainBundleID: "site.taoai.duomu"
            ),
            "ABCDE12345.site.taoai.duomu"
        )
    }

    func testResolveKeychainAccessGroupOmitsUnprefixedGroupWhenTeamIDMissing() {
        XCTAssertNil(
            DuomuRuntimeConfig.resolveKeychainAccessGroup(
                rawGroup: "site.taoai.duomu",
                teamID: "",
                mainBundleID: "site.taoai.duomu"
            )
        )
        XCTAssertNil(
            DuomuRuntimeConfig.resolveKeychainAccessGroup(
                rawGroup: ".site.taoai.duomu",
                teamID: nil,
                mainBundleID: "site.taoai.duomu"
            )
        )
    }

    func testResolveKeychainAccessGroupHandlesLeadingDotPlaceholdersAndBundleFallback() {
        XCTAssertEqual(
            DuomuRuntimeConfig.resolveKeychainAccessGroup(
                rawGroup: ".site.taoai.duomu",
                teamID: "ABCDE12345",
                mainBundleID: "site.taoai.duomu"
            ),
            "ABCDE12345.site.taoai.duomu"
        )
        XCTAssertEqual(
            DuomuRuntimeConfig.resolveKeychainAccessGroup(
                rawGroup: "$(AppIdentifierPrefix)site.taoai.duomu",
                teamID: "ABCDE12345",
                mainBundleID: "site.taoai.duomu"
            ),
            "ABCDE12345.site.taoai.duomu"
        )
        XCTAssertEqual(
            DuomuRuntimeConfig.resolveKeychainAccessGroup(
                rawGroup: nil,
                teamID: "ABCDE12345",
                mainBundleID: "site.taoai.duomu"
            ),
            "ABCDE12345.site.taoai.duomu"
        )
        XCTAssertNil(
            DuomuRuntimeConfig.resolveKeychainAccessGroup(
                rawGroup: "site.taoai.duomu",
                teamID: "$(DEVELOPMENT_TEAM)",
                mainBundleID: "site.taoai.duomu"
            )
        )
    }

    #if canImport(Security)
    private final class MockKeychainBackend: KeychainBackend, @unchecked Sendable {
        struct ItemKey: Hashable {
            let service: String
            let account: String
            let accessGroup: String
        }

        private let lock = NSLock()
        private let allowedAccessGroups: Set<String>
        private var storage: [ItemKey: Data] = [:]
        private(set) var deleteHadValueData: Bool = false
        private(set) var queriedAccessGroups: [String?] = []

        init(allowedAccessGroups: Set<String>) {
            self.allowedAccessGroups = allowedAccessGroups
        }

        func copyMatching(_ query: [String: Any]) -> (status: OSStatus, item: AnyObject?) {
            lock.withLock {
                let group = query[kSecAttrAccessGroup as String] as? String
                queriedAccessGroups.append(group)
                if let group, !allowedAccessGroups.contains(group) {
                    return (errSecMissingEntitlement, nil)
                }
                let service = query[kSecAttrService as String] as? String ?? ""
                let account = query[kSecAttrAccount as String] as? String ?? ""
                if let group {
                    let key = ItemKey(service: service, account: account, accessGroup: group)
                    if let data = storage[key] {
                        return (errSecSuccess, data as NSData)
                    }
                    return (errSecItemNotFound, nil)
                }
                // Omitting kSecAttrAccessGroup searches the process's accessible groups.
                if let match = storage.first(where: { $0.key.service == service && $0.key.account == account }) {
                    return (errSecSuccess, match.value as NSData)
                }
                return (errSecItemNotFound, nil)
            }
        }

        func add(_ query: [String: Any]) -> OSStatus {
            lock.withLock {
                let group = query[kSecAttrAccessGroup as String] as? String
                if let group, !allowedAccessGroups.contains(group) {
                    return errSecMissingEntitlement
                }
                let service = query[kSecAttrService as String] as? String ?? ""
                let account = query[kSecAttrAccount as String] as? String ?? ""
                let effectiveGroup = group ?? "__default__"
                let key = ItemKey(service: service, account: account, accessGroup: effectiveGroup)
                if storage[key] != nil {
                    return errSecDuplicateItem
                }
                guard let data = query[kSecValueData as String] as? Data else {
                    return errSecParam
                }
                storage[key] = data
                return errSecSuccess
            }
        }

        @discardableResult
        func delete(_ query: [String: Any]) -> OSStatus {
            lock.withLock {
                if query[kSecValueData as String] != nil {
                    deleteHadValueData = true
                    return errSecParam
                }
                let group = query[kSecAttrAccessGroup as String] as? String
                if let group, !allowedAccessGroups.contains(group) {
                    return errSecMissingEntitlement
                }
                let service = query[kSecAttrService as String] as? String ?? ""
                let account = query[kSecAttrAccount as String] as? String ?? ""
                if let group {
                    let key = ItemKey(service: service, account: account, accessGroup: group)
                    return storage.removeValue(forKey: key) != nil ? errSecSuccess : errSecItemNotFound
                }
                let keysToRemove = storage.keys.filter { $0.service == service && $0.account == account }
                for key in keysToRemove {
                    storage.removeValue(forKey: key)
                }
                return keysToRemove.isEmpty ? errSecItemNotFound : errSecSuccess
            }
        }
    }

    func testSaveLoadAndClearWithEntitledAccessGroup() throws {
        let group = "ABCDE12345.site.taoai.duomu"
        let backend = MockKeychainBackend(allowedAccessGroups: [group])
        let store = KeychainCredentialStore(
            service: "site.taoai.duomu.test",
            account: "paired-hub",
            accessGroup: group,
            backend: backend
        )
        let creds = HubCredentials(
            origin: "https://hub.example.com",
            deviceId: "dev-1",
            token: "tok-entitled-1234",
            deviceName: "Test iPhone"
        )

        try store.save(creds)
        XCTAssertEqual(store.load(), creds)
        XCTAssertEqual(backend.queriedAccessGroups, [group])
        XCTAssertFalse(backend.deleteHadValueData)

        // Independent instance (e.g. cold start or Widget extension) reads the same shared group.
        let coldStartStore = KeychainCredentialStore(
            service: "site.taoai.duomu.test",
            account: "paired-hub",
            accessGroup: group,
            backend: backend
        )
        XCTAssertEqual(coldStartStore.load(), creds)

        store.clear()
        XCTAssertNil(coldStartStore.load())
    }

    func testSaveAndLoadFallbackOnMissingEntitlementSurvivesColdStartAndResave() throws {
        // Simulate missing Keychain Sharing entitlement (-34018) for the requested group.
        let backend = MockKeychainBackend(allowedAccessGroups: [])
        let store = KeychainCredentialStore(
            service: "site.taoai.duomu.test",
            account: "paired-hub",
            accessGroup: "ABCDE12345.site.taoai.duomu",
            backend: backend
        )
        let first = HubCredentials(
            origin: "https://hub.example.com",
            deviceId: "dev-first",
            token: "tok-first-12345678",
            deviceName: "iPhone 1"
        )
        let second = HubCredentials(
            origin: "https://hub2.example.com",
            deviceId: "dev-second",
            token: "tok-second-87654321",
            deviceName: "iPhone 2"
        )

        try store.save(first)

        // Simulate cold start with a fresh store instance: load() must fall back when -34018 occurs.
        let coldStartStore = KeychainCredentialStore(
            service: "site.taoai.duomu.test",
            account: "paired-hub",
            accessGroup: "ABCDE12345.site.taoai.duomu",
            backend: backend
        )
        XCTAssertEqual(coldStartStore.load(), first)

        // Re-saving different credentials in fallback mode must cleanly delete without kSecValueData
        // and overwrite without hitting errSecDuplicateItem (-25299).
        try coldStartStore.save(second)
        XCTAssertFalse(backend.deleteHadValueData)
        XCTAssertEqual(store.load(), second)

        store.clear()
        XCTAssertNil(coldStartStore.load())
    }

    func testLoadFallsBackWhenCredentialsSavedWithoutAccessGroup() throws {
        let group = "ABCDE12345.site.taoai.duomu"
        let backend = MockKeychainBackend(allowedAccessGroups: [group])
        let legacyStore = KeychainCredentialStore(
            service: "site.taoai.duomu.test",
            account: "paired-hub",
            accessGroup: nil,
            backend: backend
        )
        let creds = HubCredentials(
            origin: "https://hub.example.com",
            deviceId: "dev-legacy",
            token: "tok-legacy-123456",
            deviceName: "Legacy iPhone"
        )
        try legacyStore.save(creds)

        let upgradedStore = KeychainCredentialStore(
            service: "site.taoai.duomu.test",
            account: "paired-hub",
            accessGroup: group,
            backend: backend
        )
        XCTAssertEqual(upgradedStore.load(), creds)
        XCTAssertEqual(backend.queriedAccessGroups, [group, nil])

        upgradedStore.clear()
        XCTAssertNil(legacyStore.load())
    }

    func testSystemKeychainRoundTripWithoutAccessGroup() throws {
        let store = KeychainCredentialStore(
            service: "site.taoai.duomu.test.\(UUID().uuidString)",
            account: "paired-hub",
            accessGroup: nil
        )
        defer { store.clear() }

        let creds = HubCredentials(
            origin: "https://hub.example.com",
            deviceId: "dev-sys-1",
            token: "tok-sys-12345678",
            deviceName: "Simulator iPhone"
        )

        do {
            try store.save(creds)
        } catch KeychainError.unexpectedStatus(let status) where status == errSecInteractionNotAllowed || status == errSecMissingEntitlement {
            throw XCTSkip("System Keychain unavailable in this test host (OSStatus \(status)).")
        }

        XCTAssertEqual(store.load(), creds)
        store.clear()
        XCTAssertNil(store.load())
    }
    #endif
}
