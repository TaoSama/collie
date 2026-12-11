import Foundation

/// Server-declared recommendation auto-pick schedule attached to an options decision.
/// The deadline is the single source of truth: clients only render a countdown and must
/// never submit the choice locally when it reaches zero.
public struct AutoPickInfo: Codable, Equatable, Sendable {
    /// Full recommended option text, matching one of `PendingDecision.options`.
    public let choice: String
    /// Absolute Hub deadline (RFC3339).
    public let deadline: Date

    public init(choice: String, deadline: Date) {
        self.choice = choice
        self.deadline = deadline
    }

    /// Projects the compact snapshot `auto_pick: {choice, deadline}` object.
    /// Returns nil for old Hubs or malformed payloads so missing fields degrade to manual cards.
    public static func parse(_ raw: [String: Any]?) -> AutoPickInfo? {
        guard let raw else { return nil }
        let choice = (raw["choice"] as? String)?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        guard !choice.isEmpty else { return nil }
        guard let deadline = HubDateParser.parse(raw["deadline"] as? String) else { return nil }
        return AutoPickInfo(choice: choice, deadline: deadline)
    }
}

/// One settled auto-pick receipt from `GET /api/super/auto-picks`.
public struct AutoPickReceipt: Codable, Equatable, Identifiable, Sendable {
    /// Decision (entry) id; used as the cross-page toast dedupe key.
    public let id: String
    public let choice: String
    public let settledAt: Date?
    /// Monotonic pagination cursor for this receipt.
    public let cursor: Int?

    public init(id: String, choice: String, settledAt: Date? = nil, cursor: Int? = nil) {
        self.id = id
        self.choice = choice
        self.settledAt = settledAt
        self.cursor = cursor
    }

    public static func parse(_ raw: [String: Any]) -> AutoPickReceipt? {
        let id = (raw["id"] as? String)?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        guard !id.isEmpty else { return nil }
        let choice = (raw["choice"] as? String) ?? ""
        return AutoPickReceipt(
            id: id,
            choice: choice,
            settledAt: HubDateParser.parse(raw["settled_at"] as? String),
            cursor: AutoPickCursorValue.parse(raw["cursor"])
        )
    }
}

/// Paginated receipt response. `cursor` is the Hub high-water mark; `hasMore` asks the
/// client to keep paging with the last receipt cursor.
public struct AutoPickReceiptPage: Equatable, Sendable {
    public let receipts: [AutoPickReceipt]
    public let cursor: Int?
    public let hasMore: Bool

    public init(receipts: [AutoPickReceipt] = [], cursor: Int? = nil, hasMore: Bool = false) {
        self.receipts = receipts
        self.cursor = cursor
        self.hasMore = hasMore
    }

    public static func parse(_ raw: [String: Any]) -> AutoPickReceiptPage {
        let receipts = ((raw["receipts"] as? [[String: Any]]) ?? [])
            .compactMap(AutoPickReceipt.parse)
        return AutoPickReceiptPage(
            receipts: receipts,
            cursor: AutoPickCursorValue.parse(raw["cursor"]),
            hasMore: (raw["has_more"] as? Bool) ?? false
        )
    }
}

/// Defensive cursor parsing: Hub sends JSON numbers, but accept numeric strings too.
public enum AutoPickCursorValue {
    public static func parse(_ raw: Any?) -> Int? {
        if let number = raw as? NSNumber {
            let value = number.int64Value
            return value >= 0 ? Int(value) : nil
        }
        if let text = raw as? String, let value = Int64(text.trimmingCharacters(in: .whitespaces)) {
            return value >= 0 ? Int(value) : nil
        }
        return nil
    }
}

/// Pure countdown formatting. Server absolute deadlines drive everything; no local submission.
public enum AutoPickCountdown {
    /// Whole seconds remaining, ceiling so `00:01` stays visible until the deadline actually passes.
    /// Clamped to zero for stale snapshots / clock skew.
    public static func remainingSeconds(deadline: Date, now: Date) -> Int {
        max(0, Int(ceil(deadline.timeIntervalSince(now))))
    }

    /// `MM:SS` below one hour, `H:MM:SS` at one hour or above.
    public static func format(seconds: Int) -> String {
        let total = max(0, seconds)
        let hours = total / 3600
        let minutes = (total % 3600) / 60
        let secondsPart = total % 60
        if hours > 0 {
            return String(format: "%d:%02d:%02d", hours, minutes, secondsPart)
        }
        return String(format: "%02d:%02d", minutes, secondsPart)
    }

    public static func format(deadline: Date, now: Date) -> String {
        format(seconds: remainingSeconds(deadline: deadline, now: now))
    }

    /// True once the local clock reaches the Hub deadline; the client then waits for Hub settlement.
    public static func hasReachedDeadline(deadline: Date, now: Date) -> Bool {
        now >= deadline
    }
}

/// Toast-safe rendering of an auto-picked option: single line, bounded length.
public enum AutoPickToastChoice {
    public static let maxCodePoints = 20

    public static func label(_ choice: String) -> String {
        let collapsed = choice
            .components(separatedBy: .whitespacesAndNewlines)
            .filter { !$0.isEmpty }
            .joined(separator: " ")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let scalars = Array(collapsed.unicodeScalars)
        guard scalars.count > maxCodePoints else { return collapsed }
        return String(String.UnicodeScalarView(scalars.prefix(maxCodePoints))) + "…"
    }
}
