package collie

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWriteMessagesSQLiteBackfillPastRemovedAndEvents(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	sp := &Super{dir: dir, db: db, st: defaultState()}
	base := time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC)

	sp.mu.Lock()
	for turn := 1; turn <= 10; turn++ {
		sp.st.Entries = append(sp.st.Entries,
			&Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: fmt.Sprintf("历史提问-%02d", turn), At: base.Add(time.Duration(turn*2) * time.Minute)},
			&Entry{ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread, Text: fmt.Sprintf("历史回复-%02d", turn), At: base.Add(time.Duration(turn*2+1) * time.Minute)},
		)
	}
	for i := range 205 {
		sp.st.Entries = append(sp.st.Entries, &Entry{
			ID:      sp.st.nextID("e"),
			Role:    "user",
			Thread:  mainThread,
			Text:    fmt.Sprintf("已撤回噪声-%d", i),
			Removed: true,
			At:      base.Add(time.Duration(30+i) * time.Minute),
		})
	}
	for i := range 395 {
		sp.st.Entries = append(sp.st.Entries, &Entry{
			ID:     sp.st.nextID("e"),
			Role:   "event",
			Thread: mainThread,
			Text:   fmt.Sprintf("noise event %d", i),
			At:     base.Add(time.Duration(250+i) * time.Minute),
		})
	}
	sp.dirty = true
	sp.mu.Unlock()

	sp.flush()

	sp.ensureMemory()
	raw, err := os.ReadFile(filepath.Join(sp.memDir(), "messages.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)

	for turn := 1; turn <= 10; turn++ {
		for _, want := range []string{fmt.Sprintf("历史提问-%02d", turn), fmt.Sprintf("历史回复-%02d", turn)} {
			if !strings.Contains(got, want) {
				t.Fatalf("SQLite cursor backfill missed %q:\n%s", want, got)
			}
		}
	}
	if strings.Contains(got, "已撤回噪声") {
		t.Fatalf("removed entries leaked into messages.md:\n%s", got)
	}
}

func TestWriteMessagesSQLiteTrimBoundaryWithSideThreadNotice(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	sp := &Super{dir: dir, db: db, st: defaultState()}
	base := time.Date(2026, 12, 8, 13, 15, 0, 0, time.UTC)

	// Reproduces r2 P1-3: main-chat prompt -> side-thread notice -> main-chat unquoted reply,
	// followed by 9 complete Q&A turns + enough events so flush() trims ONLY the first prompt
	// out of memory while leaving 11 turns (1 side-thread + 10 main-chat) in memory.
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: "边界主聊天提问-被裁进库", At: base},
		&Entry{ID: sp.st.nextID("e"), Role: "collie", Thread: "t-side", Text: "侧线程通知-占第11轮", At: base.Add(time.Minute)},
		&Entry{ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread, Text: "边界主聊天答复", At: base.Add(2 * time.Minute)},
	)
	for turn := 1; turn <= 9; turn++ {
		sp.st.Entries = append(sp.st.Entries,
			&Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: fmt.Sprintf("后续提问-%02d", turn), At: base.Add(time.Duration(turn*2+5) * time.Minute)},
			&Entry{ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread, Text: fmt.Sprintf("后续回复-%02d", turn), At: base.Add(time.Duration(turn*2+6) * time.Minute)},
		)
	}
	// Total so far = 21 entries; add 580 events so total = 601 and keepEntries (600) trims ONLY e1.
	for i := range 580 {
		sp.st.Entries = append(sp.st.Entries, &Entry{
			ID:     sp.st.nextID("e"),
			Role:   "event",
			Thread: mainThread,
			Text:   fmt.Sprintf("filler event %d", i),
			At:     base.Add(time.Duration(40+i) * time.Minute),
		})
	}
	sp.dirty = true
	sp.mu.Unlock()

	sp.flush()

	sp.mu.Lock()
	if len(sp.st.Entries) != keepEntries || sp.st.Entries[0].Thread != "t-side" {
		sp.mu.Unlock()
		t.Fatalf("expected flush() to trim only e1 leaving t-side at index 0, got len=%d first=%+v", len(sp.st.Entries), sp.st.Entries[0])
	}
	sp.mu.Unlock()

	sp.ensureMemory()
	raw, err := os.ReadFile(filepath.Join(sp.memDir(), "messages.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)

	if !strings.Contains(got, "边界主聊天提问-被裁进库") || !strings.Contains(got, "边界主聊天答复") {
		t.Fatalf("expected trimmed main-chat prompt to be backfilled from SQLite despite 11 in-memory turns:\n%s", got)
	}
}

func TestWriteMessagesSQLiteCrossThreadQuoteNotPaired(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	sp := &Super{dir: dir, db: db, st: defaultState()}
	base := time.Date(2026, 12, 8, 13, 25, 0, 0, time.UTC)

	sp.mu.Lock()
	mainQ := &Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: "主聊天历史A", At: base}
	sp.st.Entries = append(sp.st.Entries, mainQ)
	for i := range 600 {
		sp.st.Entries = append(sp.st.Entries, &Entry{
			ID:     sp.st.nextID("e"),
			Role:   "event",
			Thread: mainThread,
			Text:   fmt.Sprintf("event %d", i),
			At:     base.Add(time.Duration(i+1) * time.Minute),
		})
	}
	for turn := 1; turn <= 9; turn++ {
		sp.st.Entries = append(sp.st.Entries,
			&Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: fmt.Sprintf("近提问-%02d", turn), At: base.Add(time.Duration(700+turn*2) * time.Minute)},
			&Entry{ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread, Text: fmt.Sprintf("近回复-%02d", turn), At: base.Add(time.Duration(700+turn*2+1) * time.Minute)},
		)
	}
	sp.st.Entries = append(sp.st.Entries, &Entry{
		ID:     sp.st.nextID("e"),
		Role:   "collie",
		Thread: "t-side",
		Text:   "侧线程跨线程引用历史A",
		At:     base.Add(800 * time.Minute),
		Re:     &Quote{Entry: mainQ.ID, Who: "你", Text: "主聊天历史A"},
	})
	sp.dirty = true
	sp.mu.Unlock()
	sp.flush()

	sp.mu.Lock()
	snap := sp.snapshotForMessagesLocked()
	sp.mu.Unlock()

	turns, err := collectConversationTurns(snap, recentMessages)
	if err != nil {
		t.Fatal(err)
	}
	last := turns[len(turns)-1]
	if last.Collie == nil || last.Collie.Thread != "t-side" || len(last.Users) != 0 {
		t.Fatalf("SQLite PK lookup must not pair cross-thread mainQ into t-side reply, got %+v", last)
	}
}

