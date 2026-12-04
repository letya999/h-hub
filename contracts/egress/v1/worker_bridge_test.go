package v1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWorkerBridgeRefusesNonCanonicalRequests(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	calls := 0
	h := workerBridgeHandler(ctx, func(_ context.Context, route, query string) (ConnectorReadResp, error) {
		calls++
		if route != "/local/records/123" || query != "limit=100" {
			t.Errorf("forwarded %q with query %q", route, query)
		}
		return ConnectorReadResp{Status: http.StatusOK, Body: []byte(`{"id":123}`)}, nil
	})
	for _, path := range []string{"/local/records/../123", "/local/records/%2F"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusForbidden {
			t.Fatalf("allowed noncanonical route %q", path)
		}
	}
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/local/records/123?limit=100", nil))
	if calls != 1 {
		t.Fatalf("bridge called the peer %d times", calls)
	}
}

func TestConnectorQueryAllowsOnlyReviewedKeys(t *testing.T) {
	t.Parallel()
	access := ConnectorAccess{ConnectorDestination: ConnectorDestination{QueryKeys: []string{"limit", "cursor"}}}
	if got, ok := access.NormalizeQuery("limit=100&cursor=a%2Bb"); !ok || got != "cursor=a%2Bb&limit=100" {
		t.Fatalf("approved query was refused: %q", got)
	}
	for _, raw := range []string{"token=payload", "limit=100;token=payload", "cursor=%"} {
		if _, ok := access.NormalizeQuery(raw); ok {
			t.Fatalf("undeclared or invalid query was accepted: %q", raw)
		}
	}
	if _, ok := (ConnectorAccess{}).NormalizeQuery("limit=100"); ok {
		t.Fatal("existing recipe inherited a query permission")
	}
}
