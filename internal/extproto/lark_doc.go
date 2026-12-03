package extproto

const MInboxLarkDoc = "connector.inbox.lark_doc"

type LarkDocSource struct {
	Account string `json:"account"`
	FeedID  string `json:"feed_id"`
	Token   string `json:"token"`
	Type    int    `json:"type"`
	URL     string `json:"url,omitempty"`
}

type LarkDocNotice struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	FeedID    string `json:"feed_id"`
	CommentID string `json:"comment_id,omitempty"`
	ReplyID   string `json:"reply_id,omitempty"`
	Unread    bool   `json:"unread"`
	Seen      bool   `json:"seen,omitempty"`
}

type LarkDocEvent struct {
	Source LarkDocSource `json:"source"`
	Notice LarkDocNotice `json:"notice"`
}

type LarkDocRequest struct {
	Source       LarkDocSource `json:"source"`
	Action       string        `json:"action"`
	Comment      string        `json:"comment,omitempty"`
	Notice       string        `json:"notice,omitempty"`
	Cursor       string        `json:"cursor,omitempty"`
	Text         string        `json:"text,omitempty"`
	DraftContext string        `json:"draft_context,omitempty"`
	Ref          string        `json:"ref,omitempty"`
}

type LarkDocReplyPart struct {
	Text string `json:"text"`
	URL  string `json:"url,omitempty"`
}

type LarkDocReply struct {
	ID     string             `json:"id"`
	Author string             `json:"author,omitempty"`
	Text   string             `json:"text"`
	Parts  []LarkDocReplyPart `json:"parts,omitempty"`
	At     int64              `json:"at,omitempty"`
	AtMe   bool               `json:"at_me,omitempty"`
	Mine   bool               `json:"mine,omitempty"`
}

type LarkDocComment struct {
	ID      string         `json:"id"`
	Title   string         `json:"title,omitempty"`
	Quote   string         `json:"quote,omitempty"`
	Block   string         `json:"block,omitempty"`
	Whole   bool           `json:"whole,omitempty"`
	Solved  bool           `json:"solved"`
	Replies []LarkDocReply `json:"replies"`
	Next    string         `json:"next,omitempty"`
}

type LarkDocResult struct {
	URL           string           `json:"url,omitempty"`
	Chat          string           `json:"chat,omitempty"`
	Comments      []LarkDocComment `json:"comments,omitempty"`
	Replies       []LarkDocReply   `json:"replies,omitempty"`
	Next          string           `json:"next,omitempty"`
	Status        string           `json:"status,omitempty"`
	Account       string           `json:"account,omitempty"`
	CanReplyWhole bool             `json:"can_reply_whole,omitempty"`
	CanReply      bool             `json:"can_reply,omitempty"`
	CanResolve    bool             `json:"can_resolve,omitempty"`
	Draft         string           `json:"draft,omitempty"`
	CanDraft      bool             `json:"can_draft,omitempty"`
	CanContext    bool             `json:"can_context,omitempty"`
	Context       []string         `json:"context,omitempty"`
	Reply         *LarkDocReply    `json:"reply,omitempty"`
	Solved        *bool            `json:"solved,omitempty"`
}
