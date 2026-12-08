import XCTest
@testable import DuomuCore

final class DecisionActionsTests: XCTestCase {
    func testCheckAndOptionsCapabilities() {
        let ackItem = PendingDecision(id: "e1", summary: "检查完成", check: true, options: [])
        XCTAssertTrue(ackItem.canAcknowledge)
        XCTAssertFalse(ackItem.canWriteReply)
        XCTAssertFalse(ackItem.canDelegateToCollie)

        let optItem = PendingDecision(id: "e2", summary: "选择方案", check: false, options: ["方案 A", "方案 B", "方案 C"])
        XCTAssertFalse(optItem.canAcknowledge)
        XCTAssertEqual(optItem.nativeChoices.count, 3)
        XCTAssertTrue(optItem.canWriteReply)
        XCTAssertTrue(optItem.canDelegateToCollie)

        let dupDelegate = PendingDecision(id: "e3", summary: "选择", options: ["立即发布", "交给 Collie 决定"])
        XCTAssertTrue(dupDelegate.canWriteReply)
        XCTAssertFalse(dupDelegate.canDelegateToCollie)

        let reqChoice = PendingDecision(id: "e4", summary: "必选", options: ["同意", "拒绝"], requireChoice: true)
        XCTAssertFalse(reqChoice.canWriteReply)
        XCTAssertFalse(reqChoice.canDelegateToCollie)
    }

    func testChoiceLabelShapingAndDistinctFallback() {
        XCTAssertEqual(ChoiceLabels.shortChoiceLabel("B 一期：任务面板加目标（推荐）"), "任务面板加目标")
        let distinct = ChoiceLabels.distinctChoiceLabels(["A：保留（推荐）", "B：保留"], ackFallback: "已看")
        XCTAssertEqual(distinct, ["A：保留", "B：保留"])
        XCTAssertEqual(
            ChoiceLabels.decisionHeadline(summary: "迁移策略三选一，推荐先升主库 | 选项 | 风险", taskTitle: "t", task: "w"),
            "迁移策略三选一"
        )
    }

    func testCheckProtocolFreshAndReconcile() async throws {
        actor ChoiceBox {
            var value: String?
            func set(_ v: String?) { value = v }
        }
        let submitted = ChoiceBox()
        let protocolRunner = CheckProtocol(
            readDecision: { id in
                ["id": id, "status": "open", "kind": "options", "options": ["先升主库", "仅做预演"]]
            },
            refreshPending: { _ in nil },
            postDecision: { action in
                await submitted.set(action.choice)
                return true
            },
            isCurrent: { true }
        )

        let result = try await protocolRunner.run(action: .choose(id: "e10", option: "先升主库"), fresh: true)
        XCTAssertEqual(result, .chosen)
        let capturedChoice = await submitted.value
        XCTAssertEqual(capturedChoice, "先升主库")

        let closedRunner = CheckProtocol(
            readDecision: { id in ["id": id, "status": "closed"] },
            refreshPending: { _ in nil },
            postDecision: { _ in true },
            isCurrent: { true }
        )
        let closedResult = try await closedRunner.run(action: .acknowledge(id: "e10"), fresh: true)
        XCTAssertEqual(closedResult, .alreadyClosed)
    }
}