func TestWriteMessagesSQLiteInMemoryRemovalShadowing(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	sp := &Super{dir: dir, db: db, st: defaultState()}
	base := time.Date(2026, 12, 8, 13, 30, 0, 0, time.UTC)

	sp.mu.Lock()
	for turn := 1; turn <= 10; turn++ {
		sp.st.Entries = append(sp.st.Entries,
			&Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: fmt.Sprintf("旧提问-%02d", turn), At: base.Add(time.Duration(turn*2) * time.Minute)},
			&Entry{ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread, Text: fmt.Sprintf("旧回复-%02d", turn), At: base.Add(time.Duration(turn*2+1) * time.Minute)},
		)
	}
	removedEntry := &Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: "刚撤回未落盘", At: base.Add(40 * time.Minute)}
	sp.st.Entries = append(sp.st.Entries,
		removedEntry,
		&Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: "最新内存提问", At: base.Add(41 * time.Minute)},
		&Entry{ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread, Text: "最新内存回复", At: base.Add(42 * time.Minute)},
	)
	sp.dirty = true
	sp.mu.Unlock()
	sp.flush()

	sp.mu.Lock()
	sp.st.Entries = append([]*Entry(nil), sp.st.Entries[len(sp.st.Entries)-3:]...)
	sp.st.Entries[0].Removed = true
	sp.mu.Unlock()

	sp.ensureMemory()
	raw, err := os.ReadFile(filepath.Join(sp.memDir(), "messages.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)

	if strings.Contains(got, "刚撤回未落盘") {
		t.Fatalf("in-memory Removed entry was resurrected from SQLite:\n%s", got)
	}
	if strings.Contains(got, "旧提问-01") || !strings.Contains(got, "旧提问-02") || !strings.Contains(got, "最新内存回复") {
		t.Fatalf("unexpected 10-turn window across memory+SQLite:\n%s", got)
	}
}

func TestWriteMessagesSQLiteIndexPlanAndErrorPreservesSnapshot(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}

	rows, err := db.Query("EXPLAIN QUERY PLAN "+recentConvPageQuery, int64(1000), recentMessagesSQLPage)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	var details []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			rows.Close()
			db.Close()
			t.Fatal(err)
		}
		details = append(details, detail)
	}
	rows.Close()
	plan := strings.Join(details, "\n")
	if !strings.Contains(plan, "USING INDEX entries_conv_n") {
		db.Close()
		t.Fatalf("expected query plan to use partial index entries_conv_n, got:\n%s", plan)
	}
	if strings.Contains(plan, "TEMP B-TREE") {
		db.Close()
		t.Fatalf("expected no TEMP B-TREE in query plan, got:\n%s", plan)
	}

	sp := &Super{dir: dir, db: db, st: defaultState()}
	base := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	sp.mu.Lock()
	sp.st.Entries = []*Entry{
		{ID: "e1", Role: "user", Thread: mainThread, Text: "保留下来的有效对话", At: base},
		{ID: "e2", Role: "collie", Thread: mainThread, Text: "保留下来的有效回复", At: base.Add(time.Minute)},
	}
	sp.mu.Unlock()
	sp.ensureMemory()
	msgPath := filepath.Join(sp.memDir(), "messages.md")
	before, err := os.ReadFile(msgPath)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}

	db.Close()
	sp.mu.Lock()
	sp.st.Entries = nil
	sp.mu.Unlock()
	sp.writeMessages()

	after, err := os.ReadFile(msgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("expected existing messages.md to be preserved on DB error;\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestWriteMessagesConcurrentSafety(t *testing.T) {
	sp := newRouterTestSuper(t, newFakeHerdr(t))
	base := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	sp.mu.Lock()
	sp.st.Entries = []*Entry{
		{ID: "e1", Role: "user", Thread: mainThread, Text: "并发测试提问", At: base},
		{ID: "e2", Role: "collie", Thread: mainThread, Text: "并发测试回复", At: base.Add(time.Minute)},
	}
	sp.mu.Unlock()
	sp.ensureMemory()

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 10 {
				sp.writeMessages()
			}
		})
	}
	wg.Wait()

	raw, err := os.ReadFile(filepath.Join(sp.memDir(), "messages.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "并发测试提问") || !strings.Contains(string(raw), "并发测试回复") {
		t.Fatalf("unexpected concurrent output:\n%s", raw)
	}
}
