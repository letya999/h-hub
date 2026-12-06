package svc

import (
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

type CatalogRecipes struct{ Sources ev1.CatalogSources }

func connectorMissingConfig(fields string) error {
	err := herrors.New(herrors.CodeInvalid, "err.connector-missing-config")
	err.Args = map[string]any{"fields": fields}
	return err
}

func connectorNeedsReview(part string) error {
	err := herrors.New(herrors.CodeInvalid, "err.connector-needs-review")
	err.Args = map[string]any{"part": part}
	return err
}

func connectorUnsupportedProtocol(name string) error {
	err := herrors.New(herrors.CodeInvalid, "err.connector-unsupported-protocol")
	err.Args = map[string]any{"name": name}
	return err
}
