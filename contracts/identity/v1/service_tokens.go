package v1

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"sync"
	"time"

	"github.com/letya999/h-hub/shared/httpapi"
)

func NewServiceTokens(url, sub string, key ed25519.PrivateKey, now func() time.Time) *ServiceTokens {
	return &ServiceTokens{url: url, sub: sub, key: key, now: now, cache: map[string]cachedServiceToken{}}
}

// ServiceTokens issues and caches service tokens per audience.
type ServiceTokens struct {
	url   string
	key   ed25519.PrivateKey
	sub   string
	now   func() time.Time
	mu    sync.Mutex
	cache map[string]cachedServiceToken
	seq   int64
}

type cachedServiceToken struct {
	token string
	exp   int64
}

// Token returns a service token for aud, minting when the cached one
// is within a minute of expiry. IssueServiceToken is proof-signed,
// so the client itself carries no token.
func (t *ServiceTokens) Token(ctx context.Context, aud string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c, ok := t.cache[aud]
	if ok && c.exp > t.now().Unix()+60 {
		return c.token, nil
	}
	t.seq++
	cl := &Client{T: HTTP{C: httpapi.NewClient(t.url, "")}}
	res, err := cl.IssueServiceToken(ctx, t.sub, aud,
		fmt.Sprintf("%s-%d-%d", t.sub, t.now().Unix(), t.seq), t.key)
	if err != nil {
		return "", fmt.Errorf("issue service token %s: %w", aud, err)
	}
	t.cache[aud] = cachedServiceToken{token: res.Token, exp: res.ExpiresAt}
	return res.Token, nil
}
