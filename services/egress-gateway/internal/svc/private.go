package svc

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

type PrivateMCP struct {
	Endpoint, host string
	addr           netip.Addr
}

// ReviewedPrivateMCP accepts one operator-installed URL and IP separated by "|" .
func ReviewedPrivateMCP(raw string) (PrivateMCP, error) {
	if raw == "" {
		return PrivateMCP{}, nil
	}
	endpoint, ip, ok := strings.Cut(raw, "|")
	u, err := url.Parse(endpoint)
	if !ok || err != nil {
		return PrivateMCP{}, fmt.Errorf("private MCP requires an exact HTTPS URL and IP")
	}
	if _, err := remoteURL(endpoint); err != nil {
		return PrivateMCP{}, err
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.IsPrivate() || addr.Zone() != "" {
		return PrivateMCP{}, fmt.Errorf("private MCP requires a private IP address")
	}
	return PrivateMCP{Endpoint: endpoint, host: u.Hostname(), addr: addr}, nil
}

func (p PrivateMCP) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if addr != net.JoinHostPort(p.host, "443") {
		return nil, fmt.Errorf("private MCP changed peer")
	}
	interfaces, err := net.InterfaceAddrs()
	if err != nil {
		return nil, fmt.Errorf("identify local network boundaries: %w", err)
	}
	for _, local := range interfaces {
		prefix, err := netip.ParsePrefix(local.String())
		if err != nil || prefix.Contains(p.addr) {
			return nil, fmt.Errorf("private MCP cannot reach a service network")
		}
	}
	return dialAddresses(ctx, network, "443", []netip.Addr{p.addr})
}
