package svc

import (
	"context"
	"encoding/json"
	"fmt"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
)

type skillContentLink struct {
	Ref    *sv1.SkillResource `json:"skill_content,omitempty"`
	Search json.RawMessage    `json:"skill_search,omitempty"`
}

func preserveSkillLink(raw json.RawMessage) (json.RawMessage, error) {
	var link skillContentLink
	if err := json.Unmarshal(raw, &link); err != nil || !link.valid() {
		return nil, fmt.Errorf("skill result missing its revision link")
	}
	out, err := json.Marshal(link)
	if err != nil {
		return nil, fmt.Errorf("encode skill link: %w", err)
	}
	return out, nil
}

func (l skillContentLink) valid() bool {
	return (l.Ref != nil && l.Ref.Revision != "") || len(l.Search) > 0
}

func resolveSkillHistory(s *Server, ctx context.Context, a *Admission, request map[string]json.RawMessage) error {
	var messages []map[string]json.RawMessage
	if err := json.Unmarshal(request["messages"], &messages); err != nil {
		return fmt.Errorf("decode skill history: %w", err)
	}
	seen := make(map[string]bool)
	for i := len(messages) - 1; i >= 0; i-- {
		if err := hydrateSkillMessage(s, ctx, a, messages[i], seen); err != nil {
			return err
		}
	}
	data, err := json.Marshal(messages)
	if err != nil {
		return fmt.Errorf("encode hydrated history: %w", err)
	}
	request["messages"] = data
	return nil
}

func hydrateSkillMessage(s *Server, ctx context.Context, a *Admission, msg map[string]json.RawMessage, seen map[string]bool) error {
	text, link, ok := extractSkillLink(msg)
	if !ok {
		return nil
	}
	body := locale.T(locale.EN, "tool.skills.already-loaded")
	if !seen[text] {
		var err error
		body, err = resolveSkillLink(s, ctx, a, link)
		if err != nil {
			return err
		}
		seen[text] = true
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode hydrated skill: %w", err)
	}
	msg["content"] = encoded
	return nil
}

func (l skillContentLink) arguments() (string, json.RawMessage, error) {
	if l.Ref == nil {
		return "skills_search", l.Search, nil
	}
	tool := "skills_read"
	if l.Ref.Path != "" {
		tool = "skills_resource"
	}
	data, err := json.Marshal(l.Ref)
	if err != nil {
		return "", nil, fmt.Errorf("encode skill link arguments: %w", err)
	}
	return tool, data, nil
}

func resolveSkillLink(s *Server, ctx context.Context, a *Admission, ref skillContentLink) (string, error) {
	name, arg, err := ref.arguments()
	if err != nil {
		return "", err
	}
	missing := locale.T(locale.EN, "tool.skills.content-unavailable")
	if a.allowed[name] != "skills" {
		return missing, nil
	}
	c := toolClient(s, a, "skills")
	res, err := c.Invoke(ctx, thv1.InvokeReq{Run: a.Run, Digest: a.Digest, Toolset: "skills", Tool: name, Arguments: arg})
	if err != nil {
		switch herrors.CodeOf(err) {
		case herrors.CodeForbidden, herrors.CodeNotFound, herrors.CodeConflict, herrors.CodeStale, herrors.CodeInvalid:
			return missing, nil
		default:
			return "", fmt.Errorf("resolve skill link: %w", err)
		}
	}
	return hydratedSkillContent(name, res.Result)
}

func hydratedSkillContent(name string, result json.RawMessage) (string, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(result, &fields); err != nil || len(fields["result"]) == 0 {
		return "", fmt.Errorf("invalid resolved skill result")
	}
	if name != "skills_search" {
		return string(fields["result"]), nil
	}
	delete(fields, "skill_search")
	raw, err := json.Marshal(fields)
	if err != nil {
		return "", fmt.Errorf("encode live search results: %w", err)
	}
	return string(raw), nil
}

func extractSkillLink(msg map[string]json.RawMessage) (string, skillContentLink, bool) {
	var text string
	var link skillContentLink
	if string(msg["role"]) != `"tool"` || json.Unmarshal(msg["content"], &text) != nil {
		return "", link, false
	}
	if err := json.Unmarshal([]byte(text), &link); err != nil {
		return "", link, false
	}
	return text, link, link.valid()
}
