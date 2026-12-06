package svc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/locale"
)

func TestConnectorUnavailableRetainsTheServiceError(t *testing.T) {
	t.Parallel()
	response := httptest.NewRecorder()
	err := writeToolRefusal(response, herrors.New(herrors.CodeUnavailable, "GitHub returned HTTP 503"), true)
	const result = `{"code":"unavailable","error":"GitHub returned HTTP 503","reason":"GitHub returned HTTP 503","retryable":false}` + "\n"
	if err != nil || response.Code != http.StatusOK || response.Body.String() != result {
		t.Fatalf("connector failure changed in transit: status %d, result %s, error %v", response.Code, response.Body, err)
	}
}

func TestToolRefusalPreservesScannerCoordinates(t *testing.T) {
	t.Parallel()
	wireMessage := locale.T(locale.EN, "err.skill-scan")
	refusal := herrors.New(herrors.CodeInvalid, wireMessage).
		With("file", "notes.md").With("line", float64(2)).With("rule", "secret-like").
		With("internal", "excluded detail")
	response := httptest.NewRecorder()
	if err := writeToolRefusal(response, refusal, false); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Details map[string]any `json:"details"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	d := result.Details
	if len(d) != 3 || d["file"] != "notes.md" || d["line"] != float64(2) || d["rule"] != "secret-like" {
		t.Fatal("tool refusal must preserve only the scanner coordinates")
	}
}
