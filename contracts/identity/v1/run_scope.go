package v1

import (
	"slices"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

// RunScope binds verified run claims to the receiving service.
func RunScope(p *httpapi.Principal, service string) (RunClaims, error) {
	if p == nil || p.Purpose != "run" || !slices.Contains(p.Aud, service) {
		return RunClaims{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	claims, err := ParseRunClaims(p.Payload)
	if err != nil {
		return RunClaims{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return claims, nil
}
