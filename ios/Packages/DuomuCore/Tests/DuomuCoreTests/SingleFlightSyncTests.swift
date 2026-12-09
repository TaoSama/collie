import Foundation
import XCTest
@testable import DuomuCore

final class SingleFlightSyncTests: XCTestCase {
    private actor FetchGate {
        private var startedContinuation: CheckedContinuation<Void, Never>?
        private var releaseContinuation: CheckedContinuation<Void, Never>?
        private var started = false
        private var released = false
        private(set) var callCount = 0

        func enter() async {
            callCount += 1
            started = true
            startedContinuation?.resume()
            startedContinuation = nil
            if !released {
                await withCheckedContinuation { cont in
                    releaseContinuation = cont
                }
            }
        }

        func waitUntilStarted() async {
            if started { return }
            await withCheckedContinuation { cont in
                startedContinuation = cont
            }
        }

        func release() {
            released = true
            releaseContinuation?.resume()
            releaseContinuation = nil
        }
    }

    private final class CancelledURLProtocol: URLProtocol {
        override class func canInit(with request: URLRequest) -> Bool {
            request.url?.host == "cancelled-test.example.com"
        }

        override class func canonicalRequest(for request: URLRequest) -> URLRequest {
            request
        }

        override func startLoading() {
            client?.urlProtocol(self, didFailWithError: URLError(.cancelled))
        }

        override func stopLoading() {}
    }

    @MainActor
    func testCallerCancellationDoesNotAbortSyncOrReportOffline() async {
        let runner = SingleFlightSyncRunner()
        let gate = FetchGate()
        var recordedOutcomes: [DashboardSyncOutcome] = []

        // Simulate SwiftUI .refreshable structured task invoking syncNow, then being cancelled
        // by SwiftUI 14ms later while the network fetch is still in flight.
        let refreshableTask = Task { @MainActor in
            await runner.run(
                generation: 1,
                operation: {
                    await gate.enter()
                    // Verify the underlying unstructured task was NOT cancelled by caller cancellation.
                    XCTAssertFalse(Task.isCancelled)
                    return Dashboard()
                },
                onComplete: { outcome in
                    recordedOutcomes.append(outcome)
                }
            )
        }

        await gate.waitUntilStarted()
        refreshableTask.cancel()
        await gate.release()

        let outcome = await refreshableTask.value
        XCTAssertEqual(outcome, .synced(Dashboard()))
        XCTAssertEqual(recordedOutcomes, [.synced(Dashboard())])
        XCTAssertFalse(runner.isRunning)
    }

    @MainActor
    func testRealNetworkFailureReportsOffline() async {
        let runner = SingleFlightSyncRunner()
        var recordedOutcomes: [DashboardSyncOutcome] = []

        let outcome = await runner.run(
            generation: 1,
            operation: {
                throw HubClientError.network("The Internet connection appears to be offline.")
            },
            onComplete: { outcome in
                recordedOutcomes.append(outcome)
            }
        )

        XCTAssertEqual(outcome, .offline)
        XCTAssertEqual(recordedOutcomes, [.offline])
        XCTAssertFalse(runner.isRunning)
    }

    @MainActor
    func testExplicitCancelInFlightPreventsOfflineAndStalePublish() async {
        let runner = SingleFlightSyncRunner()
        let gate = FetchGate()
        var recordedOutcomes: [DashboardSyncOutcome] = []

        let caller = Task { @MainActor in
            await runner.run(
                generation: 1,
                operation: {
                    await gate.enter()
                    try Task.checkCancellation()
                    return Dashboard()
                },
                onComplete: { outcome in
                    recordedOutcomes.append(outcome)
                }
            )
        }

        await gate.waitUntilStarted()
        runner.cancelInFlight()
        await gate.release()

        let outcome = await caller.value
        XCTAssertEqual(outcome, .cancelled)
        XCTAssertEqual(recordedOutcomes, [.cancelled])
        XCTAssertFalse(runner.isRunning)
    }

    @MainActor
    func testConcurrentCallersCoalesceSingleFlightAndInvokeOnCompleteOnce() async {
        let runner = SingleFlightSyncRunner()
        let gate = FetchGate()
        var onCompleteCalls = 0

        let first = Task { @MainActor in
            await runner.run(
                generation: 1,
                operation: {
                    await gate.enter()
                    return Dashboard()
                },
                onComplete: { _ in
                    onCompleteCalls += 1
                }
            )
        }
        await gate.waitUntilStarted()

        let second = Task { @MainActor in
            await runner.run(
                generation: 1,
                operation: {
                    await gate.enter()
                    return Dashboard()
                },
                onComplete: { _ in
                    onCompleteCalls += 1
                }
            )
        }

        await gate.release()
        let firstOutcome = await first.value
        let secondOutcome = await second.value
        let totalFetches = await gate.callCount

        XCTAssertEqual(firstOutcome, .synced(Dashboard()))
        XCTAssertEqual(secondOutcome, .synced(Dashboard()))
        XCTAssertEqual(totalFetches, 1)
        XCTAssertEqual(onCompleteCalls, 1)
    }

    func testHubClientPreservesURLErrorCancelledAsCancellationError() async {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [CancelledURLProtocol.self]
        let client = HubClient(configuration: config)
        let creds = HubCredentials(
            origin: "https://cancelled-test.example.com",
            deviceId: "dev1",
            token: "tok",
            deviceName: "Test iPhone"
        )

        do {
            try await client.verifySession(creds)
            XCTFail("Expected CancellationError")
        } catch is CancellationError {
            // Expected: URLError(.cancelled) must NOT be wrapped into HubClientError.network.
        } catch {
            XCTFail("Expected CancellationError, got \(error)")
        }

        do {
            _ = try await client.fetchDashboard(creds)
            XCTFail("Expected CancellationError")
        } catch is CancellationError {
            // Expected
        } catch {
            XCTFail("Expected CancellationError, got \(error)")
        }
    }

    func testHubClientBuildRequestEncodesPlusSignInRFC3339Query() throws {
        let client = HubClient()
        let req = try client.buildRequest(
            origin: "https://hub.example.com",
            path: "/api/super/tasks/completed",
            token: "tok",
            query: [
                "from": "2026-12-09T00:00:00+08:00",
                "to": "2026-12-10T00:00:00+08:00"
            ]
        )
        let query = req.url?.query ?? ""
        XCTAssertTrue(query.contains("from=2026-12-09T00:00:00%2B08:00"), "Unexpected query: \(query)")
        XCTAssertTrue(query.contains("to=2026-12-10T00:00:00%2B08:00"), "Unexpected query: \(query)")
        XCTAssertFalse(query.contains("+"), "Query must not contain raw '+': \(query)")
    }

    func testHubClientIsCancellationErrorClassifiesAllCancellationTypes() {
        XCTAssertTrue(HubClient.isCancellationError(CancellationError()))
        XCTAssertTrue(HubClient.isCancellationError(URLError(.cancelled)))
        XCTAssertTrue(HubClient.isCancellationError(NSError(domain: NSURLErrorDomain, code: NSURLErrorCancelled)))
        XCTAssertFalse(HubClient.isCancellationError(URLError(.notConnectedToInternet)))
        XCTAssertFalse(HubClient.isCancellationError(HubClientError.network("offline")))
        XCTAssertFalse(HubClient.isCancellationError(HubClientError.httpStatus(500)))
    }
}
