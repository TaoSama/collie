import Foundation

public struct HubSSEEvent: Equatable, Sendable {
    public let type: String
    public let rawData: String

    public init(type: String, rawData: String) {
        self.type = type
        self.rawData = rawData
    }

    public func jsonObject() -> [String: Any]? {
        guard let data = rawData.data(using: .utf8) else { return nil }
        return (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
    }
}

public enum SSEParserError: Error, Equatable, Sendable {
    case eventTooLarge
    case invalidSessionVersion
}

/// Incremental line-based Server-Sent Events parser matching Hub `/api/events`.
public struct SSEParser: Sendable {
    public static let maxEventLength = 4 * 1024 * 1024
    public static let heartbeatHeader = "X-Collie-Heartbeat"
    public static let legacyIdleTimeoutSeconds: TimeInterval = 25
    private static let heartbeatMarginSeconds: TimeInterval = 5
    private static let maxNegotiatedHeartbeatSeconds: TimeInterval = 20

    private var currentType: String = ""
    private var currentData: String = ""

    public init() {}

    public static func idleTimeoutSeconds(heartbeatHeader: String?) -> TimeInterval {
        guard let raw = heartbeatHeader?.trimmingCharacters(in: .whitespacesAndNewlines),
              let seconds = Double(raw),
              seconds >= 1,
              seconds <= maxNegotiatedHeartbeatSeconds
        else {
            return legacyIdleTimeoutSeconds
        }
        return min(seconds + heartbeatMarginSeconds, legacyIdleTimeoutSeconds)
    }

    /// Feeds one UTF-8 line (without trailing `\r` or `\n`). Returns an event when a frame completes.
    public mutating func feedLine(_ rawLine: String) throws -> HubSSEEvent? {
        let line = rawLine.hasSuffix("\r") ? String(rawLine.dropLast()) : rawLine

        if line.isEmpty {
            defer {
                currentType = ""
                currentData = ""
            }
            guard !currentData.isEmpty else { return nil }
            switch currentType {
            case "super", "state":
                return HubSSEEvent(type: currentType, rawData: currentData)
            case "session-lifecycle":
                let trimmed = currentData.trimmingCharacters(in: .whitespacesAndNewlines)
                guard Int64(trimmed) != nil else {
                    throw SSEParserError.invalidSessionVersion
                }
                return HubSSEEvent(type: "session-lifecycle", rawData: "{\"version\":\(trimmed)}")
            case "tasks-version":
                var trimmed = currentData.trimmingCharacters(in: .whitespacesAndNewlines)
                if trimmed.count >= 2, trimmed.hasPrefix("\""), trimmed.hasSuffix("\"") {
                    trimmed = String(trimmed.dropFirst().dropLast())
                }
                guard !trimmed.isEmpty else { return nil }
                return HubSSEEvent(type: "tasks-version", rawData: trimmed)
            default:
                return nil
            }
        }

        if line.hasPrefix(":") {
            return HubSSEEvent(type: "ping", rawData: "{}")
        }

        if line.hasPrefix("event:") {
            var value = String(line.dropFirst("event:".count))
            if value.hasPrefix(" ") { value.removeFirst() }
            currentType = value
            return nil
        }

        if line.hasPrefix("data:") {
            var value = String(line.dropFirst("data:".count))
            if value.hasPrefix(" ") { value.removeFirst() }
            if currentData.utf8.count + value.utf8.count + 1 > Self.maxEventLength {
                throw SSEParserError.eventTooLarge
            }
            if !currentData.isEmpty {
                currentData.append("\n")
            }
            currentData.append(value)
            return nil
        }

        return nil
    }
}
