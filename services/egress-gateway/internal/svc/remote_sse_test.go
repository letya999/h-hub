package svc

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

func TestLegacySSENeverSendsCredentialsToAnAnnouncedUnreviewedRoute(t *testing.T) {
	t.Parallel()
	foreign := atomic.Int32{}
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { foreign.Add(1) }))
	t.Cleanup(other.Close)
	for _, route := range []string{other.URL + "/messages?sessionid=fixture", "/other?sessionid=fixture",
		"/messages?sessionid=fixture&extra=target", "/messages?sessionid=fixture&sessionid=other"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			checkUnreviewedSSEAnnouncement(t, route)
		})
	}
	t.Cleanup(func() {
		if foreign.Load() != 0 {
			t.Error("unreviewed origin got an SSE POST")
		}
	})
}

func checkUnreviewedSSEAnnouncement(t *testing.T, route string) {
	t.Helper()
	posted := atomic.Int32{}
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			posted.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("reviewed stream missed authorization")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if _, err := fmt.Fprintf(w, "event: endpoint\ndata: %s\n\n", route); err != nil {
			t.Error(err)
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Error(err)
		}
		<-r.Context().Done()
	}))
	t.Cleanup(peer.Close)
	r := ev1.RemoteReq{URL: peer.URL + "/sse", SSE: &ev1.SSEMessages{Path: "/messages", Query: "sessionid"}}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	_, err := useRemoteHeaders(ctx, r, peer.Client(), http.Header{"Authorization": {"Bearer synthetic-sse-proof"}})
	if err == nil || posted.Load() != 0 {
		t.Fatalf("unreviewed SSE message target received a request: %v", err)
	}
}

func TestLegacySSEOnlyAcceptsTheReviewedMethodAndPath(t *testing.T) {
	t.Parallel()
	const endpoint = "https://example.com/sse"
	peer := mcpPeer{endpoint: endpoint, sse: &ev1.SSEMessages{Path: "/messages", Query: "session_id"}}
	for _, tc := range []struct{ method, url string }{
		{http.MethodGet, endpoint},
		{http.MethodPost, "https://example.com/messages?session_id=abc-123"},
	} {
		r, err := http.NewRequestWithContext(t.Context(), tc.method, tc.url, http.NoBody)
		if err != nil || !peer.allows(r) {
			t.Errorf("reviewed request refused: %v", err)
		}
	}
}
