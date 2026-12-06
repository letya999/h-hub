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
	"time"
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
	addresses, err := resolvePublic(ctx, host)
	if err != nil {
		return nil, err
	}
	return dialAddresses(ctx, network, port, addresses)
}

func resolvePublic(ctx context.Context, host string) ([]netip.Addr, error) {
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 {
		return nil, fmt.Errorf("could not resolve HTTPS peer")
	}
	if slices.ContainsFunc(addresses, func(ip netip.Addr) bool { return !publicIP(ip) }) {
		return nil, fmt.Errorf("non-public HTTPS peer")
	}
	return addresses, nil
}

func resolvePeer(ctx context.Context, host string, private bool) ([]netip.Addr, error) {
	if !private {
		return resolvePublic(ctx, host)
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 || slices.ContainsFunc(addresses, func(ip netip.Addr) bool { return !ip.Unmap().IsPrivate() }) {
		return nil, fmt.Errorf("private peer did not resolve to private addresses")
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
		return nil, upstreamStatus(resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(body)) > limit {
		return nil, fmt.Errorf("invalid upstream response size or body")
	}
	return body, nil
}
