import Foundation
#if canImport(Security)
import Security
#endif

public enum KeychainError: Error, LocalizedError, Equatable, Sendable {
    case unexpectedStatus(Int32)
    case encodingFailed
    case decodingFailed

    public var errorDescription: String? {
        switch self {
        case .unexpectedStatus(let code): return "Keychain error (OSStatus \(code))."
        case .encodingFailed: return "Failed to encode credentials."
        case .decodingFailed: return "Failed to decode credentials."
        }
    }
}

/// Hardware-backed iOS Keychain credential store (`kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly`).
/// Never enters iCloud / iTunes backups; optionally shares access with Widget/Live Activity extension via Access Group.
public final class KeychainCredentialStore: @unchecked Sendable {
    private let service: String
    private let account: String
    private let accessGroup: String?

    public init(
        service: String = "site.taoai.duomu.hub-credentials",
        account: String = "paired-hub",
        accessGroup: String? = DuomuRuntimeConfig.keychainAccessGroup
    ) {
        self.service = service
        self.account = account
        self.accessGroup = accessGroup
    }

    public func load() -> HubCredentials? {
        #if canImport(Security)
        var query = baseQuery()
        query[kSecReturnData as String] = kCFBooleanTrue
        query[kSecMatchLimit as String] = kSecMatchLimitOne

        var result: AnyObject?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        guard status == errSecSuccess, let data = result as? Data else {
            return nil
        }
        return try? JSONDecoder().decode(HubCredentials.self, from: data)
        #else
        return nil
        #endif
    }

    public func save(_ credentials: HubCredentials) throws {
        #if canImport(Security)
        guard let data = try? JSONEncoder().encode(credentials) else {
            throw KeychainError.encodingFailed
        }
        var query = baseQuery()
        SecItemDelete(query as CFDictionary)

        query[kSecValueData as String] = data
        query[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly

        var status = SecItemAdd(query as CFDictionary, nil)
        if status == errSecMissingEntitlement, accessGroup != nil {
            // Fallback when running in unsigned simulator builds without Keychain Sharing entitlement.
            query.removeValue(forKey: kSecAttrAccessGroup as String)
            SecItemDelete(query as CFDictionary)
            status = SecItemAdd(query as CFDictionary, nil)
        }
        guard status == errSecSuccess else {
            throw KeychainError.unexpectedStatus(status)
        }
        #endif
    }

    public func clear() {
        #if canImport(Security)
        var query = baseQuery()
        SecItemDelete(query as CFDictionary)
        if accessGroup != nil {
            query.removeValue(forKey: kSecAttrAccessGroup as String)
            SecItemDelete(query as CFDictionary)
        }
        #endif
    }

    #if canImport(Security)
    private func baseQuery() -> [String: Any] {
        var query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account
        ]
        if let accessGroup, !accessGroup.isEmpty {
            query[kSecAttrAccessGroup as String] = accessGroup
        }
        return query
    }
    #endif
}
