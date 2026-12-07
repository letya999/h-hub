package svc

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestCatalogRefusalLogsOneCorrelatedSanitizedRecord(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	verify := func(*http.Request) (httpapi.Principal, error) { return httpapi.Principal{Sub: "tool-hub"}, nil }
	httpHandler := Mux(verify, Credentials{}, log.New("egress-gateway", &output))
	transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
		// A real network hop rebuilds the server's context from the wire.
		res := httptest.NewRecorder()
		httpHandler.ServeHTTP(res, req.WithContext(context.Background()))
		return res.Result(), nil
	})
	client := ev1.Client{HTTP: httpapi.NewClientTransport("https://egress.local", "test", time.Second, transport)}
	ctx := log.Correlate(t.Context(), "test-run")
	source := "https://fixture.example/private-path?access=fixture-secret"
	_, err := client.ReadCatalog(ctx, ev1.CatalogReq{URL: source, Auth: "invalid-mode"})
	if herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("catalog refusal: %v", err)
	}
	assertCatalogRefusalLog(t, output.String(), log.RequestID(ctx))
}

func assertCatalogRefusalLog(t *testing.T, raw, wantID string) {
	t.Helper()
	var row struct {
		ID     string `json:"request_id"`
		Fields map[string]string
	}
	if err := json.Unmarshal([]byte(raw), &row); err != nil {
		t.Fatalf("expected exactly one structured line: %v", err)
	}
	if [4]string{row.ID, row.Fields["operation"], row.Fields["reason"], row.Fields["host"]} !=
		[4]string{wantID, ev1.ReadCatalogOp, "err.invalid-arg", "fixture.example"} ||
		strings.Contains(raw, "private-path") || strings.Contains(raw, "fixture-secret") {
		t.Fatalf("unexpected refusal log: %s", raw)
	}
}

func TestReviewedDispatchRejectsChangedDestinationAndCall(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.recipe-hosts")
	pub, signer, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	verified := 0
	caller := func(*http.Request) (httpapi.Principal, error) { return httpapi.Principal{Sub: "tool-hub"}, nil }
	boundary := reviewedOperation(caller, pub, func(_ context.Context, _ ev1.ConnectorReadReq) (ev1.ConnectorReadResp, error) {
		verified++
		return ev1.ConnectorReadResp{Status: http.StatusOK}, nil
	})
	request := ev1.ConnectorReadReq{Access: ev1.ConnectorAccess{Destination: ev1.ConnectorDestination{Kind: ev1.DestinationHTTPRead, Origin: "https://example.com"}}, Route: "/reviewed"}
	opts := ev1.DispatchSigner{Key: signer, Now: time.Now}
	if _, err := dispatchPeer(opts, boundary, nil).ConnectorRead(t.Context(), request, "approved-call"); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*http.Request, *ev1.ConnectorReadReq){
		func(_ *http.Request, r *ev1.ConnectorReadReq) {
			r.Access.Destination.Origin = "https://other.example.com"
		},
		func(_ *http.Request, r *ev1.ConnectorReadReq) { r.Route = "/undeclared" },
		func(req *http.Request, _ *ev1.ConnectorReadReq) { req.Header.Set("Idempotency-Key", "other-call") },
		func(_ *http.Request, r *ev1.ConnectorReadReq) { r.DispatchProof = "" },
	} {
		_, err := dispatchPeer(opts, boundary, mutate).ConnectorRead(t.Context(), request, "approved-call")
		testkit.Deny(t, "sys.recipe-hosts", herrors.CodeOf(err) == herrors.CodeForbidden && verified == 1)
	}
}

func dispatchPeer(signer ev1.DispatchSigner, boundary http.Handler,
	mutate func(*http.Request, *ev1.ConnectorReadReq)) ev1.Client {
	transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
		req = req.Clone(req.Context())
		if mutate != nil {
			var wire ev1.ConnectorReadReq
			if err := httpapi.Decode(req, &wire); err != nil {
				return nil, fmt.Errorf("decode dispatch fixture: %w", err)
			}
			mutate(req, &wire)
			body, err := json.Marshal(wire)
			if err != nil {
				return nil, fmt.Errorf("encode changed dispatch fixture: %w", err)
			}
			req.Body = io.NopCloser(bytes.NewReader(body))
		}
		response := httptest.NewRecorder()
		boundary.ServeHTTP(response, req)
		return response.Result(), nil
	})
	return ev1.Client{Dispatch: signer, HTTP: httpapi.NewClientTransport("https://egress.local", "test", time.Second, transport)}
}
