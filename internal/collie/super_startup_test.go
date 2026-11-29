package collie

import "testing"

func TestStartupChatWindow(t *testing.T) {
	entries := make([]*Entry, 40)
	for i := range entries {
		entries[i] = &Entry{Role: "event", Thread: mainThread}
	}

	// A recent main-chat message fits without extending the window.
	entries[20].Role = "user"
	if start := startupChatStart(entries); start != 16 {
		t.Fatalf("recent message: start = %d, want 16", start)
	}

	// Task chatter and deleted messages must not push the last message out.
	entries[6].Role = "collie"
	entries[20].Removed = true
	entries[35].Role = "user"
	entries[35].Thread = "chat:other"
	if start := startupChatStart(entries); start != 6 {
		t.Fatalf("older main-chat message: start = %d, want 6", start)
	}

	if start := startupChatStart(entries[:10]); start != 0 {
		t.Fatalf("short conversation: start = %d, want 0", start)
	}
}
