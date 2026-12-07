package svc

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const maxOpenProxyLeases = 256

type ProxyLeases struct {
	mu      sync.Mutex
	byToken map[[sha256.Size]byte]registeredLease
}

type registeredLease struct {
	spec     ev1.ProxyLease
	lifetime context.Context
	cancel   context.CancelFunc
}

func NewProxyLeases() *ProxyLeases {
	return &ProxyLeases{byToken: make(map[[sha256.Size]byte]registeredLease)}
}

func (l *ProxyLeases) get(token string) registeredLease {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.byToken[sha256.Sum256([]byte(token))]
}

func (l *ProxyLeases) update(req ev1.ProxyLeaseControl, spec ev1.ProxyLease, now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, entry := range l.byToken {
		if entry.spec.Expires <= now.Unix() {
			entry.cancel()
			delete(l.byToken, key)
		}
	}
	key := sha256.Sum256([]byte(req.Token))
	entry, exists := l.byToken[key]
	if exists {
		if req.Action == ev1.CloseProxyLease {
			entry.cancel()
			return nil
		}
		if entry.lifetime.Err() != nil {
			return herrors.ErrStale
		}
		return nil
	}
	if len(l.byToken) >= maxOpenProxyLeases {
		return herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Unix(spec.Expires, 0))
	if req.Action == ev1.CloseProxyLease {
		cancel()
	}
	l.byToken[key] = registeredLease{spec: spec, lifetime: ctx, cancel: cancel}
	return nil
}

func (c Credentials) controlProxyLease(_ context.Context, req ev1.ProxyLeaseControl) (struct{}, error) {
	if c.ProxyLeases == nil {
		return struct{}{}, herrors.New(herrors.CodeUnavailable, "err.unavailable")
	}
	if req.Action != ev1.OpenProxyLeaseAction && req.Action != ev1.CloseProxyLease {
		return struct{}{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	now := time.Now()
	spec, err := ev1.OpenProxyLease(c.Reviewer, req.Token, now)
	if err != nil {
		var detail *herrors.Error
		if req.Action == ev1.CloseProxyLease && errors.As(err, &detail) && detail.Details["reason"] == "expired" {
			return struct{}{}, nil
		}
		return struct{}{}, fmt.Errorf("verify proxy lease: %w", err)
	}
	return struct{}{}, c.ProxyLeases.update(req, spec, now)
}
