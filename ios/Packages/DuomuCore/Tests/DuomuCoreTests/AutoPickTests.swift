import XCTest
@testable import DuomuCore

final class AutoPickTests: XCTestCase {
    // MARK: - Countdown formatting

    func testCountdownFormatsMMSSBelowOneHour() {
        XCTAssertEqual(AutoPickCountdown.format(seconds: 0), "00:00")
        XCTAssertEqual(AutoPickCountdown.format(seconds: 5), "00:05")
        XCTAssertEqual(AutoPickCountdown.format(seconds: 65), "01:05")
        XCTAssertEqual(AutoPickCountdown.format(seconds: 1782), "29:42")
        XCTAssertEqual(AutoPickCountdown.format(seconds: 3599), "59:59")
    }

    func testCountdownFormatsHMMSSAtOneHourOrAbove() {
        XCTAssertEqual(AutoPickCountdown.format(seconds: 3600), "1:00:00")
        XCTAssertEqual(AutoPickCountdown.format(seconds: 3661), "1:01:01")
        XCTAssertEqual(AutoPickCountdown.format(seconds: 3 * 3600 + 5 * 60 + 9), "3:05:09")
        XCTAssertEqual(AutoPickCountdown.format(seconds: -10), "00:00")
    }

    func testRemainingSecondsUsesCeilingAndClampsAtZero() {
        let now = Date(timeIntervalSince1970: 1_000)
        XCTAssertEqual(
            AutoPickCountdown.remainingSeconds(deadline: now.addingTimeInterval(1.2), now: now),
            2
        )
        XCTAssertEqual(
            AutoPickCountdown.remainingSeconds(deadline: now.addingTimeInterval(0.1), now: now),
            1
        )
        XCTAssertEqual(
            AutoPickCountdown.remainingSeconds(deadline: now.addingTimeInterval(-5), now: now),
            0
        )
        XCTAssertTrue(AutoPickCountdown.hasReachedDeadline(deadline: now, now: now))
        XCTAssertFalse(AutoPickCountdown.hasReachedDeadline(deadline: now.addingTimeInterval(1), now: now))
    }

    func testToastChoiceIsSingleLineAndBounded() {
        XCTAssertEqual(AutoPickToastChoice.label("  先升主库\n 再观察 "), "先升主库 再观察")
        let long = String(repeating: "选", count: 40)
        let label = AutoPickToastChoice.label(long)
        XCTAssertEqual(label.count, AutoPickToastChoice.maxCodePoints + 1)
        XCTAssertTrue(label.hasSuffix("…"))
    }

    // MARK: - Payload parsing / compatibility

    func testAutoPickInfoParsesRFC3339Deadline() throws {
        let raw: [String: Any] = [
            "choice": "先升主库",
            "deadline": "2026-12-11T10:30:00Z"
        ]
        let info = AutoPickInfo.parse(raw)
        XCTAssertNotNil(info)
        XCTAssertEqual(info?.choice, "先升主库")
        let epoch = try XCTUnwrap(info?.deadline.timeIntervalSince1970)
        XCTAssertEqual(epoch, 1_796_985_000, accuracy: 1)
    }

    func testAutoPickInfoParsesFractionalAndOffsetDeadline() throws {
        let fractional = AutoPickInfo.parse(["choice": "A", "deadline": "2026-12-11T10:30:00.123Z"])
        XCTAssertNotNil(fractional)
        let offset = AutoPickInfo.parse(["choice": "A", "deadline": "2026-12-11T18:30:00+08:00"])
        let fEpoch = try XCTUnwrap(fractional?.deadline.timeIntervalSince1970)
        let oEpoch = try XCTUnwrap(offset?.deadline.timeIntervalSince1970)
        XCTAssertEqual(oEpoch, fEpoch, accuracy: 1)
    }

