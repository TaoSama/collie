import XCTest
@testable import DuomuCore

final class HubOriginTests: XCTestCase {
    func testCanonicalOriginValidatesHTTPSAndNormalizes() throws {
        XCTAssertEqual(try HubOrigin.canonicalOrigin("https://Hub.Example.ORG/"), "https://hub.example.org")
        XCTAssertEqual(try HubOrigin.canonicalOrigin("https://hub.example.org:443"), "https://hub.example.org")
        XCTAssertEqual(try HubOrigin.canonicalOrigin("https://hub.example.org:8443/"), "https://hub.example.org:8443")
    }

    func testCanonicalOriginRejectsInvalidInputs() {
        XCTAssertThrowsError(try HubOrigin.canonicalOrigin("http://hub.example.org"))
        XCTAssertThrowsError(try HubOrigin.canonicalOrigin("https://user:pass@hub.example.org"))
        XCTAssertThrowsError(try HubOrigin.canonicalOrigin("https://hub.example.org/subpath"))
        XCTAssertThrowsError(try HubOrigin.canonicalOrigin("https://hub.example.org/?foo=1"))
        XCTAssertThrowsError(try HubOrigin.canonicalOrigin("not-a-url"))
    }

    func testParsePairingLinkExtractsOriginAndUppercasedCode() throws {
        let parsed = try HubOrigin.parsePairingLink("https://hub.example.org/?pair=k8m2-9qxp")
        XCTAssertEqual(parsed.origin, "https://hub.example.org")
        XCTAssertEqual(parsed.code, "K8M2-9QXP")
    }

    func testParseManualSupportsDirectURLAndLinkFallback() throws {
        let manual = try HubOrigin.parseManual(origin: "https://hub.example.org:8443", code: "ab12-cd34")
        XCTAssertEqual(manual.origin, "https://hub.example.org:8443")
        XCTAssertEqual(manual.code, "AB12-CD34")

        let link = try HubOrigin.parseManual(origin: "https://hub.example.org/?pair=xy99", code: "")
        XCTAssertEqual(link.origin, "https://hub.example.org")
        XCTAssertEqual(link.code, "XY99")
    }

    func testDeviceIDAndTokenValidation() {
        XCTAssertTrue(HubOrigin.isValidDeviceID("dev-abc-123"))
        XCTAssertFalse(HubOrigin.isValidDeviceID("../bad"))
        XCTAssertTrue(HubOrigin.isValidBearerToken("tok_ABC123-xyz"))
        XCTAssertFalse(HubOrigin.isValidBearerToken("tok with space"))
        XCTAssertFalse(HubOrigin.isValidBearerToken(""))
    }
}
