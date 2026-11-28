package collie

import (
	"slices"
	"strings"
	"testing"
)

func TestClaudeEffortPickerRequiresSessionKey(t *testing.T) {
	slider := `❯ /effort

────────────────────────────────────────────────────────────────────────────────────────────────────
  Effort

                   Faster                             Smarter
                   ──────────▲───────────────────────────────      Ultracode  off
                   low     medium     high     xhigh      max      Tab to toggle

`
	for _, hint := range []string{
		"←/→ to adjust · Enter to confirm · s for this session only · Esc to cancel",
		"←/→ to adjust · s to use this session only · Enter to save · Esc to cancel",
	} {
		levels, selection := claudeEffortPicker(slider + "  " + hint + "\n\n")
		if !slices.Equal(levels, allEfforts) || selection != 1 {
			t.Fatalf("picker for %q: %v, %d", hint, levels, selection)
		}
	}
	for _, hint := range []string{
		"←/→ to adjust · Enter to save · Esc to cancel",
		"←/→ to adjust · s to use this session only · Enter to save ·\nEsc to cancel",
	} {
		if levels, _ := claudeEffortPicker(slider + hint); levels != nil {
			t.Errorf("accepted unrecognized picker %q", hint)
		}
	}
}

func TestClaudeEffortReceiptUsesLatestCommand(t *testing.T) {
	const (
		prompt = "\n──────────────────\n❯\u00a0\n──────────────────\n  ◐ medium · /effort\n"
		saved  = "❯ /effort\n  ⎿  Set effort level to high (this session only): Comprehensive implementation"
	)
	if !claudeEffortDialog("\n  Effort\n\n←/→ to adjust · s to use this session only ·\n  Enter to save · Esc to cancel") {
		t.Fatal("wrapped effort picker was not recognized")
	}
	if claudeEffortDialog("\n  Effort\n\nEnter to confirm · Esc to cancel") {
		t.Fatal("a regular confirmation was classified as an effort picker")
	}
	if effort, err := claudeEffortReceipt(saved + prompt); effort != "high" || err != nil {
		t.Fatalf("effort = %q, err = %v", effort, err)
	}
	locked := saved + "\n❯ /effort\n  ⎿  CLAUDE_CODE_EFFORT_LEVEL=low overrides this session — clear it and medium takes over"
	if effort, err := claudeEffortReceipt(locked + prompt); effort != "" || err == nil || !strings.Contains(err.Error(), "锁定") {
		t.Fatalf("locked effort = %q, err = %v", effort, err)
	}
	if effort, err := claudeEffortReceipt(saved + "\n❯ /effort\n  ⎿  Cancelled" + prompt); effort != "" || err != nil {
		t.Fatalf("stale effort = %q, err = %v", effort, err)
	}
	_, input, ok := claudeEffortPrompt(strings.Replace(prompt, "❯\u00a0", "❯\u00a0\n   draft", 1))
	if !ok || input == "❯" {
		t.Fatal("multiline draft was read as an empty prompt")
	}
}
