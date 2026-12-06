package v1

import (
	"context"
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
	return call(ctx, c.T, "SetSkillCredential", req, &SetSecretResp{})
}

func BindSkill(ctx context.Context, c *Client, req BindSkillReq) error {
	_, err := call(ctx, c.T, "BindSkill", req, &RevokeResp{})
	return err
}

func AcquireSkill(ctx context.Context, c *Client, req AcquireSkillReq) (AcquireResp, error) {
	return call(ctx, c.T, "AcquireSkill", req, &AcquireResp{})
}
