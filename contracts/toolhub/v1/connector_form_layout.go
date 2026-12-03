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

const formLayoutPrompt = `Group and order credential fields within the supplied form screens. Return only {"screens":[{"step":"input","template":"fields","groups":[["field-id"]]},{"step":"check","template":"progress"}]}. Keep each screen's step and template, and use each provided field ID exactly once on its screen.`

func ComposeCredentialFormLayout(ctx context.Context, run string, form cv1.FormDefinition,
	complete func(context.Context, mv1.CompleteReq) (mv1.CompleteResp, error)) []cv1.FormScreen {
	if len(form.Fields) < 2 && len(form.Methods) == 0 {
		return nil
	}
	input, err := json.Marshal(form.StandardScreens(len(form.Methods) != 0))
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
	return validateFormScreens(form, reply.Response)
}

func validateFormScreens(form cv1.FormDefinition, raw []byte) []cv1.FormScreen {
	var reply struct {
		Choices []struct {
			Message struct{ Content string }
		}
	}
	if json.Unmarshal(raw, &reply) != nil || len(reply.Choices) != 1 {
		return nil
	}
	var layout struct{ Screens []cv1.FormScreen }
	decoder := json.NewDecoder(strings.NewReader(reply.Choices[0].Message.Content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&layout); err != nil || decoder.Decode(new(any)) != io.EOF {
		return nil
	}
	form.Screens = layout.Screens
	if !form.ValidScreens(len(form.Methods) != 0) {
		return nil
	}
	return form.Screens
}
