package v1

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

func (r Change) IdempotencyKey() (string, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return "", fmt.Errorf("encode memory change key: %w", err)
	}
	return fmt.Sprintf("memory_change:%x", sha256.Sum256(raw)), nil
}

var sourceID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
var revisionID = regexp.MustCompile(`^[0-9a-f]{64}$`)

func ValidRevision(id string) bool { return revisionID.MatchString(id) }

func (s Scope) valid() bool {
	return s.Owner != "" && s.Space != "" && len(s.Owner) <= 128 && len(s.Space) <= 128
}

func (r StageReq) Valid(key string) bool {
	return r.Scope.valid() && sourceID.MatchString(r.Job) && sourceID.MatchString(r.Run) &&
		key != "" && len(key) <= 256 && r.Change.valid() && (r.Limits == (Limits{}) || r.Limits.Valid())
}

func (r ExtractReq) Valid(key string) bool {
	return r.valid() && sourceID.MatchString(r.Job) && sourceID.MatchString(r.Run) &&
		key == r.Run && r.ModelToken != "" && r.Limits.Valid() && r.Limits.ExtractTokens > 0 &&
		strings.TrimSpace(r.Input) != "" && len(r.Input) <= 4096 && utf8.ValidString(r.Input)
}

func (r Change) valid() bool {
	if !validText(r.Text) {
		return false
	}
	hasText := strings.TrimSpace(r.Text) != ""
	switch r.Kind {
	case Capture, Add, Remember:
		return r.Entry == "" && hasText && (r.Kind != Remember || r.Path != "")
	case Replace, Forget, Move:
		return ValidRevision(r.Entry) && r.validExistingEdit(hasText)
	case Compact:
		return r == (Change{Kind: Compact})
	case Purge:
		_, _, valid := SourceSelector(r.Source)
		return valid && r == (Change{Kind: Purge, Source: r.Source})
	default:
		return false
	}
}

func SourceSelector(source string) (string, string, bool) {
	kind, id, _ := strings.Cut(source, ":")
	return kind, id, (kind == "run" || kind == "conversation") && sourceID.MatchString(id)
}

func (r Change) validExistingEdit(hasText bool) bool {
	if r.Kind == Replace {
		return hasText
	}
	return r.Text == "" && (r.Kind != Move || r.To != "")
}

func (r Change) Canonical() Change {
	switch r.Kind {
	case "edit":
		r.Kind = Replace
	case "delete":
		r.Kind = Forget
	}
	return r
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
	if !r.valid() || !validQuery(r.Query) || len(r.Refs) > MaxResults {
		return false
	}
	bare := r.Query == "" && len(r.Refs) == 0
	switch {
	case r.Path != "":
		return bare && r.validView()
	case r.Run != "":
		return r.validRun()
	default:
		return len(r.Citations) == 0 && (r.Query == "" || len(r.Refs) == 0)
	}
}

func validQuery(query string) bool { return len(query) <= RecallBudget && utf8.ValidString(query) }

func (r RecallReq) validView() bool {
	return len(r.Path) <= 128 && r.Run == "" && len(r.Citations) == 0
}

func (r RecallReq) validRun() bool {
	return sourceID.MatchString(r.Run) && len(r.Refs) == 0 && len(r.Citations) <= MaxResults &&
		(len(r.Citations) == 0 || r.Query == "")
}

func (r RecallResp) References() []string {
	refs := make([]string, 0, len(r.Results))
	for _, entry := range r.Results {
		refs = append(refs, entry.Revision)
	}
	return refs
}
