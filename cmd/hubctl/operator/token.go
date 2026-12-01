// Package operator signs short-lived operator delegations for hubctl commands.
package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/letya999/h-hub/cmd/hubctl/endpoints"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	"github.com/letya999/h-hub/shared/auth"
	"github.com/letya999/h-hub/shared/httpapi"
)

// DelegatedClient uses the installation's operator key and endpoint table.
func DelegatedClient(ctx context.Context, owner, space, service string) (*httpapi.Client, error) {
	token, tokenErr := Token(owner, space, service, "identity-hub", "/etc/hhub/keys/operator.key")
	identityEndpoint, identityErr := endpoints.URL("identity-hub")
	if err := errors.Join(tokenErr, identityErr); err != nil {
		return nil, fmt.Errorf("identity client: %w", err)
	}
	id := &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(identityEndpoint, token)}}
	delegated, actErr := id.ActAs(ctx, idv1.ActAsReq{Owner: owner, Space: space, Aud: service})
	endpoint, endpointErr := endpoints.URL(service)
	if err := errors.Join(actErr, endpointErr); err != nil {
		return nil, fmt.Errorf("%s delegation: %w", service, err)
	}
	return httpapi.NewClient(endpoint, delegated.Token), nil
}

func Token(owner, space, target, audience, keyPath string) (string, error) {
	key, err := auth.LoadPrivateKey(keyPath)
	if err != nil {
		return "", fmt.Errorf("operator key: %w", err)
	}
	claims, err := json.Marshal(idv1.OwnerClaims{
		Sub: "operator", Owner: owner, Space: space, Target: target,
		Aud: []string{audience}, Exp: time.Now().Add(time.Minute).Unix(),
	})
	if err != nil {
		return "", fmt.Errorf("operator claims: %w", err)
	}
	tok, err := auth.Sign(key, "operator", claims)
	if err != nil {
		return "", fmt.Errorf("operator sign: %w", err)
	}
	return tok, nil
}
