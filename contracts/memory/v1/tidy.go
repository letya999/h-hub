package v1

import "context"

type TidyReq struct {
	Scope
	Conversation string `json:"conversation"`
	Language     string `json:"language,omitempty"`
}

func (r TidyReq) Valid() bool {
	return r.valid() && sourceID.MatchString(r.Conversation)
}

type TidyReport struct {
	Expired    int      `json:"expired"`
	Promoted   int      `json:"promoted"`
	Candidates int      `json:"candidates"`
	Request    string   `json:"owner_request,omitempty"`
	Duplicates []string `json:"duplicates,omitempty"`
	Conflicts  []string `json:"possible_conflicts,omitempty"`
}

func (c Client) Tidy(ctx context.Context, r TidyReq) (TidyReport, error) {
	var out TidyReport
	err := c.call(ctx, "Tidy", r, &out, r.Conversation)
	return out, err
}
