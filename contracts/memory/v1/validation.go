package v1

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var sourceID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
var revisionID = regexp.MustCompile(`^[0-9a-f]{64}$`)

func ValidRevision(id string) bool { return revisionID.MatchString(id) }

func (s Scope) valid() bool {
	return s.Owner != "" && s.Space != "" && len(s.Owner) <= 128 && len(s.Space) <= 128
}

func (r StageReq) Valid(key string) bool {
	return r.Scope.valid() && sourceID.MatchString(r.Job) && sourceID.MatchString(r.Run) &&
		key != "" && len(key) <= 256 && r.Change.valid()
}

func (r Change) valid() bool {
	if !validText(r.Text) {
		return false
	}
	hasText := strings.TrimSpace(r.Text) != ""
	switch r.Kind {
	case Capture, Add:
		return r.Entry == "" && hasText
	case Replace:
		return ValidRevision(r.Entry) && hasText
	case Forget:
		return ValidRevision(r.Entry) && r.Text == ""
	default:
		return false
	}
}

func validText(text string) bool {
	return len(text) <= MaxText && utf8.ValidString(text) && !strings.ContainsFunc(text, func(r rune) bool {
		return unicode.Is(unicode.Cf, r) || (unicode.IsControl(r) && r != '\n' && r != '\t')
	})
}

func (r PublishReq) Valid(key string) bool {
	return r.valid() && ValidRevision(r.Proposal) && ValidRevision(r.Hash) &&
		sourceID.MatchString(r.Job) && sourceID.MatchString(r.Approval) && r.StartBy > 0 && key == r.Approval
}

func (r RecallReq) Valid() bool {
	return r.valid() && len(r.Query) <= RecallBudget && len(r.Refs) <= MaxResults &&
		(r.Query == "" || len(r.Refs) == 0)
}

func (r RecallResp) References() []string {
	refs := make([]string, 0, len(r.Results))
	for _, entry := range r.Results {
		refs = append(refs, entry.Revision)
	}
	return refs
}
