package svc

import (
	"context"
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
	now := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	deadline, _ := ctx.Deadline()
	recipe := leaseTestRecipe([]string{"api.example.com:443", ".example.org:8443"})
	const call = "call-one"
	lease := connectorProxyLease(ctx, recipe, call, now)
	if lease.Call != call {
		t.Fatalf("lease call = %q, want %q", lease.Call, call)
	}
	if lease.Recipe != recipe.ContentDigest() {
		t.Fatalf("lease names %q, want the recipe digest", lease.Recipe)
	}
	if len(lease.Hosts) != 2 || lease.Hosts[0] != "api.example.com:443" {
		t.Fatalf("lease hosts %v do not match the recipe", lease.Hosts)
	}
	if lease.Expires != deadline.Unix() {
		t.Fatalf("lease expiry %d exceeds its call deadline %v", lease.Expires, deadline)
	}
	if cap := connectorProxyLease(t.Context(), recipe, call, now); cap.Expires != now.Add(ev1.ProxyLeaseLifetime).Unix() {
		t.Fatalf("unbounded request got unexpected lease expiry %d", cap.Expires)
	}
}

func TestLeaseConnectorProxySkipsHostlessRecipes(t *testing.T) {
	t.Parallel()
	s := &Server{}
	recipe := leaseTestRecipe(nil)
	profile := recipe.WorkerProfile()
	if release, err := leaseConnectorProxy(t.Context(), s, recipe, &profile, "hostless"); err != nil || release() != nil {
		t.Fatal(err)
	}
	if profile.OCI != nil && profile.OCI.ProxyLease != "" {
		t.Fatal("a hostless recipe received an egress lease")
	}
}
