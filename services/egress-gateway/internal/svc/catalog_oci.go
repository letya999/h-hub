package svc

import (
	"context"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func matchCatalogImage(ctx context.Context, record ev1.CatalogRecord, requested string,
	resolve func(context.Context, ev1.ImageReq) (ev1.Image, error)) (ev1.CatalogRecord, error) {
	if record.Image == "" {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeInvalid, "err.connector-source")
	}
	pin, err := resolve(ctx, ev1.ImageReq{Reference: requested})
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	return matchCatalogPin(ctx, record, pin.Reference, resolve)
}

func matchCatalogPin(ctx context.Context, record ev1.CatalogRecord, pin string,
	resolve func(context.Context, ev1.ImageReq) (ev1.Image, error)) (ev1.CatalogRecord, error) {
	published, err := resolve(ctx, ev1.ImageReq{Reference: record.Image})
	if err != nil {
		return ev1.CatalogRecord{}, err
	}
	if pin != published.Reference {
		return ev1.CatalogRecord{}, herrors.New(herrors.CodeConflict, "err.stale")
	}
	record.Image = pin
	return record, requireReviewedPin(record)
}
