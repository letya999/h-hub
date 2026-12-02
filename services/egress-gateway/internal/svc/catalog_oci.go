package svc

import (
	"context"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func matchCatalogImage(ctx context.Context, record ev1.CatalogRecord, requested string,
	resolve func(context.Context, ev1.ImageReq) (ev1.Image, error)) (ev1.CatalogRecord, error) {
	var out ev1.CatalogRecord
	if record.Image == "" {
		return out, herrors.New(herrors.CodeInvalid, "err.connector-source")
	}
	published, err := resolve(ctx, ev1.ImageReq{Reference: record.Image})
	if err != nil {
		return out, err
	}
	pin, err := resolve(ctx, ev1.ImageReq{Reference: requested})
	if err != nil {
		return out, err
	}
	if pin.Reference != published.Reference {
		return out, herrors.New(herrors.CodeConflict, "err.stale")
	}
	record.Image = pin.Reference
	return record, requireReviewedPin(record)
}
