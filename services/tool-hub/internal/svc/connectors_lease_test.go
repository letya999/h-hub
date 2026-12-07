package svc

import (
	"crypto/ed25519"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func leaseTestRecipe(hosts []string) thv1.Recipe {
	var recipe thv1.Recipe
	recipe.Network.Hosts = hosts
	return recipe
}

func TestLeaseConnectorProxyMintsReviewedHosts(t *testing.T) {
	t.Parallel()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s := &Server{deps: Deps{SelfKey: priv, Now: func() time.Time { return now }}}
	recipe := leaseTestRecipe([]string{"api.example.com:443", ".example.org:8443"})
	profile := recipe.WorkerProfile()
	if err := leaseConnectorProxy(s, recipe, &profile); err != nil {
		t.Fatal(err)
	}
	if profile.OCI == nil || profile.OCI.ProxyLease == "" {
		t.Fatal("a hosted recipe launched without a lease")
	}
	lease, err := ev1.OpenProxyLease(pub, profile.OCI.ProxyLease, now)
	if err != nil {
		t.Fatalf("the minted lease does not verify: %v", err)
	}
	if lease.Recipe != recipe.ContentDigest() {
		t.Fatalf("lease names %q, want the recipe digest", lease.Recipe)
	}
	if len(lease.Hosts) != 2 || lease.Hosts[0] != "api.example.com:443" {
		t.Fatalf("lease hosts %v do not match the recipe", lease.Hosts)
	}
	if lease.Expires != now.Add(2*time.Hour).Unix() {
		t.Fatalf("lease expiry %d is not the worker maximum age", lease.Expires)
	}
}

func TestLeaseConnectorProxySkipsHostlessRecipes(t *testing.T) {
	t.Parallel()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{deps: Deps{SelfKey: priv, Now: time.Now}}
	recipe := leaseTestRecipe(nil)
	profile := recipe.WorkerProfile()
	if err := leaseConnectorProxy(s, recipe, &profile); err != nil {
		t.Fatal(err)
	}
	if profile.OCI != nil && profile.OCI.ProxyLease != "" {
		t.Fatal("a hostless recipe received an egress lease")
	}
}
