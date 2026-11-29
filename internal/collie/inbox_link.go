package collie

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const inboxLinkPrefix = "#/inbox/"

var inboxLinkPattern = regexp.MustCompile(`^#/inbox/(github|larkx|lark-bot)/((?:[A-Za-z0-9_.~-]|%[0-9A-Fa-f]{2})+)$`)
var githubThreadItem = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+#[1-9][0-9]*$`)

type inboxReminder struct {
	Href  string `json:"href"`
	Draft string `json:"draft,omitempty"`
}

func (r inboxReminder) link(entry string) string {
	if r.Draft != "" {
		return "[打开收件箱草稿](" + r.Href + "?draft=" + entry + ")"
	}
	return "[打开收件箱](" + r.Href + ")"
}

func validateInboxReminder(href, draft, thread, to string, progress bool, files int) error {
	if href == "" && draft == "" {
		return nil
	}
	if (thread != "" && thread != mainThread) || to != "" || progress || files != 0 {
		return fmt.Errorf("--inbox only attaches to a main chat reply")
	}
	match := inboxLinkPattern.FindStringSubmatch(href)
	if match == nil {
		return fmt.Errorf("--inbox requires a #/inbox/<channel>/<id> link")
	}
	id, err := url.PathUnescape(match[2])
	if err != nil || !utf8.ValidString(id) || strings.TrimSpace(id) == "" || strings.ContainsFunc(id, unicode.IsControl) {
		return fmt.Errorf("--inbox has an invalid target ID")
	}
	return nil
}

func writeInboxHref(b *strings.Builder, thread string) {
	ext, conv, ok := channelOf(thread)
	var id string
	switch {
	case ok && (ext == larkxID || ext == larkBotID):
		id = strings.TrimPrefix(conv, ext+":")
	case strings.HasPrefix(thread, "github:"):
		ext, id = "github", strings.TrimPrefix(thread, "github:")
		if !githubThreadItem.MatchString(id) {
			return
		}
	}
	if id != "" {
		fmt.Fprintf(b, "inbox: %s%s/%s\n", inboxLinkPrefix, ext, strings.ReplaceAll(url.QueryEscape(id), "+", "%20"))
	}
}

func (s *Server) inboxReminderDraft(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	s.sup.mu.Lock()
	entry, _ := s.sup.entryLocked(id)
	var reminder *inboxReminder
	if entry != nil && !entry.Removed && entry.Role == "collie" && entry.Thread == mainThread {
		reminder = entry.InboxReminder
	}
	s.sup.mu.Unlock()
	if reminder == nil || reminder.Draft == "" {
		writeJSON(w, 404, map[string]string{"error": "找不到这条草稿"})
		return
	}
	writeJSON(w, 200, reminder)
}
