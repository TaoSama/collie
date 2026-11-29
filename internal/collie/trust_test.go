package collie

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrustAgyFolder(t *testing.T) {
	home := t.TempDir()
	real := filepath.Join(home, "real")
	os.Mkdir(real, 0o755)
	link := filepath.Join(home, "link")
	os.Symlink(real, link)
	file := agySettings(home)
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte(`{"model":"x","trustedWorkspaces":["/old"]}`), 0o600)

	for i := 0; i < 2; i++ { // the second call changes nothing
		if err := trustAgyFolder(home, link); err != nil {
			t.Fatal(err)
		}
	}
	var got struct {
		Model   string   `json:"model"`
		Trusted []string `json:"trustedWorkspaces"`
	}
	b, _ := os.ReadFile(file)
	json.Unmarshal(b, &got)
	realResolved, _ := filepath.EvalSymlinks(real)
	if got.Model != "x" || len(got.Trusted) != 3 || got.Trusted[0] != "/old" || got.Trusted[1] != link || got.Trusted[2] != realResolved {
		t.Fatalf("settings = %s", b)
	}
	if err := trustAgyFolder(t.TempDir(), "/tmp"); err != nil { // no settings file yet
		t.Fatal(err)
	}
}

func TestTrustAgyConcurrentFolders(t *testing.T) {
	home := t.TempDir()
	const launches = 12
	start := make(chan struct{})
	errs := make(chan error, launches)
	for i := range launches {
		go func() {
			<-start
			errs <- trustAgyFolder(home, filepath.Join(home, fmt.Sprint(i)))
		}()
	}
	close(start)
	for range launches {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	var got struct{ TrustedWorkspaces []string }
	b, err := os.ReadFile(agySettings(home))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &got); err != nil || len(got.TrustedWorkspaces) != launches {
		t.Fatalf("lost concurrent trust entries: %s, %v", b, err)
	}
}

func TestTrustDirOnTarget(t *testing.T) {
	targetHome := t.TempDir()
	real := filepath.Join(t.TempDir(), "project")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(targetHome, "project")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	otherLink := filepath.Join(targetHome, "other-project")
	if err := os.Symlink(real, otherLink); err != nil {
		t.Fatal(err)
	}
	node := (&Server{home: targetHome, node: true}).NodeRoutes()
	h, m := remoteNode(t, newFakeHerdr(t), node, true)
	m.Home, h.local.Home = targetHome, targetHome
	s := &Server{herdr: h}
	for _, tc := range []struct {
		dir, shown string
		want       bool
	}{
		{link, "~/project", true},
		{link, real, true},
		{real, "~/project", true},
		{real, link, true},
		{link, otherLink, true},
		{link, "/another/project", false},
		{link, link + "-other", false},
	} {
		for _, machine := range []string{"", m.ID} {
			if got := s.matchesTrustDir(t.Context(), machine, tc.dir, tc.shown); got != tc.want {
				t.Errorf("matchesTrustDir(%q, %q, %q) = %v, want %v", machine, tc.dir, tc.shown, got, tc.want)
			}
		}
	}
}

func TestPickChoice(t *testing.T) {
	a := Approval{Choices: []Choice{
		{Label: "GPT-6.1-Sol (current)   Latest workhorse model", Text: "1"},
		{Label: "GPT-6-Astra   Frontier intelligence", Text: "2"},
		{Label: "GPT-6.1 Terra   GPT-6.1 Terra Codex model.", Text: "3"},
	}}
	for want, label := range map[string]string{"2": "GPT-6-Astra", "terra": "GPT-6.1 Terra", "6.1-sol": "GPT-6.1-Sol"} {
		if c, ok := pickChoice(a, want); !ok || !strings.HasPrefix(c.Label, label) {
			t.Errorf("pickChoice(%q) = %q %v", want, c.Label, ok)
		}
	}
	if _, ok := pickChoice(a, "gpt"); ok {
		t.Error("an ambiguous label picked a choice")
	}
	cursor := Approval{Choices: []Choice{{Label: "Review hooks", Keys: []string{"enter"}}, {Label: "Trust all and continue", Keys: []string{"down", "enter"}}}}
	if c, ok := pickChoice(cursor, "2"); !ok || c.Label != "Trust all and continue" {
		t.Errorf("by position: %q %v", c.Label, ok)
	}
}
