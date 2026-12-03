package v1

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/letya999/h-hub/shared/httpapi"
)

type forwardedRun struct{}

func ForwardRun(r *http.Request, endpoint string) *http.Request {
	p := httpapi.PrincipalFrom(r.Context())
	if p == nil || p.Purpose != "run" || !slices.Contains(p.Aud, "model-gateway") {
		return r
	}
	token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer"))
	if token == "" || endpoint == "" {
		return r
	}
	client := Client{T: HTTP{C: httpapi.NewClientTimeout(endpoint, token, 8*time.Second)}}
	return r.WithContext(context.WithValue(r.Context(), forwardedRun{}, client))
}

func ForwardedRun(ctx context.Context) (Client, bool) {
	client, ok := ctx.Value(forwardedRun{}).(Client)
	return client, ok
}
