import SwiftUI
import DuomuCore

struct ReplySheetView: View {
    @Environment(\.colorScheme) private var colorScheme
    let decision: PendingDecision
    let phase: DecisionPhase?
    let onCancel: () -> Void
    let onSend: (String) async -> DecisionResult

    @State private var draft: String = ""
    @State private var isSubmitting: Bool = false
    @State private var inlineError: String?
    @FocusState private var isEditorFocused: Bool

    var body: some View {
        let palette = DuomuPalette.forScheme(colorScheme)
        let busy = isSubmitting || phase != nil
        let sendTitle: String = {
            if phase == .submitting { return String(localized: "decision.phase.submitting", defaultValue: "提交中…") }
            if phase == .checking || busy { return String(localized: "decision.phase.checking", defaultValue: "核对中…") }
            return String(localized: "decision.reply.send", defaultValue: "发送")
        }()

        NavigationStack {
            VStack(alignment: .leading, spacing: 12) {
                HStack(alignment: .top, spacing: 10) {
                    RoundedRectangle(cornerRadius: 2)
                        .fill(palette.line2)
                        .frame(width: 3)
                    Text(ChoiceLabels.cleanDecisionSummary(decision.summary))
                        .font(.subheadline)
                        .foregroundStyle(palette.fg2)
                        .lineLimit(4)
                }
                .fixedSize(horizontal: false, vertical: true)

                ZStack(alignment: .topLeading) {
                    if draft.isEmpty {
                        Text(String(localized: "decision.reply.placeholder", defaultValue: "输入你的处理意见或说明…"))
                            .font(.body)
                            .foregroundStyle(palette.fg4)
                            .padding(.top, 10)
                            .padding(.leading, 8)
                    }
                    TextEditor(text: $draft)
                        .font(.body)
                        .foregroundStyle(palette.fg)
                        .scrollContentBackground(.hidden)
                        .focused($isEditorFocused)
                        .frame(minHeight: 110, maxHeight: 180)
                        .padding(4)
                }
                .background(palette.bg, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).stroke(palette.fg, lineWidth: 1.5))

                if let inlineError {
                    Text(inlineError)
                        .font(.footnote)
                        .foregroundStyle(palette.attn)
                }

                Spacer(minLength: 0)
            }
            .padding(16)
            .background(palette.bg2.ignoresSafeArea())
            .navigationTitle(String(localized: "decision.reply.title", defaultValue: "自定义回复"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(String(localized: "common.cancel", defaultValue: "取消")) {
                        if !busy { onCancel() }
                    }
                    .disabled(busy)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(sendTitle) {
                        submit()
                    }
                    .fontWeight(.semibold)
                    .disabled(busy || draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .onAppear {
                isEditorFocused = true
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        .interactiveDismissDisabled(busy)
    }

    private func submit() {
        let trimmed = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !isSubmitting else { return }
        isSubmitting = true
        inlineError = nil
        Task {
            defer { isSubmitting = false }
            let result = await onSend(trimmed)
            if result.isSettled {
                onCancel()
            } else if result != .inFlight {
                inlineError = String(localized: "decision.reply.retry", defaultValue: "提交未确认，请检查状态后重试。")
            }
        }
    }
}
