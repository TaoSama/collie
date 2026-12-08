import XCTest
@testable import DuomuCore

final class SSEParserTests: XCTestCase {
    func testParsesSuperStateAndPingEvents() throws {
        var parser = SSEParser()
        let ping = try parser.feedLine(": keepalive")
        XCTAssertEqual(ping?.type, "ping")

        XCTAssertNil(try parser.feedLine("event: super"))
        XCTAssertNil(try parser.feedLine("data: {\"pending\":[]}"))
        let superEvent = try parser.feedLine("")
        XCTAssertEqual(superEvent?.type, "super")
        XCTAssertNotNil(superEvent?.jsonObject()?["pending"])

        XCTAssertNil(try parser.feedLine("event: tasks-version"))
        XCTAssertNil(try parser.feedLine("data: \"v42\""))
        let tasksVer = try parser.feedLine("")
        XCTAssertEqual(tasksVer?.type, "tasks-version")
        XCTAssertEqual(tasksVer?.rawData, "v42")
    }

    func testSessionLifecycleValidatesNumericVersion() throws {
        var parser = SSEParser()
        _ = try parser.feedLine("event: session-lifecycle")
        _ = try parser.feedLine("data: 109")
        let valid = try parser.feedLine("")
        XCTAssertEqual(valid?.type, "session-lifecycle")

        _ = try parser.feedLine("event: session-lifecycle")
        _ = try parser.feedLine("data: not-a-number")
        XCTAssertThrowsError(try parser.feedLine(""))
    }

    func testNegotiatedIdleTimeout() {
        XCTAssertEqual(SSEParser.idleTimeoutSeconds(heartbeatHeader: nil), 25)
        XCTAssertEqual(SSEParser.idleTimeoutSeconds(heartbeatHeader: "10"), 15)
        XCTAssertEqual(SSEParser.idleTimeoutSeconds(heartbeatHeader: "25"), 25)
    }
}
