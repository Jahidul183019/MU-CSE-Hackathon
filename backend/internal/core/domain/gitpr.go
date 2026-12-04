package domain

import "time"

// RevertPR is a field-level revert proposed through Git (R11): one field of one object
// set back to its last known-good value. It is never a whole-commit revert, so other
// changes in the same commit survive.
type RevertPR struct {
	Repository string            `json:"repository"`
	BaseRef    string            `json:"base_ref"`
	Branch     string            `json:"branch"`
	Path       string            `json:"path"`
	Object     string            `json:"object"`
	Field      string            `json:"field"`
	BadValue   string            `json:"bad_value"`
	GoodValue  string            `json:"good_value"`
	CauseSHA   string            `json:"cause_commit_sha,omitempty"`
	Title      string            `json:"title"`
	Body       string            `json:"body"`
	Patch      string            `json:"patch"`
	Labels     []string          `json:"labels"`
	Meta       map[string]string `json:"meta,omitempty"`
}

// PRState is what the Git host reports about a pull request.
type PRState struct {
	Number    int        `json:"number"`
	URL       string     `json:"url"`
	State     string     `json:"state"` // open, merged, closed
	HeadSHA   string     `json:"head_sha,omitempty"`
	MergeSHA  string     `json:"merge_sha,omitempty"`
	CI        string     `json:"ci,omitempty"` // pending, passed, failed
	SyncedAt  *time.Time `json:"synced_at,omitempty"`
	Simulated bool       `json:"simulated"`
}
