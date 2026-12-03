package v1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mv1 "github.com/letya999/h-hub/contracts/model/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestComposeCatalogRecipeKeepsPrivateSourceDataOut(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-recipe-contract.evidenced-recipe")
	const canary = "fixture-value-outside-model"
	r := Recipe{Registry: "test", Name: "readonly", Version: "1", Source: "catalog-private-" + canary,
		Packaging: RecipePackaging{Kind: "oci", Image: "fixture.local/connector@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
		Transport: "stdio", Launch: RecipeLaunch{Argv: []string{"/server", canary}, WorkDir: "/" + canary}}
	clean := make(chan bool, 1)
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var call mv1.CompleteReq
		if err := httpapi.Decode(req, &call); err != nil || call.Run != "fixture-run" {
			t.Error("expected the admitted run and bounded fact request", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		payload := string(call.Request)
		clean <- !strings.Contains(payload, canary) && !strings.Contains(payload, r.Packaging.Image)
		raw := modelFactResponse(t, `{"facts":["transport","inventory","launch","source","packaging"]}`)
		httpapi.WriteJSON(w, mv1.CompleteResp{Response: raw})
	}))
	t.Cleanup(peer.Close)
	model := mv1.Client{T: mv1.HTTP{C: httpapi.NewClient(peer.URL, "synthetic")}}
	request, err := RecipeModelRequest(r)
	if err != nil {
		t.Fatal(err)
	}
	res, err := model.Complete(t.Context(), mv1.CompleteReq{Run: "fixture-run", Request: request})
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyRecipeModelResponse(r, res); err != nil {
		t.Fatal(err)
	}
	testkit.Deny(t, "adr.connector-recipe-contract.evidenced-recipe", <-clean)
}

func TestRecipeFactSelectionRefusesInventedOrMissingFacts(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.connector-recipe-contract.evidenced-recipe")
	if _, err := RecipeModelRequest(Recipe{}); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("unresolved source opened a draft: %v", err)
	}
	for _, body := range []string{
		`{"facts":["transport","inventory","launch","source","packaging","invented-secret-field"]}`,
		`{"facts":["inventory","launch","source","packaging"]}`,
		`{"facts":["transport","inventory","launch","source","packaging"],"fields":[]}`,
	} {
		err := checkFactSelection(recipeFacts(Recipe{}), modelFactResponse(t, body))
		testkit.Deny(t, "adr.connector-recipe-contract.evidenced-recipe", herrors.CodeOf(err) == herrors.CodeInvalid)
	}
}

func modelFactResponse(t *testing.T, content string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"choices": []map[string]any{{"message": map[string]string{"content": content}}}})
	if err != nil {
		t.Error(err)
	}
	return raw
}
