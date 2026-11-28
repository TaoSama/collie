package extproto

import "time"

const CapDecisionRespond = "decision_respond"

type DecisionCard struct {
	ID        string    `json:"id"`
	Ticket    string    `json:"ticket"`
	Options   []string  `json:"options"`
	ExpiresAt time.Time `json:"expires_at"`
	URL       string    `json:"url,omitempty"`
}

type DecisionResponse struct {
	Contribution string `json:"contribution"`
	Ticket       string `json:"ticket"`
	Chat         string `json:"chat"`
	MessageID    string `json:"message_id"`
	Operator     string `json:"operator"`
	Option       int    `json:"option"` // one-based
}

type DecisionReceipt struct {
	State  string `json:"state"` // resolved | applying | expired | uncertain
	Option int    `json:"option,omitempty"`
}
