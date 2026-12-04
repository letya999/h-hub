package svc

import (
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
)

const (
	formPOSTWindow     = time.Minute
	formPOSTPerIP      = 120
	formPOSTPerRequest = 90
	formPOSTMaxKeys    = 4096
)

type formPOSTLimits struct {
	mu       sync.Mutex
	until    time.Time
	ips      map[netip.Addr]int
	requests map[string]int
}

func secureFormMux(mux http.Handler, origin *url.URL) http.Handler {
	var limits formPOSTLimits
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Host, origin.Host) {
			if origin.Scheme == "https" {
				w.Header().Set("Strict-Transport-Security", "max-age=31536000")
			}
			if formPOSTLimited(&limits, r, time.Now()) {
				oauthBrowserHeaders(w)
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func formPOSTLimited(l *formPOSTLimits, r *http.Request, now time.Time) bool {
	route, ok := strings.CutPrefix(r.URL.Path, "/connector-form/")
	request, _, _ := strings.Cut(route, "/")
	if r.Method != http.MethodPost || !ok || !cv1.ValidConnectorRequest(request) {
		return false
	}
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	return err != nil || !l.admit(remote.Addr().Unmap(), request, now)
}

func (l *formPOSTLimits) admit(ip netip.Addr, request string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !now.Before(l.until) {
		l.until = now.Add(formPOSTWindow)
		l.ips = make(map[netip.Addr]int)
		l.requests = make(map[string]int)
	}
	if limitReached(l.ips, ip, formPOSTPerIP) || limitReached(l.requests, request, formPOSTPerRequest) {
		return false
	}
	l.ips[ip]++
	l.requests[request]++
	return true
}

func limitReached[T comparable](counts map[T]int, key T, max int) bool {
	count := counts[key]
	return count >= max || (count == 0 && len(counts) >= formPOSTMaxKeys)
}
