package v1

import (
	"crypto/ed25519"
	"testing"
	"time"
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
	lease := ProxyLease{Recipe: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Hosts: []string{"api.example.com:443", ".example.org:443"}, Expires: time.Now().Add(time.Minute).Unix()}
	token, err := MintProxyLease(priv, lease)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := OpenProxyLease(pub, token, time.Now())
	if err != nil || opened.Recipe != lease.Recipe || len(opened.Hosts) != 2 {
		t.Fatalf("lease did not round trip: %v", err)
	}
	if _, err := OpenProxyLease(pub, token, time.Now().Add(2*time.Minute)); err == nil {
		t.Fatal("an expired lease still opens")
	}
	foreign, _ := leaseKeys(t)
	if _, err := OpenProxyLease(foreign, token, time.Now()); err == nil {
		t.Fatal("a lease verifies under a foreign key")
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
	lease := ProxyLease{Recipe: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Hosts: []string{"no-port"}, Expires: time.Now().Add(time.Minute).Unix()}
	if _, err := MintProxyLease(priv, lease); err == nil {
		t.Fatal("a host without a port was minted")
	}
}