    func testAutoPickInfoRejectsMissingOrMalformedFields() {
        XCTAssertNil(AutoPickInfo.parse(nil))
        XCTAssertNil(AutoPickInfo.parse(["deadline": "2026-12-11T10:30:00Z"]))
        XCTAssertNil(AutoPickInfo.parse(["choice": "  ", "deadline": "2026-12-11T10:30:00Z"]))
        XCTAssertNil(AutoPickInfo.parse(["choice": "A", "deadline": "not-a-date"]))
    }

    func testReceiptPageParsesContractShape() {
        let page = AutoPickReceiptPage.parse([
            "receipts": [
                [
                    "id": "e21457",
                    "choice": "B 一期",
                    "settled_at": "2026-12-11T10:31:00Z",
                    "cursor": 42
                ],
                ["id": "e21755", "choice": "按图做", "cursor": "43"]
            ],
            "cursor": 43,
            "has_more": true
        ])
        XCTAssertEqual(page.receipts.count, 2)
        XCTAssertEqual(page.receipts[0].id, "e21457")
        XCTAssertEqual(page.receipts[0].cursor, 42)
        XCTAssertNotNil(page.receipts[0].settledAt)
        XCTAssertEqual(page.receipts[1].cursor, 43)
        XCTAssertEqual(page.cursor, 43)
        XCTAssertTrue(page.hasMore)
    }

    func testReceiptPageToleratesOldHubShape() {
        let page = AutoPickReceiptPage.parse([:])
        XCTAssertTrue(page.receipts.isEmpty)
        XCTAssertNil(page.cursor)
        XCTAssertFalse(page.hasMore)
    }

    // MARK: - Snapshot projection

    func testProjectionProjectsAutoPickAndToleratesMissingField() {
        let superView: [String: Any] = [
            "pending": [
                [
                    "id": "e1",
                    "summary": "选方案",
                    "options": ["A", "B"],
                    "auto_pick": ["choice": "A", "deadline": "2026-12-11T10:30:00Z"]
                ],
                ["id": "e2", "summary": "旧卡", "options": ["C"]]
            ]
        ]
        let dashboard = SnapshotProjection.project(superView: superView)
        XCTAssertEqual(dashboard.pending.count, 2)
        XCTAssertEqual(dashboard.pending[0].autoPick?.choice, "A")
        XCTAssertNotNil(dashboard.pending[0].autoPick?.deadline)
        XCTAssertNil(dashboard.pending[1].autoPick)
    }

    func testPendingDecisionCodableRoundTripsAutoPickAndOldSnapshotWithoutField() throws {
        let info = AutoPickInfo(choice: "A", deadline: Date(timeIntervalSince1970: 1_791_973_800))
        let decision = PendingDecision(id: "e9", options: ["A"], autoPick: info)
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        let data = try encoder.encode(decision)
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        let decoded = try decoder.decode(PendingDecision.self, from: data)
        XCTAssertEqual(decoded.autoPick?.choice, "A")
        XCTAssertEqual(decoded.autoPick?.deadline, info.deadline)

        // An older cached snapshot omits auto_pick entirely and must still decode.
        let oldJSON = """
        {"id":"e9","summary":"","task":"","check":false,"options":["A"],"requireChoice":false,"explicit":false,"taskPath":"","machineId":"","taskTitle":""}
        """.data(using: .utf8)!
        let oldDecoded = try decoder.decode(PendingDecision.self, from: oldJSON)
        XCTAssertNil(oldDecoded.autoPick)
    }

    // MARK: - Cursor store

    func testInMemoryCursorStoreScopesByHub() {
        let store = InMemoryAutoPickCursorStore()
        XCTAssertNil(store.cursor(forScope: "a|d1"))
        store.saveCursor(10, scope: "a|d1")
        store.saveCursor(3, scope: "a|d1")
        XCTAssertEqual(store.cursor(forScope: "a|d1"), 10)
        XCTAssertNil(store.cursor(forScope: "b|d2"))
        store.markDecisionIDsSeen(["e1", "e2"], scope: "a|d1")
        store.markDecisionIDsSeen(["e2", "e3"], scope: "a|d1")
        XCTAssertEqual(store.seenDecisionIDs(scope: "a|d1"), ["e1", "e2", "e3"])
        XCTAssertTrue(store.seenDecisionIDs(scope: "b|d2").isEmpty)
        store.reset()
        XCTAssertNil(store.cursor(forScope: "a|d1"))
    }

