package svc

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"time"

	herrors "github.com/letya999/h-hub/shared/errors"
)

const maxResponse = 1 << 20

var specialUse = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !slices.ContainsFunc(specialUse, func(p netip.Prefix) bool {
		return p.Contains(ip)
	})
}

func publicURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 1024 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.Fragment != "" || u.Port() != "" || u.Opaque != "" {
		return nil, fmt.Errorf("invalid HTTPS endpoint")
	}
	return u, nil
}

func dialPublic(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port != "443" {
		return nil, fmt.Errorf("invalid HTTPS peer")
	}
	addresses, err := resolvePeer(ctx, host, false)
	if err != nil {
		return nil, err
	}
	return dialAddresses(ctx, network, port, addresses)
}

func resolvePeer(ctx context.Context, host string, private bool) ([]netip.Addr, error) {
	allowed := publicIP
	if private {
		allowed = func(ip netip.Addr) bool { return ip.Unmap().IsPrivate() }
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 || slices.ContainsFunc(addresses, func(ip netip.Addr) bool { return !allowed(ip) }) {
		return nil, fmt.Errorf("peer did not resolve to permitted addresses")
	}
	return addresses, nil
}

func dialAddresses(ctx context.Context, network, port string, addresses []netip.Addr) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 4 * time.Second}
	var last error
	for _, ip := range addresses {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, fmt.Errorf("dial approved HTTPS peer: %w", last)
}

func publicClient(redirectHosts ...string) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DialContext: dialPublic, TLSHandshakeTimeout: 4 * time.Second, DisableKeepAlives: true,
	}, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		u, err := publicURL(r.URL.String())
		if err != nil || len(via) > 2 || !slices.Contains(redirectHosts, u.Host) {
			return http.ErrUseLastResponse
		}
		r.Header.Del("Authorization")
		return nil
	}}
}

type upstreamStatus int

func (s upstreamStatus) Error() string { return fmt.Sprintf("upstream returned HTTP %d", s) }

func download(ctx context.Context, client *http.Client, address string, header http.Header) ([]byte, error) {
	return downloadLimit(ctx, client, address, header, maxResponse)
}

func downloadLimit(ctx context.Context, client *http.Client, address string, header http.Header, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("outbound request: %w", err)
	}
	req.Header = header
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("outbound request failed: %w", err)
	}
	return readDownload(resp, limit)
}

func readDownload(resp *http.Response, limit int64) ([]byte, error) {
	defer resp.Body.Close() //nolint:errcheck // scoped response reader
	if resp.StatusCode != http.StatusOK {
		if refusal := githubRateLimit(resp); refusal != nil {
			return nil, refusal
		}
		return nil, upstreamStatus(resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read upstream response: %w", err)
	}
	if int64(len(body)) > limit {
		e := herrors.New(herrors.CodeInvalid, "err.upstream-size")
		e.Args = map[string]any{"bytes": limit}
		return nil, e
	}
	return body, nil
}

func githubRateLimit(resp *http.Response) *herrors.Error {
	if resp.Request == nil || resp.Request.URL.Hostname() != "api.github.com" {
		return nil
	}
	h := resp.Header
	if resp.StatusCode != http.StatusTooManyRequests &&
		(resp.StatusCode != http.StatusForbidden || h.Get("X-RateLimit-Remaining") != "0" && h.Get("Retry-After") == "") {
		return nil
	}
	return herrors.New(herrors.CodeCapacity, "err.github-rate-limit").With("reset", githubResetTime(h))
}

func githubResetTime(h http.Header) string {
	if value := h.Get("Retry-After"); value != "" {
		if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 && seconds <= 86400 {
			return time.Now().Add(time.Duration(seconds) * time.Second).UTC().Format(time.RFC3339)
		}
		if when, err := http.ParseTime(value); err == nil {
			return when.UTC().Format(time.RFC3339)
		}
	}
	if unix, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil && unix > 0 {
		return time.Unix(unix, 0).UTC().Format(time.RFC3339)
	}
	return "—"
}
