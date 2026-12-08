import XCTest
@testable import DuomuCore

final class RoutesAndDemoTests: XCTestCase {
    func testRouteValidationAndDeepLinks() throws {
        let decisionRoute = try XCTUnwrap(DuomuRoutes.decision("e123"))
        XCTAssertEqual(decisionRoute, "#/d/e123")
        XCTAssertTrue(DuomuRoutes.isValid(decisionRoute))
        XCTAssertFalse(DuomuRoutes.isValid("#/d/invalid"))
        XCTAssertFalse(DuomuRoutes.isValid("#/auto/memory?file=../etc/passwd"))

        let deepURL = try XCTUnwrap(DuomuRoutes.deepLinkURL(route: decisionRoute))
        XCTAssertEqual(DuomuRoutes.parseDeepLink(deepURL), decisionRoute)

        let webURL = try XCTUnwrap(DuomuRoutes.webURL(origin: "https://hub.example.org", route: decisionRoute))
        XCTAssertEqual(webURL.absoluteString, "https://hub.example.org/#/d/e123")
    }

    func testDemoHubClientResolvesAndResetsDecisions() async throws {
        let demo = DemoHubClient()
        let initial = try await demo.fetchDashboard(DemoHubClient.demoCredentials)
        XCTAssertEqual(initial.pending.count, 2)
        XCTAssertEqual(initial.blocked.count, 1)

        try await demo.submitDecision(DemoHubClient.demoCredentials, id: "e1002", choice: nil, reply: nil)
        let afterAck = try await demo.fetchDashboard(DemoHubClient.demoCredentials)
        XCTAssertEqual(afterAck.pending.count, 1)

        demo.reset()
        let restored = try await demo.fetchDashboard(DemoHubClient.demoCredentials)
        XCTAssertEqual(restored.pending.count, 2)
    }

    func testSnapshotProjectionProjectsCoreFeeds() {
        let now = Date()
        let superView: [String: Any] = [
            "pending": [
                ["id": "e50", "summary": "确认发布", "task": "release", "check": true, "at": ISO8601DateFormatter().string(from: now)]
            ],
            "workers": [],
            "leaders": [],
            "workbench": true
        ]
        let state: [String: Any] = [
            "ok": true,
            "agents": [],
            "machines": [
                ["id": "hub", "name": "hub-primary", "local": true, "online": true]
            ]
        ]
        let dashboard = SnapshotProjection.project(
            superView: superView,
            state: state,
            lastGoodState: state,
            pendingFetchedAt: now,
            stateFetchedAt: now,
            now: now
        )
        XCTAssertEqual(dashboard.pending.count, 1)
        XCTAssertEqual(dashboard.pending.first?.id, "e50")
        XCTAssertEqual(dashboard.nodes.count, 1)
        XCTAssertTrue(dashboard.nodes.first?.online == true)
    }
}