    func testUserDefaultsCursorStoreRoundTrips() {
        let suiteName = "duomu.autopick.test.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        defaults.removePersistentDomain(forName: suiteName)
        let store = UserDefaultsAutoPickCursorStore(defaults: defaults)
        store.saveCursor(7, scope: "hub|dev")
        store.markDecisionIDsSeen(["e1"], scope: "hub|dev")

        let reopened = UserDefaultsAutoPickCursorStore(defaults: defaults)
        XCTAssertEqual(reopened.cursor(forScope: "hub|dev"), 7)
        XCTAssertEqual(reopened.seenDecisionIDs(scope: "hub|dev"), ["e1"])
        defaults.removePersistentDomain(forName: suiteName)
    }

    // MARK: - Poller bootstrap / paging / dedupe

    private actor ScriptedReceiptSource: AutoPickReceiptSource {
        var pages: [Int?: AutoPickReceiptPage?]
        var error: Error?
        var errorsByCursor: [Int?: Error] = [:]
        private(set) var requestedAfter: [Int?] = []

        init(pages: [Int?: AutoPickReceiptPage?], error: Error? = nil) {
            self.pages = pages
            self.error = error
        }

        func setPages(_ pages: [Int?: AutoPickReceiptPage?]) {
            self.pages = pages
        }

        func setError(_ error: Error?, forCursor cursor: Int?) {
            errorsByCursor[cursor] = error
        }

        func afterValues() -> [Int?] { requestedAfter }

        func callCount() -> Int { requestedAfter.count }

        func fetchAutoPickReceipts(
            _ credentials: HubCredentials,
            after cursor: Int?
        ) async throws -> AutoPickReceiptPage? {
            requestedAfter.append(cursor)
            if let scoped = errorsByCursor[cursor] { throw scoped }
            if let error { throw error }
            return pages[cursor] ?? .some(AutoPickReceiptPage(receipts: [], cursor: cursor ?? 0, hasMore: false))
        }
    }

    private let testCreds = HubCredentials(
        origin: "https://hub.test",
        deviceId: "dev-test",
        token: "tok-test"
    )

    func testBootstrapInitializesCursorWithoutReplaying() async throws {
        let store = InMemoryAutoPickCursorStore()
        let poller = AutoPickReceiptPoller(storage: store)
        let source = ScriptedReceiptSource(pages: [
            nil: AutoPickReceiptPage(
                receipts: [AutoPickReceipt(id: "old1", choice: "旧", cursor: 1)],
                cursor: 10,
                hasMore: false
            )
        ])

        let fresh = try await poller.poll(scope: testCreds.scope, credentials: testCreds, source: source)
        XCTAssertTrue(fresh.isEmpty)
        XCTAssertEqual(store.cursor(forScope: testCreds.scope), 10)
        XCTAssertTrue(store.seenDecisionIDs(scope: testCreds.scope).contains("old1"))
        let requested = await source.afterValues()
        XCTAssertEqual(requested, [nil])
    }

    func testPaginationCollectsAllPagesAndDedupesDecisionIDs() async throws {
        let store = InMemoryAutoPickCursorStore()
        store.saveCursor(0, scope: testCreds.scope)
        let poller = AutoPickReceiptPoller(storage: store)

        let source = ScriptedReceiptSource(pages: [
            0: AutoPickReceiptPage(
                receipts: [
                    AutoPickReceipt(id: "e1", choice: "A", cursor: 1),
                    AutoPickReceipt(id: "e2", choice: "B", cursor: 2)
                ],
                cursor: 2,
                hasMore: true
            ),
            2: AutoPickReceiptPage(
                receipts: [
                    AutoPickReceipt(id: "e2", choice: "B", cursor: 2),
                    AutoPickReceipt(id: "e3", choice: "C", cursor: 3)
                ],
                cursor: 3,
                hasMore: false
            )
        ])

        let fresh = try await poller.poll(scope: testCreds.scope, credentials: testCreds, source: source)
        XCTAssertEqual(fresh.map(\.id), ["e1", "e2", "e3"])
        XCTAssertEqual(store.cursor(forScope: testCreds.scope), 3)
        let requested = await source.afterValues()
        XCTAssertEqual(requested, [0, 2])

        // Second poll with no new rows produces nothing and does not re-toast.
        await source.setPages([3: AutoPickReceiptPage(receipts: [], cursor: 3, hasMore: false)])
        let second = try await poller.poll(scope: testCreds.scope, credentials: testCreds, source: source)
        XCTAssertTrue(second.isEmpty)
    }

