package v1

import herrors "github.com/letya999/h-hub/shared/errors"

func RequestNotFound() *herrors.Error {
	return herrors.New(herrors.CodeNotFound, "err.not-found").With("kind", "owner_request")
}

func RequestClosed(state string) *herrors.Error {
	return herrors.New(herrors.CodeConflict, "err.request-closed").With("state", state)
}
