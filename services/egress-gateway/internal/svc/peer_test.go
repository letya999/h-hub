package svc

import (
	"net"
	"net/netip"
	"testing"

	"github.com/letya999/h-hub/shared/testkit"
)

func TestToolEgressEnforcesReviewedPeer(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.recipe-hosts", "adr.tool-egress.reviewed-peer")
	for _, host := range []string{"127.0.0.1", "::ffff:127.0.0.1", "169.254.169.254", "100.100.100.200", "10.1.2.3", "::1"} {
		t.Run(host, func(t *testing.T) {
			t.Parallel()
			conn, err := dialPublic(t.Context(), "tcp", net.JoinHostPort(host, "443"))
			if err == nil {
				if closeErr := conn.Close(); closeErr != nil {
					t.Error(closeErr)
				}
				t.Fatalf("public route dialed reserved host %s", host)
			}
			testkit.Deny(t, "adr.tool-egress.reviewed-peer", !publicIP(netip.MustParseAddr(host)))
		})
	}
	if !publicIP(netip.MustParseAddr("1.1.1.1")) {
		t.Fatal("public addresses were blocked wholesale")
	}
	testkit.Deny(t, "sys.recipe-hosts", !publicIP(netip.MustParseAddr("169.254.169.254")))
}

func TestPrivateMCPPinsAnExactPeer(t *testing.T) {
	t.Parallel()
	peer, err := ReviewedPrivateMCP("https://mcp.local/mcp|192.168.10.8")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer.dial(t.Context(), "tcp", "unreviewed.local:443"); err == nil {
		t.Fatal("private route accepted a different host")
	}
	if _, err := ReviewedPrivateMCP("https://mcp.local/mcp|169.254.169.254"); err == nil {
		t.Fatal("metadata address accepted as private MCP")
	}
}
