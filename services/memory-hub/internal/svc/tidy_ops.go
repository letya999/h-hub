package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
)

type TidyPeer struct {
	Verify            httpapi.Verifier
	Tokens            *idv1.ServiceTokens
	SpawnURL, ToolURL string
}

func TidyHandler(s *Server, peers TidyPeer) http.Handler {
	return httpapi.HandleAuth(peers.Verify, func(w http.ResponseWriter, r *http.Request, p httpapi.Principal) error {
		req, err := authorizeTidy(r, p)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
		defer cancel()
		limits, err := tidyPolicy(ctx, peers, req.Scope)
		if err != nil {
			return err
		}
		report, candidates, err := tidyMemory(ctx, s, req.Scope, limits)
		if err != nil {
			return err
		}
		if len(candidates) > 0 {
			report.Request, err = deliverTidyDigest(ctx, peers, req, candidates)
			if err != nil {
				return err
			}
		}
		httpapi.WriteJSON(w, report)
		return nil
	})
}

func authorizeTidy(r *http.Request, p httpapi.Principal) (mv1.TidyReq, error) {
	var req mv1.TidyReq
	if r.Method != http.MethodPost || p.Sub != "operator" {
		return req, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if err := httpapi.Decode(r, &req); err != nil {
		return req, fmt.Errorf("decode tidy request: %w", err)
	}
	var op idv1.OwnerClaims
	if !req.Valid() || json.Unmarshal(p.Payload, &op) != nil || op.Target != "Tidy" || op.Owner != req.Owner || op.Space != req.Space {
		return req, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return req, nil
}

func tidyPolicy(ctx context.Context, peers TidyPeer, scope mv1.Scope) (mv1.Limits, error) {
	token, err := peers.Tokens.Token(ctx, "spawn-controller")
	if err != nil {
		return mv1.Limits{}, fmt.Errorf("tidy policy token: %w", err)
	}
	client := sv1.Client{T: sv1.HTTP{C: httpapi.NewClient(peers.SpawnURL, token)}}
	resp, err := client.ResolveSpec(ctx, sv1.ResolveSpecReq{Space: scope.Space})
	if err != nil {
		return mv1.Limits{}, fmt.Errorf("resolve tidy passport: %w", err)
	}
	var spec struct{ Config struct{ Memory mv1.Limits } }
	if err := json.Unmarshal([]byte(resp.Spec), &spec); err != nil {
		return mv1.Limits{}, fmt.Errorf("decode tidy passport: %w", err)
	}
	if resp.Owner != scope.Owner || !spec.Config.Memory.Valid() {
		return mv1.Limits{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return spec.Config.Memory, nil
}

func deliverTidyDigest(ctx context.Context, peers TidyPeer, req mv1.TidyReq, candidates []string) (string, error) {
	token, err := peers.Tokens.Token(ctx, "tool-hub")
	if err != nil {
		return "", fmt.Errorf("tidy digest token: %w", err)
	}
	client := orv1.Client{T: orv1.HTTP{C: httpapi.NewClient(peers.ToolURL, token)}}
	lang := locale.FromCode(req.Language)
	prompt := locale.T(lang, "tool.memory.tidy")
	var body strings.Builder
	body.WriteString(prompt)
	for i, candidate := range candidates {
		if body.Len()+len(candidate)+3 > 3200 {
			body.WriteString("\n" + locale.T(lang, "tool.memory.tidy-overflow", "count", fmt.Sprint(len(candidates)-i)))
			break
		}
		body.WriteString("\n- " + candidate)
	}
	res, err := client.CreateRequest(ctx, orv1.CreateReq{Owner: req.Owner, Space: req.Space, Conversation: req.Conversation,
		Prompt: body.String(), Kind: orv1.KindQuestion, TTLSec: 300})
	if err != nil {
		return "", fmt.Errorf("deliver memory inbox digest: %w", err)
	}
	return res.Request, nil
}
