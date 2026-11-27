package v1

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

type SkillBinding struct {
	Name     string `json:"name"`
	Revision string `json:"revision"`
	Script   string `json:"script"`
	Slot     string `json:"slot"`
}

type SetSkillCredentialReq struct {
	Owner string `json:"owner"`
	Space string `json:"space"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

type BindSkillReq struct {
	Owner   string       `json:"owner"`
	Space   string       `json:"space"`
	Binding SkillBinding `json:"binding"`
	Ref     string       `json:"ref"`
}

type AcquireSkillReq struct {
	Owner      string       `json:"owner"`
	Space      string       `json:"space"`
	Skill      SkillBinding `json:"skill"`
	Slots      []string     `json:"slots"`
	Generation string       `json:"generation"`
	Call       string       `json:"call"`
}

var slotName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,47}$`)

func ValidSkillSlot(name string) bool {
	return slotName.MatchString(name) && !strings.HasPrefix(name, "HHUB_") &&
		!strings.HasPrefix(name, "HUB_") && !strings.HasPrefix(name, "BROKER_") && !strings.HasSuffix(name, "_FILE")
}

func SetSkillCredential(ctx context.Context, c *Client, req SetSkillCredentialReq) (SetSecretResp, error) {
	var out SetSecretResp
	if err := c.T.Call(ctx, "SetSkillCredential", req, &out); err != nil {
		return out, fmt.Errorf("set skill connection: %w", err)
	}
	return out, nil
}

func BindSkill(ctx context.Context, c *Client, req BindSkillReq) error {
	var out RevokeResp
	if err := c.T.Call(ctx, "BindSkill", req, &out); err != nil {
		return fmt.Errorf("bind skill connection: %w", err)
	}
	return nil
}

func AcquireSkill(ctx context.Context, c *Client, req AcquireSkillReq) (AcquireResp, error) {
	var out AcquireResp
	if err := c.T.Call(ctx, "AcquireSkill", req, &out); err != nil {
		return out, fmt.Errorf("acquire skill credentials: %w", err)
	}
	return out, nil
}
