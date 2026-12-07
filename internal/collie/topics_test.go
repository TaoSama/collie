package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func readTopicsGolden(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(topicsGoldenDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func setTopics(sp *Super, on bool) {
	sp.mu.Lock()
	sp.st.Settings.TopicsGoals = on
	sp.mu.Unlock()
}

// giveTopics puts saved topics on the fixture, as if the setting had been on.
func giveTopics(sp *Super) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for _, e := range sp.st.Entries {
		if e.Thread == mainThread {
			e.Topic = "话题目标"
		}
	}
	sp.st.Workers["okr-w"].Topic = "话题目标"
}

// Off, every prompt is byte for byte what the code before the setting wrote,
// with or without topics saved while it was on.
func TestTopicsOffPromptsMatchMain(t *testing.T) {
	for _, saved := range []bool{false, true} {
		sp := topicsGoldenSuper(t)
		if saved {
			giveTopics(sp)
		}
		got := topicsGoldenOutputs(t, sp)
		if len(got) != 11 {
			t.Fatalf("rendered %d outputs", len(got))
		}
		for name, body := range got {
			if want := readTopicsGolden(t, name); body != want {
				t.Errorf("saved topics %v: %s differs from main\n--- got\n%s\n--- want\n%s", saved, name, body, want)
			}
		}
	}
	// The fixture's dates age out of the 24h active topics window; recent
	// topics saved while on must still stay out of messages.md while off.
	sp := topicsGoldenSuper(t)
	giveTopics(sp)
	sp.mu.Lock()
	for _, e := range sp.st.Entries {
		e.At = time.Now().Add(-time.Minute)
	}
	sp.mu.Unlock()
	sp.ensureMemory() // writes messages.md
	b, err := os.ReadFile(filepath.Join(sp.memDir(), "messages.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "Active topics") || strings.Contains(string(b), "[topic:") {
		t.Fatalf("off, recent saved topics reached messages.md:\n%s", b)
	}
}

// On, the prompts are main's plus the topics pieces, and nothing else changes.
func TestTopicsOnPromptsAddOnlyTheirPieces(t *testing.T) {
	sp := topicsGoldenSuper(t)
	giveTopics(sp)
	now := time.Now()
	sp.mu.Lock()
	for i, e := range sp.st.Entries { // recent, for the active topics line
		e.At = now.Add(time.Duration(i-len(sp.st.Entries)) * time.Minute)
	}
	sp.st.Entries[5].Topic = "另一件事"
	sp.st.Entries[5].Thread = mainThread
	sp.mu.Unlock()
	setTopics(sp, true)
	got := topicsGoldenOutputs(t, sp)

	piece := strings.ReplaceAll(routerTopicsDoc, "{{BIN}}", "collie")
	for _, name := range []string{"router.md", "router_wb.md"} {
		if strings.Count(got[name], piece) != 1 || strings.Contains(got[name], "{{") {
			t.Fatalf("%s lacks the topics manual or has a placeholder left", name)
		}
		if strings.Replace(got[name], piece, "", 1) != readTopicsGolden(t, name) {
			t.Fatalf("%s changed beyond the topics manual", name)
		}
	}
	mustInclude(t, got["router.md"], "reply --topic", "spawn --topic", "memory/okr.md", "（话题：TITLE）", "okr-done.md")

	messages := got["messages.md"]
	mustInclude(t, messages, "[chat:main] [topic: 话题目标] 好的，派 okr-w 去做", "[chat:main] [topic: 另一件事] 另一件事",
		"\nActive topics (last 24h, newest first; reuse verbatim): 另一件事 | 话题目标\n")

	mustInclude(t, got["delivery_single.txt"], "#t1 · chat:main · chat · [topic: 话题目标] · ")
	mustInclude(t, got["delivery_worker.txt"], "#t2 · chat:main · worker · from okr-w · [topic: 话题目标] · ")
	if strings.Count(got["delivery_batch.txt"], "[topic: ") != 2 || strings.Contains(got["delivery_batch.txt"], "t-other · webhook:ci · [topic") {
		t.Fatalf("batch topics:\n%s", got["delivery_batch.txt"])
	}
	for _, name := range []string{"delivery_single.txt", "delivery_worker.txt", "delivery_batch.txt"} {
		if strings.ReplaceAll(got[name], " · [topic: 话题目标]", "") != readTopicsGolden(t, name) {
			t.Fatalf("%s changed beyond the topic tag", name)
		}
	}
	if got["delivery_to_worker.txt"] != readTopicsGolden(t, "delivery_to_worker.txt") {
		t.Fatal("a worker's delivery has no topics")
	}

	for name, n := range map[string]string{"dream.txt": "7", "dream_wb.txt": "8"} {
		step := "\n" + strings.ReplaceAll(dreamParts["okr-step"], "{{N}}", n)
		if !strings.Contains(got[name], step+"\n\nThen write") || strings.Replace(got[name], step, "", 1) != readTopicsGolden(t, name) {
			t.Fatalf("%s: goals step %s missing or other text changed:\n%s", name, n, got[name])
		}
	}
	legacyStep := "\n" + strings.ReplaceAll(dreamParts["okr-step"], "{{N}}", "7")
	if !strings.Contains(got["dream_legacy.txt"], legacyStep) || strings.Replace(got["dream_legacy.txt"], legacyStep, "", 1) != readTopicsGolden(t, "dream_legacy.txt") {
		t.Fatalf("legacy dream: goals step missing or other text changed:\n%s", got["dream_legacy.txt"])
	}
}

func topicsAPI(t *testing.T, sp *Super) func(method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	sp.s.token = "test-tok"
	sp.s.web = fstest.MapFS{}
	mux := http.NewServeMux()
	sp.s.superRoutes(mux)
	return func(method, path string, body any) *httptest.ResponseRecorder {
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer test-tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
}

// Switching in either direction from the settings page rewrites the manual and
// asks a running Collie to read it again, without a restart.
func TestTopicsToggleRewritesManualAndAsksReread(t *testing.T) {
	sp := topicsGoldenSuper(t)
	call := topicsAPI(t, sp)
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatal(err)
	}
	sp.routerReadsFresh() // a session has read it
	manual := filepath.Join(sp.routerDir(), "ROUTER.md")
	messages := filepath.Join(sp.memDir(), "messages.md")
	toggle := func(on bool) *Trigger {
		t.Helper()
		sp.mu.Lock()
		ns := sp.st.Settings
		sp.mu.Unlock()
		ns.TopicsGoals = on
		if res := call("POST", "/api/super/settings", map[string]any{"settings": ns}); res.Code != http.StatusOK {
			t.Fatalf("settings: %d %s", res.Code, res.Body)
		}
		if !strings.Contains(call("GET", "/api/super/settings", nil).Body.String(), `"topics_goals":true`) == on {
			t.Fatal("settings do not report the switch")
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			sp.mu.Lock()
			trig := sp.rereadTrig
			sp.mu.Unlock()
			b, _ := os.ReadFile(manual)
			if trig != nil && strings.Contains(string(b), "spawn --topic") == on {
				return trig
			}
			if time.Now().After(deadline) {
				t.Fatalf("on=%v: manual not rewritten or no reread asked", on)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	trig := toggle(true)
	if trig.Status != "queued" || !strings.Contains(trig.Text, "ROUTER.md changed") {
		t.Fatalf("reread trigger: %+v", trig)
	}
	snap := sp.s.superState(context.Background())
	if !snap.TopicsGoals {
		t.Fatal("snapshot does not show the switch")
	}
	sp.routerReadsFresh() // Collie read the new manual
	giveTopics(sp)
	sp.writeMessages()
	if b, _ := os.ReadFile(messages); !strings.Contains(string(b), "[topic: 话题目标]") {
		t.Fatalf("messages.md while on:\n%s", b)
	}

	again := toggle(false)
	if again == trig || again.Status != "queued" {
		t.Fatal("switching off asks no fresh reread")
	}
	if b, _ := os.ReadFile(manual); string(b) != readTopicsGolden(t, "router.md") {
		t.Fatal("switched off, the manual is not main's")
	}
	if b, _ := os.ReadFile(messages); string(b) != readTopicsGolden(t, "messages.md") {
		t.Fatalf("switched off, messages.md is not main's:\n%s", b)
	}
	snap = sp.s.superState(context.Background())
	if snap.TopicsGoals || snap.Topics != nil {
		t.Fatal("switched off, the snapshot still shows topics")
	}
	// The data stays for when it is on again.
	sp.mu.Lock()
	kept := sp.st.Entries[0].Topic == "话题目标" && sp.st.Workers["okr-w"].Topic == "话题目标"
	sp.mu.Unlock()
	if !kept {
		t.Fatal("switching off dropped saved topics")
	}
	if res := call("GET", "/api/super/topic?name=话题目标", nil); res.Code != http.StatusNotFound {
		t.Fatalf("topic read while off: %d", res.Code)
	}
}

func TestTopicsFollowRepliesWorkersAndQuotes(t *testing.T) {
	for _, on := range []bool{true, false} {
		sp := topicsGoldenSuper(t)
		setTopics(sp, on)
		want := func(s string) string {
			if on {
				return s
			}
			return ""
		}
		// Collie names a topic answering the human: both are filed under it.
		e, _, err := sp.reply("", "收到", "e1", nil, false, nil, nil, "", "", "  话题\n目标 ")
		if err != nil {
			t.Fatal(err)
		}
		sp.mu.Lock()
		human := sp.memEntryLocked("e1").Topic
		sp.mu.Unlock()
		if e.Topic != want("话题 目标") || human != want("话题 目标") {
			t.Fatalf("on=%v: reply %q human %q", on, e.Topic, human)
		}
		// A reply without --topic to a message takes its topic.
		e2, _, _ := sp.reply("", "补充", e.ID, nil, false, nil, nil, "", "", "")
		// The human answering that message too.
		sp.mu.Lock()
		said, _, err := sp.sayLocked("好", e2.ID, "", "")
		sp.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if e2.Topic != want("话题 目标") || said.Topic != want("话题 目标") {
			t.Fatalf("on=%v: inherited %q / %q", on, e2.Topic, said.Topic)
		}

		// A worker spawned under a topic: its events carry it, and so does a
		// reply to its report.
		none := ""
		w, started, err := sp.Spawn(SpawnSpec{Kind: "claude", Cwd: "/", Task: "做目标页", Name: "goal-w", Alias: &none, Topic: "目标页"})
		if err != nil {
			t.Fatal(err)
		}
		<-started
		if err := sp.Report(context.Background(), "goal-w", "做完了"); err != nil {
			t.Fatal(err)
		}
		sp.mu.Lock()
		var spawned, reported *Entry
		for _, x := range sp.st.Entries {
			if x.Ref == "goal-w" && x.Tone == "spawn" {
				spawned = x
			}
			if x.Ref == "goal-w" && x.Tone == "done" {
				reported = x
			}
		}
		report := sp.st.Triggers[len(sp.st.Triggers)-1]
		wTopic := w.Topic
		sp.mu.Unlock()
		if wTopic != want("目标页") || spawned == nil || spawned.Topic != want("目标页") || reported == nil || reported.Topic != want("目标页") {
			t.Fatalf("on=%v: worker %q spawn %+v report %+v", on, wTopic, spawned, reported)
		}
		e3, _, _ := sp.reply("", "看过了", report.ID, nil, false, nil, nil, "", "", "")
		if e3.Topic != want("目标页") {
			t.Fatalf("on=%v: reply to a report has topic %q", on, e3.Topic)
		}
	}
}

func TestTopicsEmptyAndReadAPI(t *testing.T) {
	sp := topicsGoldenSuper(t)
	call := topicsAPI(t, sp)
	sp.mu.Lock()
	sp.st.Entries, sp.st.Workers = nil, map[string]*Worker{}
	sp.mu.Unlock()
	setTopics(sp, true)
	sp.ensureMemory()
	if b, _ := os.ReadFile(filepath.Join(sp.memDir(), "messages.md")); strings.Contains(string(b), "Active topics") {
		t.Fatal("no topics, yet an active topics line")
	}
	if v := sp.s.superState(context.Background()); !v.TopicsGoals || v.Topics != nil {
		t.Fatalf("empty snapshot: %v %v", v.TopicsGoals, v.Topics)
	}
	res := call("GET", "/api/super/topic?name=无", nil)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"entries":[]`) {
		t.Fatalf("empty topic: %d %s", res.Code, res.Body)
	}
	if res := call("GET", "/api/super/topic", nil); res.Code != http.StatusBadRequest {
		t.Fatalf("no name: %d", res.Code)
	}

	// Saved entries and ones only in memory, oldest first, main chat only.
	sp.reply("", "一", "", nil, false, nil, nil, "", "", "读话题")
	sp.reply("t-side", "旁线", "", nil, false, nil, nil, "", "", "读话题")
	sp.mu.Lock()
	if err := saveState(sp.db, sp.st, nil); err != nil {
		sp.mu.Unlock()
		t.Fatal(err)
	}
	sp.st.Entries = sp.st.Entries[:0] // trimmed from memory
	sp.mu.Unlock()
	sp.reply("", "二", "", nil, false, nil, nil, "", "", "读话题")
	var got struct{ Entries []Entry }
	res = call("GET", "/api/super/topic?name=读话题", nil)
	if json.Unmarshal(res.Body.Bytes(), &got) != nil || len(got.Entries) != 2 || got.Entries[0].Text != "一" || got.Entries[1].Text != "二" {
		t.Fatalf("topic read: %d %s", res.Code, res.Body)
	}
}

func TestTopicViewsStateAndColors(t *testing.T) {
	sp := topicsGoldenSuper(t)
	setTopics(sp, true)
	at := time.Now()
	sp.mu.Lock()
	sp.st.Entries = nil
	for i, name := range []string{"甲", "乙", "丙", "丁", "戊", "己", "甲"} {
		sp.st.Entries = append(sp.st.Entries, &Entry{ID: "e" + string(rune('a'+i)), Role: "collie", Thread: mainThread, Text: name, At: at, Topic: name})
	}
	sp.st.Entries = append(sp.st.Entries, &Entry{ID: "ex", Role: "collie", Thread: "t-side", Text: "x", At: at, Topic: "旁线"})
	sp.st.Workers["okr-w"].Topic = "乙"
	views := sp.topicViewsLocked([]PendingItem{{ID: "ec"}})
	sp.mu.Unlock()
	if len(views) != 6 {
		t.Fatalf("views: %+v", views)
	}
	byName := map[string]topicView{}
	for _, v := range views {
		if v.Color < 1 || v.Color > topicColors || v.Color != topicColor(v.Name) {
			t.Fatalf("topic %q color=%d want=%d", v.Name, v.Color, topicColor(v.Name))
		}
		byName[v.Name] = v
	}
	if byName["甲"].Count != 2 {
		t.Fatalf("count: %+v", byName["甲"])
	}
	if byName["乙"].State != topicDoing || byName["乙"].Worker != "okr-w" || byName["丙"].State != topicPending || byName["丁"].State != topicDone {
		t.Fatalf("states: %+v", views)
	}
	if views[0].Name != "丙" || views[1].Name != "乙" {
		t.Fatalf("expected pending then doing first: %+v", views)
	}
}

func TestReplyAndSpawnTopicFlags(t *testing.T) {
	body, err := parseReply([]string{"--topic", "话题", "hi"}, strings.NewReader(""), true)
	if err != nil || body["topic"] != "话题" {
		t.Fatalf("reply --topic: %v %v", body, err)
	}
	body, err = parseReply([]string{"hi"}, strings.NewReader(""), true)
	if _, ok := body["topic"]; err != nil || ok {
		t.Fatalf("reply without --topic sends one: %v", body)
	}
	if cleanTopic(strings.Repeat("长", 40)) != strings.Repeat("长", topicMaxRunes) {
		t.Fatal("topic not capped")
	}
}

// The 目标 tab reads memory/okr.md and okr-done.md, only while on.
func TestGoalsAPIFollowsSetting(t *testing.T) {
	sp := topicsGoldenSuper(t)
	call := topicsAPI(t, sp)
	sp.ensureMemory()
	if res := call("GET", "/api/super/memory?area=goals", nil); res.Code != http.StatusNotFound {
		t.Fatalf("goals while off: %d %s", res.Code, res.Body)
	}
	setTopics(sp, true)
	var got struct{ Files []memFile }
	res := call("GET", "/api/super/memory?area=goals", nil)
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &got) != nil || len(got.Files) != 0 {
		t.Fatalf("no goal files yet: %d %s", res.Code, res.Body)
	}
	os.WriteFile(filepath.Join(sp.memDir(), "okr-done.md"), []byte("## 旧\n- [x] 完成\n"), 0o600)
	os.WriteFile(filepath.Join(sp.memDir(), "okr.md"), []byte("## O1\n- [ ] 目标\n"), 0o600)
	res = call("GET", "/api/super/memory?area=goals", nil)
	if json.Unmarshal(res.Body.Bytes(), &got) != nil || len(got.Files) != 2 || got.Files[0].Name != "okr.md" || got.Files[1].Name != "okr-done.md" || !strings.Contains(got.Files[0].Text, "目标") {
		t.Fatalf("goal files: %s", res.Body)
	}
	if res.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("goal files must not be cached")
	}
	setTopics(sp, false)
	if res := call("GET", "/api/super/memory?area=goals", nil); res.Code != http.StatusNotFound {
		t.Fatalf("goals after switching off: %d", res.Code)
	}
}

// A topic with an older worker still running and a newer one done is in
// progress, whatever order the workers map gives.
func TestTopicStateWithSeveralWorkers(t *testing.T) {
	sp := topicsGoldenSuper(t)
	setTopics(sp, true)
	at := time.Now()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.st.Entries = []*Entry{{ID: "e1", Role: "collie", Thread: mainThread, Text: "x", At: at, Topic: "多人"}}
	sp.st.Workers = map[string]*Worker{
		"old": {Name: "old", Status: "working", CreatedAt: at, Topic: "多人"},
		"new": {Name: "new", Status: "done", Ended: true, CreatedAt: at.Add(time.Minute), Topic: "多人"},
	}
	for range 50 {
		v := sp.topicViewsLocked(nil)
		if len(v) != 1 || v[0].State != topicDoing || v[0].Worker != "new" {
			t.Fatalf("views: %+v", v)
		}
	}
}

// A topic read shows memory's copy of an entry: one removed after it was
// saved stays out. It is never cached.
func TestTopicReadUsesMemoryOverSavedCopies(t *testing.T) {
	sp := topicsGoldenSuper(t)
	call := topicsAPI(t, sp)
	setTopics(sp, true)
	sp.reply("", "留着", "", nil, false, nil, nil, "", "", "撤回")
	gone, _, _ := sp.reply("", "撤掉", "", nil, false, nil, nil, "", "", "撤回")
	sp.flush()
	sp.mu.Lock()
	gone.Removed = true // after the save, before the next one
	sp.mu.Unlock()
	res := call("GET", "/api/super/topic?name=撤回", nil)
	var got struct{ Entries []Entry }
	if json.Unmarshal(res.Body.Bytes(), &got) != nil || len(got.Entries) != 1 || got.Entries[0].Text != "留着" {
		t.Fatalf("removed entry came back: %s", res.Body)
	}
	if res.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("topic reads must not be cached")
	}
}

// Goal files: regular files inside memory/ only, bounded, and a read error
// is an error, not an empty file.
func TestGoalFilesStayInsideMemory(t *testing.T) {
	sp := topicsGoldenSuper(t)
	call := topicsAPI(t, sp)
	setTopics(sp, true)
	sp.ensureMemory()
	outside := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, []byte("secret"), 0o600)
	if err := os.Symlink(outside, filepath.Join(sp.memDir(), "okr.md")); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(filepath.Join(sp.memDir(), "okr-done.md"), 0o700)
	res := call("GET", "/api/super/memory?area=goals", nil)
	if res.Code != http.StatusOK || strings.Contains(res.Body.String(), "secret") || !strings.Contains(res.Body.String(), `"files":[]`) {
		t.Fatalf("a link or directory was read: %d %s", res.Code, res.Body)
	}
	os.Remove(filepath.Join(sp.memDir(), "okr.md"))
	big := "## O1\n" + strings.Repeat("- [ ] x\n", maxGoalBytes/8+100)
	os.WriteFile(filepath.Join(sp.memDir(), "okr.md"), []byte(big), 0o600)
	files, err := sp.goalFiles()
	if err != nil || len(files) != 1 || len(files[0].Text) != maxGoalBytes {
		t.Fatalf("large file: %v %d", err, len(files))
	}
	if os.Geteuid() != 0 { // root reads anything
		os.Chmod(filepath.Join(sp.memDir(), "okr.md"), 0)
		if res := call("GET", "/api/super/memory?area=goals", nil); res.Code == http.StatusOK {
			t.Fatalf("unreadable okr.md: %d %s", res.Code, res.Body)
		}
	}
}