    func testPollerSkipsOldHubWith404AndCooldownRetriesLater() async throws {
        let store = InMemoryAutoPickCursorStore()
        let poller = AutoPickReceiptPoller(storage: store)
        let source = ScriptedReceiptSource(pages: [nil: nil])

        let first = try await poller.poll(scope: testCreds.scope, credentials: testCreds, source: source)
        XCTAssertTrue(first.isEmpty)
        XCTAssertNil(store.cursor(forScope: testCreds.scope))

        // Within the unsupported cooldown the source is not hit again.
        let second = try await poller.poll(scope: testCreds.scope, credentials: testCreds, source: source)
        XCTAssertTrue(second.isEmpty)
        let callCount = await source.callCount()
        XCTAssertEqual(callCount, 1)
    }

    func testPollerPropagatesTransportErrorsWithoutAdvancingCursor() async {
        let store = InMemoryAutoPickCursorStore()
        store.saveCursor(5, scope: testCreds.scope)
        let poller = AutoPickReceiptPoller(storage: store)
        let source = ScriptedReceiptSource(
            pages: [:],
            error: HubClientError.network("boom")
        )

        do {
            _ = try await poller.poll(scope: testCreds.scope, credentials: testCreds, source: source)
            XCTFail("Expected network error to propagate")
        } catch let error as HubClientError {
            if case .network = error { /* expected */ } else { XCTFail("Unexpected error: \(error)") }
        } catch {
            XCTFail("Unexpected error type: \(error)")
        }
        XCTAssertEqual(store.cursor(forScope: testCreds.scope), 5)
    }

    func testMidPaginationFailureRetriesWithoutLosingToasts() async throws {
        let store = InMemoryAutoPickCursorStore()
        store.saveCursor(0, scope: testCreds.scope)
        let poller = AutoPickReceiptPoller(storage: store)

        let page0 = AutoPickReceiptPage(
            receipts: [AutoPickReceipt(id: "e1", choice: "A", cursor: 1)],
            cursor: 1,
            hasMore: true
        )
        let page2 = AutoPickReceiptPage(
            receipts: [AutoPickReceipt(id: "e2", choice: "B", cursor: 2)],
            cursor: 2,
            hasMore: false
        )
        let source = ScriptedReceiptSource(pages: [0: page0, 1: page2])
        await source.setError(HubClientError.network("page2 down"), forCursor: 1)

        do {
            _ = try await poller.poll(scope: testCreds.scope, credentials: testCreds, source: source)
            XCTFail("Expected mid-pagination failure to propagate")
        } catch {
            // expected
        }
        // Nothing was committed: cursor stays at 0 and ids stay unseen.
        XCTAssertEqual(store.cursor(forScope: testCreds.scope), 0)
        XCTAssertTrue(store.seenDecisionIDs(scope: testCreds.scope).isEmpty)

        await source.setError(nil, forCursor: 1)
        let fresh = try await poller.poll(scope: testCreds.scope, credentials: testCreds, source: source)
        XCTAssertEqual(fresh.map(\.id), ["e1", "e2"])
        XCTAssertEqual(store.cursor(forScope: testCreds.scope), 2)
        XCTAssertEqual(store.seenDecisionIDs(scope: testCreds.scope), ["e1", "e2"])
    }
}
