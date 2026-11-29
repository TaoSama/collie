package extproto

const (
	CapManagedWebhook = "managed_webhook"
	MWebhookEndpoint  = "webhook.endpoint"
	MWebhookCleanup   = "connector.webhook.cleanup"
)

// WebhookIdentity is the account and team IDs verified by the connector.
type WebhookIdentity struct {
	Login   string   `json:"login"`
	TeamIDs []int64  `json:"team_ids,omitempty"`
	Repos   []string `json:"repos,omitempty"`
}

type WebhookEndpoint struct {
	URL    string `json:"url"`
	Secret string `json:"secret"`
}

type WebhookCleanupResult struct {
	Failures []WebhookCleanupFailure `json:"failures,omitempty"`
}

type WebhookCleanupFailure struct {
	Repo          string `json:"repo"`
	Reason        string `json:"reason,omitempty"`
	ListCommand   string `json:"list_command,omitempty"`
	DeleteCommand string `json:"delete_command,omitempty"`
}
