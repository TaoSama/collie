package extproto

import "time"

// A connector that advertises inbox_items exposes a list and item operations
// for a first-class inbox channel. The extension owns sync and item state.
const (
	MInboxItems             = "connector.inbox.items"
	MInboxItemsSync         = "connector.inbox.items.sync"
	MInboxItemsDetail       = "connector.inbox.items.detail"
	MInboxItemsRead         = "connector.inbox.items.read"
	MInboxItemsReadPending  = "connector.inbox.items.read_pending"
	CapInboxItemsRead       = "inbox_items_read"
	CapInboxItemsReadReplay = "inbox_items_read_replay"
	MInboxItemsMark         = "connector.inbox.items.mark"
	MInboxItemsComment      = "connector.inbox.items.comment"
)

const (
	CapGitHubIssueImport = "github_issue_import"
	MGitHubIssueImport   = "connector.inbox.github.import_issue"
)

type GitHubIssueImport struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
}

type InboxItemRead struct {
	ID             string     `json:"id"`
	Version        string     `json:"version"`
	ReadGeneration string     `json:"read_generation,omitempty"`
	NoticeAt       *time.Time `json:"notice_at,omitempty"`
}

type InboxItemsRead struct {
	Login     string          `json:"login"`
	Items     []InboxItemRead `json:"items"`
	AllowBack *bool           `json:"allow_read_back,omitempty"`
}

type InboxItemsReadResult struct {
	Read     int             `json:"read"`
	Stale    []string        `json:"stale,omitempty"`
	ReadBack []InboxItemRead `json:"read_back,omitempty"`
}
