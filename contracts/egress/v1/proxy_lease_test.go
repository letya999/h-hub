package v1

import (
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/letya999/h-hub/shared/auth"
)

func leaseKeys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestProxyLeaseRoundTripAndExpiry(t *testing.T) {
	t.Parallel()
	pub, priv := leaseKeys(t)
	now := time.Unix(1_800_000_000, 0)
	lease := ProxyLease{Call: t.Name(), Recipe: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Hosts: []string{"api.example.com:443", ".example.org:443"}, Expires: now.Add(2 * time.Minute).Unix()}
	token, err := MintProxyLease(priv, lease)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := OpenProxyLease(pub, token, now)
	if err != nil || opened.Recipe != lease.Recipe || len(opened.Hosts) != 2 {
		t.Fatalf("lease did not round trip: %v", err)
	}
	if _, err := OpenProxyLease(pub, token, now.Add(2*time.Minute)); err == nil {
		t.Fatal("an expired lease still opens")
	}
	foreign, _ := leaseKeys(t)
	if _, err := OpenProxyLease(foreign, token, now); err == nil {
		t.Fatal("a lease verifies under a foreign key")
	}
	lease.Expires++
	token, err = MintProxyLease(priv, lease)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenProxyLease(pub, token, now); err == nil {
		t.Fatal("a signed lease exceeded the two-minute bound")
	}
}

func TestProxyLeaseAllowsOnlyListedDestinations(t *testing.T) {
	t.Parallel()
	lease := ProxyLease{Hosts: []string{"api.example.com:443", ".example.org:443", "exact.test:8443"}}
	allowed := map[string]bool{
		"api.example.com:443":      true,
		"example.org:443":          true,
		"deep.example.org:443":     true,
		"exact.test:8443":          true,
		"example.com:443":          false,
		"otherapi.example.com:443": false,
		"api.example.com:8443":     false,
		"exact.test:443":           false,
		"notexample.org:443":       false,
	}
	for target, want := range allowed {
		host, port, _ := SplitLeaseHost(target)
		if got := lease.Allows(host, port); got != want {
			t.Fatalf("%s allowed=%v want %v", target, got, want)
		}
	}
}

func TestMintProxyLeaseRefusesMalformedHosts(t *testing.T) {
	t.Parallel()
	_, priv := leaseKeys(t)
	lease := ProxyLease{Call: t.Name(), Recipe: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Hosts: []string{"no-port"}, Expires: time.Now().Add(time.Minute).Unix()}
	if _, err := MintProxyLease(priv, lease); err == nil {
		t.Fatal("a host without a port was minted")
	}
}

func TestLeaseRejectsWideCIDR(t *testing.T) {
	t.Parallel()
	now := time.Now()
	pub, priv := leaseKeys(t)
	lease := ProxyLease{Call: t.Name(), Recipe: strings.Repeat("a", 64), Expires: now.Add(time.Minute).Unix(),
		Hosts: []string{"198.18.0.0/20:443", "[2001:db8::/32]:443"}}
	token, err := MintProxyLease(priv, lease)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := OpenProxyLease(pub, token, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		host, port string
		want       bool
	}{
		{"198.18.15.255", "443", true},
		{"2001:db8::2", "443", true},
		{"198.18.0.1.", "443", false},
		{"198.18.16.0", "443", false},
		{"2001:db9::2", "443", false},
		{"198.18.0.1", "8443", false},
	} {
		if got := opened.Allows(tc.host, tc.port); got != tc.want {
			t.Errorf("lease allow %s port %s = %t, want %t", tc.host, tc.port, got, tc.want)
		}
	}
	for _, wide := range []string{"198.18.0.0/19:443", "[2001:db8::/31]:443", "[::ffff:198.18.0.0/96]:443"} {
		lease.Hosts = []string{wide, "api.example.com:443"}
		if _, err := MintProxyLease(priv, lease); err == nil {
			t.Errorf("minted an oversized lease: %s", wide)
		}
		body, err := json.Marshal(lease)
		if err != nil {
			t.Fatal(err)
		}
		signed, err := auth.Sign(priv, proxyLeasePurpose, body)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := OpenProxyLease(pub, signed, now); err == nil {
			t.Errorf("opened an oversized lease: %s", wide)
		}
	}
}
