import Foundation
import XCTest
@testable import DuomuCore

final class SSEParserTests: XCTestCase {
    private final class MockSSEURLProtocol: URLProtocol {
        private static let lock = NSLock()
        private static var chunks: [Data] = []

        static func setChunks(_ next: [Data]) {
            lock.withLock { chunks = next }
        }

        private static func currentChunks() -> [Data] {
            lock.withLock { chunks }
        }

        override class func canInit(with request: URLRequest) -> Bool {
            request.url?.path == "/api/events"
        }

        override class func canonicalRequest(for request: URLRequest) -> URLRequest {
            request
        }

        override func startLoading() {
            guard let url = request.url,
                  let response = HTTPURLResponse(
                      url: url,
                      statusCode: 200,
                      httpVersion: "HTTP/1.1",
                      headerFields: ["Content-Type": "text/event-stream; charset=utf-8"]
                  )
            else {
                client?.urlProtocol(self, didFailWithError: URLError(.badServerResponse))
                return
            }
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            for chunk in Self.currentChunks() {
                client?.urlProtocol(self, didLoad: chunk)
            }
            client?.urlProtocolDidFinishLoading(self)
        }

        override func stopLoading() {}
    }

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

    func testFeedBytesPreservesBlankLinesAndArbitraryUTF8ChunkBoundaries() throws {
        let stream = [
            ": keepalive",
            "event: super",
            "data: {\"summary\":\"中文确认\"}",
            "",
            "event: state",
            "data: {\"panes\":[]}",
            "",
            ""
        ].joined(separator: "\n")

        var parser = SSEParser()
        let bytes = Array(stream.utf8)
        var events: [HubSSEEvent] = []
        // Feed 3 bytes at a time to split multi-byte UTF-8 characters and blank-line delimiters.
        for start in stride(from: 0, to: bytes.count, by: 3) {
            let end = min(start + 3, bytes.count)
            events.append(contentsOf: try parser.feedBytes(bytes[start..<end]))
        }

        XCTAssertEqual(events.count, 3)
        XCTAssertEqual(events[0], HubSSEEvent(type: "ping", rawData: "{}"))
        XCTAssertEqual(events[1].type, "super")
        XCTAssertEqual(events[1].jsonObject()?["summary"] as? String, "中文确认")
        XCTAssertEqual(events[2].type, "state")
        XCTAssertEqual(events[2].rawData, "{\"panes\":[]}")
    }

    func testFeedBytesHandlesCRLFAndBareCRWithoutDroppingOrDuplicatingFrames() throws {
        let crlfPart = [
            ": ping",
            "event: super",
            "data: {\"a\":1}",
            "",
            "event: tasks-version",
            "data: \"v7\"",
            "",
            ""
        ].joined(separator: "\r\n")
        let crPart = [
            "event: session-lifecycle",
            "data: 88",
            "",
            ""
        ].joined(separator: "\r")
        let crlfStream = crlfPart + crPart

        var parser = SSEParser()
        let events = try parser.feedBytes(crlfStream.utf8)

        XCTAssertEqual(events.count, 4)
        XCTAssertEqual(events[0], HubSSEEvent(type: "ping", rawData: "{}"))
        XCTAssertEqual(events[1], HubSSEEvent(type: "super", rawData: "{\"a\":1}"))
        XCTAssertEqual(events[2], HubSSEEvent(type: "tasks-version", rawData: "v7"))
        XCTAssertEqual(events[3], HubSSEEvent(type: "session-lifecycle", rawData: "{\"version\":88}"))
    }

    func testFeedBytesJoinsMultilineDataAndStripsLeadingBOM() throws {
        let stream = [
            "\u{FEFF}event: super",
            "data: {",
            "data:   \"pending\": [{\"id\": \"e1\"}],",
            "data:   \"note\": \"multi\"",
            "data: }",
            "",
            ""
        ].joined(separator: "\r\n")

        var parser = SSEParser()
        let events = try parser.feedBytes(stream.utf8)

        XCTAssertEqual(events.count, 1)
        XCTAssertEqual(events[0].type, "super")
        XCTAssertEqual(events[0].rawData, "{\n  \"pending\": [{\"id\": \"e1\"}],\n  \"note\": \"multi\"\n}")
        XCTAssertEqual(events[0].jsonObject()?["note"] as? String, "multi")
    }

    func testFeedBytesRejectsOversizedLineWithoutNewline() {
        var parser = SSEParser()
        let oversized = [UInt8](repeating: UInt8(ascii: "a"), count: SSEParser.maxEventLength + 65)
        XCTAssertThrowsError(try parser.feedBytes(oversized)) { error in
            XCTAssertEqual(error as? SSEParserError, .eventTooLarge)
        }
    }

    func testHubClientEventStreamDispatchesFramesWithBlankLineDelimiters() async throws {
        let chunk1Text = [
            ": keepalive",
            "event: super",
            "data: {\"pending\":[",
            "data: {\"id\":\"d1\"}",
            "data: ]}",
            "",
            ""
        ].joined(separator: "\r\n")
        let chunk2Text = [
            "event: state",
            "data: {\"panes\":[]}",
            "",
            "event: tasks-version",
            "data: \"rev-9\"",
            "",
            ""
        ].joined(separator: "\n")
        let chunk1 = Data(chunk1Text.utf8)
        let chunk2 = Data(chunk2Text.utf8)
        MockSSEURLProtocol.setChunks([chunk1, chunk2])
        defer { MockSSEURLProtocol.setChunks([]) }

        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [MockSSEURLProtocol.self]
        let client = HubClient(configuration: config)
        let creds = HubCredentials(
            origin: "https://hub.example.com",
            deviceId: "dev-sse-1",
            token: "tok-sse-12345678",
            deviceName: "Test iPhone"
        )

        var received: [HubSSEEvent] = []
        for try await event in client.eventStream(creds) {
            received.append(event)
        }

        XCTAssertEqual(received.count, 4)
        XCTAssertEqual(received[0], HubSSEEvent(type: "ping", rawData: "{}"))
        XCTAssertEqual(received[1].type, "super")
        XCTAssertEqual((received[1].jsonObject()?["pending"] as? [[String: Any]])?.first?["id"] as? String, "d1")
        XCTAssertEqual(received[2], HubSSEEvent(type: "state", rawData: "{\"panes\":[]}"))
        XCTAssertEqual(received[3], HubSSEEvent(type: "tasks-version", rawData: "rev-9"))
    }
}
