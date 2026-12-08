package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// choicesText lists a dialog's choices for the router, numbered as `collie
// answer` takes them.
func choicesText(a *Approval) string {
	if a == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nChoices:")
	for i, c := range a.Choices {
		fmt.Fprintf(&b, "\n  %d. %s", i+1, c.Label)
	}
	return b.String()
}

// trustOwnDir answers the "do you trust this folder?" dialog for the router's
// own working directory. Collie created that directory and wrote every file in
// it, so asking the human adds friction without adding safety. Any other
// dialog (and any other directory) is left for the human.
func (sp *Super) trustOwnDir(ctx context.Context, pane string) {
	dir := sp.routerCwd(machineOf(pane))
	if dir == "" {
		return
	}
	rr, err := sp.s.herdr.Read(ctx, pane, "detection", "text", 0)
	if err != nil {
		return
	}
	if a, ok := visibleApproval(rr.Text); ok {
		if sp.answerTrust(ctx, pane, dir, a) {
			return
		}
		if choice, ok := matchAutoSkipCLIUpdate(a); ok {
			sp.tryAutoDialog(ctx, pane, routerName, mainThread, nil, a, autoDialogMatch{
				Action: autoDialogSkipUpdate,
				Choice: choice,
			})
		}
	}
}

func isTrustChoice(label string) bool {
	return strings.EqualFold(label, "Yes, I trust this folder") || strings.EqualFold(label, "Trust and continue")
}

func (sp *Super) noteAnsweredLocked(w *Worker, quiet bool) {
	if sp.lastAnswer == nil {
		sp.lastAnswer = map[string]time.Time{}
	}
	if w != nil {
		w.dialogReadFailures = 0
		if w.PaneID != "" {
			sp.lastAnswer[w.PaneID] = time.Now()
			sp.clearMutedAskLocked(w.PaneID)
		}
		if w.Status == "blocked" {
			w.Status = "idle"
			if quiet {
				w.busyPhase = busyPhaseQuietResume
			} else {
				w.BusySince = time.Time{}
				w.busyPhase = busyPhaseHumanPaused
			}
		}
	}
}

// answerTrust submits only the current folder's trust menu. A stale or
// inflight submission will be reconciled with the next screen.
func (sp *Super) answerTrust(ctx context.Context, pane, dir string, a Approval) bool {
	shown := trustDialogDir(a)
	if !filepath.IsAbs(dir) || shown == "" {
		return false
	}
	sig := askSig(a)
	sp.mu.Lock()
	attempted := sp.lastTrust[pane] == sig
	sp.mu.Unlock()
	if attempted || !sp.s.matchesTrustDir(ctx, machineOf(pane), dir, shown) {
		return false
	}
	for _, c := range a.Choices {
		if !isTrustChoice(c.Label) {
			continue
		}
		_, err := sp.answerPane(ctx, pane, byCollie, dialogSelection{Sig: sig, Choice: oneLine(c.Label)})
		if err != nil {
			if errors.Is(err, errNotAsking) {
				return true
			}
			log.Printf("trust directory in pane %s: %v", pane, err)
			return false
		}
		sp.mu.Lock()
		if sp.lastTrust == nil {
			sp.lastTrust = map[string]string{}
		}
		sp.lastTrust[pane] = sig
		sp.mu.Unlock()
		log.Printf("pane %s: trusted its folder %s", pane, dir)
		return true
	}
	return false
}

// chooseDialog answers a dialog in pane with one of its choices: cursor movement and
// Enter when the menu has a cursor, else its digit for a cursorless numbered menu.
func (h *Herdr) chooseDialog(ctx context.Context, pane string, c Choice) error {
	if len(c.Keys) > 0 {
		return h.SendKeys(ctx, pane, c.Keys...)
	}
	if c.Text != "" {
		return h.SendText(ctx, pane, c.Text)
	}
	return h.SendKeys(ctx, pane, "enter")
}

// pickChoice finds the choice the router named: its number as shown ("3"),
// its position, or words of its label.
func pickChoice(a Approval, want string) (Choice, bool) {
	want = strings.TrimSpace(want)
	for _, c := range a.Choices {
		if c.Text != "" && c.Text == want {
			return c, true
		}
	}
	if n, err := strconv.Atoi(want); err == nil && n >= 1 && n <= len(a.Choices) {
		return a.Choices[n-1], true
	}
	var hit []Choice
	for _, c := range a.Choices {
		if want != "" && strings.Contains(strings.ToLower(c.Label), strings.ToLower(want)) {
			hit = append(hit, c)
		}
	}
	if len(hit) == 1 {
		return hit[0], true
	}
	return Choice{}, false
}

// trustDialogDir reads the path immediately below a recognized trust heading.
func trustDialogDir(a Approval) string {
	lines := strings.Split(a.Question, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		heading := strings.TrimSpace(lines[i])
		if heading != "Folder access" && heading != "Accessing workspace:" {
			continue
		}
		body := strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
		dir, question, ok := strings.Cut(body, "\n")
		if !ok {
			return ""
		}
		question = strings.TrimSpace(question)
		if heading == "Folder access" {
			if !strings.HasPrefix(question, "Trust this folder?") {
				return "" // also excludes a different Git root receiving trust
			}
		} else if !strings.HasPrefix(question, "Quick safety check:") &&
			!strings.HasPrefix(question, "Do you trust the contents of this project?") {
			return ""
		}
		return strings.TrimSpace(dir)
	}
	return ""
}
