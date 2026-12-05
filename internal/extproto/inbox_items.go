package extproto

// A connector that advertises inbox_items exposes a list and item operations
// for a first-class inbox channel. The extension owns sync and item state.
const (
	MInboxItems        = "connector.inbox.items"
	MInboxItemsSync    = "connector.inbox.items.sync"
	MInboxItemsDetail  = "connector.inbox.items.detail"
	MInboxItemsMark    = "connector.inbox.items.mark"
	MInboxItemsComment = "connector.inbox.items.comment"
)

const (
	CapGitHubIssueImport = "github_issue_import"
	MGitHubIssueImport   = "connector.inbox.github.import_issue"
)

type GitHubIssueImport struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
}
