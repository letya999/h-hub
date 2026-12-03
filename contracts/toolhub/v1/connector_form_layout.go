package v1

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	mv1 "github.com/letya999/h-hub/contracts/model/v1"
)

const formLayoutPrompt = `Group and order credential fields for a form. Return only {"groups":[["field-id"]]}. Use each provided field ID exactly once.`

func ComposeCredentialFormLayout(ctx context.Context, run string, form cv1.FormDefinition,
	complete func(context.Context, mv1.CompleteReq) (mv1.CompleteResp, error)) [][]string {
	if len(form.Fields) < 2 {
		return nil
	}
	ids := make([]string, 0, len(form.Fields))
	for _, field := range form.Fields {
		ids = append(ids, field.ID)
	}
	input, err := json.Marshal(ids)
	if err != nil {
		return nil
	}
	raw, err := json.Marshal(map[string]any{
		"messages":        []map[string]string{{"role": "system", "content": formLayoutPrompt}, {"role": "user", "content": string(input)}},
		"response_format": map[string]string{"type": "json_object"}, "max_tokens": 128,
	})
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	reply, err := complete(ctx, mv1.CompleteReq{Run: run, Request: raw})
	if err != nil {
		return nil
	}
	return validateFormGroups(form, reply.Response)
}

func validateFormGroups(form cv1.FormDefinition, raw []byte) [][]string {
	var reply struct {
		Choices []struct {
			Message struct{ Content string }
		}
	}
	if json.Unmarshal(raw, &reply) != nil || len(reply.Choices) != 1 {
		return nil
	}
	var layout struct{ Groups [][]string }
	decoder := json.NewDecoder(strings.NewReader(reply.Choices[0].Message.Content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&layout); err != nil || decoder.Decode(new(any)) != io.EOF {
		return nil
	}
	form.Groups = layout.Groups
	if !form.ValidGroups() {
		return nil
	}
	return form.Groups
}
