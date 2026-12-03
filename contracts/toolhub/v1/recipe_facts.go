package v1

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	mv1 "github.com/letya999/h-hub/contracts/model/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

// RecipeFactsPrompt identifies the bounded fact-selection request on model-gateway.
const RecipeFactsPrompt = "Select the supplied fact IDs for the connector recipe. Return one JSON object with only a facts array. Include each required fact exactly once."

type RecipeFact struct {
	ID         string            `json:"id"`
	Part       string            `json:"part"`
	Provenance string            `json:"provenance"`
	Anchor     string            `json:"anchor,omitempty"`
	Type       string            `json:"type,omitempty"`
	Fields     []RecipeFieldFact `json:"fields,omitempty"`
}

type RecipeFieldFact struct {
	Type      string `json:"type"`
	Required  bool   `json:"required"`
	Sensitive bool   `json:"sensitive"`
}

type RecipeFactSelection struct {
	Facts []string `json:"facts"`
}

func RecipeSourceAnchor(source string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(source)))
}

func recipeFacts(r Recipe) []RecipeFact {
	launch := "oci-config"
	switch r.Packaging.Kind {
	case "remote":
		launch = "endpoint-record"
	case "mcpb":
		launch = "mcpb-manifest"
	case "git":
		launch = "pinned-git-tree"
	}
	facts := []RecipeFact{
		{ID: "source", Part: "source", Provenance: "catalog-record", Anchor: RecipeSourceAnchor(r.Source)},
		{ID: "packaging", Part: "packaging", Provenance: "catalog-record", Type: r.Packaging.Kind},
		{ID: "transport", Part: "transport", Provenance: "catalog-record", Type: r.Transport},
		{ID: "launch", Part: "launch", Provenance: launch},
		{ID: "inventory", Part: "inventory", Provenance: "catalog-record"},
	}
	for i, requirement := range r.Requirements {
		fact := RecipeFact{ID: fmt.Sprintf("access-%d", i+1), Part: "requirement", Provenance: "access-declaration", Type: requirement.Delivery.Kind}
		for _, field := range requirement.Fields {
			fact.Fields = append(fact.Fields, RecipeFieldFact{Type: field.Kind, Required: field.Required, Sensitive: field.Sensitive})
		}
		facts = append(facts, fact)
	}
	return facts
}

func RecipeModelRequest(r Recipe) (json.RawMessage, error) {
	if r.Source == "" || !r.Compatible() {
		return nil, herrors.New(herrors.CodeInvalid, "err.connector-launch-config")
	}
	return recipeFactsRequest(recipeFacts(r))
}

func VerifyRecipeModelResponse(r Recipe, res mv1.CompleteResp) error {
	return checkFactSelection(recipeFacts(r), res.Response)
}

func ComposePendingConnectorDraft(ctx context.Context, run string, review ConnectorReview,
	complete func(context.Context, mv1.CompleteReq) (mv1.CompleteResp, error)) error {
	if review.Installed {
		return nil
	}
	recipe := review.Recipe
	raw, err := RecipeModelRequest(recipe)
	if err != nil {
		return fmt.Errorf("compose connector facts: %w", err)
	}
	selected, err := complete(ctx, mv1.CompleteReq{Run: run, Request: raw})
	if err != nil {
		return fmt.Errorf("compose connector draft: %w", err)
	}
	return VerifyRecipeModelResponse(recipe, selected)
}

func recipeFactsRequest(facts []RecipeFact) (json.RawMessage, error) {
	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	data, err := json.Marshal(facts)
	if err != nil {
		return nil, fmt.Errorf("encode normalized recipe facts: %w", err)
	}
	input := struct {
		Messages       []message         `json:"messages"`
		ResponseFormat map[string]string `json:"response_format"`
		MaxTokens      int               `json:"max_tokens"`
	}{[]message{{"system", RecipeFactsPrompt}, {"user", string(data)}}, map[string]string{"type": "json_object"}, 256}
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("encode recipe composition request: %w", err)
	}
	return raw, nil
}

func checkFactSelection(facts []RecipeFact, raw json.RawMessage) error {
	var result struct {
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || len(result.Choices) != 1 {
		return herrors.New(herrors.CodeInvalid, "err.connector-model-draft")
	}
	selection := RecipeFactSelection{}
	decoder := json.NewDecoder(strings.NewReader(result.Choices[0].Message.Content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&selection); err != nil || !errors.Is(decoder.Decode(new(any)), io.EOF) {
		return herrors.New(herrors.CodeInvalid, "err.connector-model-draft")
	}
	want := make([]string, len(facts))
	for i := range facts {
		want[i] = facts[i].ID
	}
	slices.Sort(want)
	slices.Sort(selection.Facts)
	if !slices.Equal(want, selection.Facts) {
		return herrors.New(herrors.CodeInvalid, "err.connector-model-draft")
	}
	return nil
}
