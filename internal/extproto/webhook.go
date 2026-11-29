package extproto

const (
	CapManagedWebhook = "managed_webhook"
	MWebhookEndpoint  = "webhook.endpoint"
	MWebhookCleanup   = "connector.webhook.cleanup"
)

// WebhookIdentity is the account and team IDs verified by the connector.
type WebhookIdentity struct {
	Login   string  `json:"login"`
	TeamIDs []int64 `json:"team_ids,omitempty"`
}

type WebhookEndpoint struct {
	URL    string `json:"url"`
	Secret string `json:"secret"`
}
