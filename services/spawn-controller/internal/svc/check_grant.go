package svc

import (
	"context"
	"database/sql"
	"slices"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func checkGrantOp(db *sql.DB, ctx context.Context, r sv1.CheckGrantReq) (sv1.CheckGrantResp, error) {
	var out sv1.CheckGrantResp
	if r.Owner == "" || r.Space == "" || len(r.Capabilities) == 0 || len(r.Capabilities) > 32 {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	space, err := getSpaceAny(ctx, db, r.Space)
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if err != nil {
		return out, err
	}
	if space.owner != r.Owner {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	p, err := specPassports(space)
	if err != nil {
		return out, err
	}
	allowed := slices.ContainsFunc(r.Capabilities, func(capability string) bool { return slices.Contains(p.Grants.Allow, capability) })
	if !allowed || !allowsConnectorGrant(p, r.ConnectorTarget) {
		return out, herrors.New(herrors.CodeForbidden, "err.tool-denied")
	}
	return sv1.CheckGrantResp{Passport: space.digest}, nil
}

func allowsConnectorGrant(p Passports, target string) bool {
	return target == "" || p.Tools.SelectsConnector(target) && slices.Contains(p.Grants.Allow, thv1.ConnectorUse)
}
