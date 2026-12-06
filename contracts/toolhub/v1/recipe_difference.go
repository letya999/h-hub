package v1

import (
	"cmp"
	"maps"
	"reflect"
	"slices"
	"strings"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
)

// RecipeDifferences identifies the reviewed parts that a revision changes.
func RecipeDifferences(before, after Recipe) []string {
	var changed []string
	if recipeHostsChanged(before, after) {
		changed = append(changed, "hosts")
	}
	if !slices.Equal(before.Launch.Environment, after.Launch.Environment) || !maps.Equal(recipeEnvironment(before), recipeEnvironment(after)) ||
		requirement(before).Builtin != requirement(after).Builtin {
		changed = append(changed, "environment")
	}
	if before.Transport != after.Transport || !reflect.DeepEqual(before.Packaging, after.Packaging) ||
		!reflect.DeepEqual(recipeLaunchWithoutAccess(before), recipeLaunchWithoutAccess(after)) {
		changed = append(changed, "launch")
	}
	if !maps.Equal(before.Inventory.Tools, after.Inventory.Tools) ||
		after.Inventory.Digest != "" && before.Inventory.Digest != after.Inventory.Digest {
		changed = append(changed, "inventory")
	}
	if !reflect.DeepEqual(before.Requirements, after.Requirements) {
		changed = append(changed, "verification")
	}
	return changed
}

func recipeHostsChanged(before, after Recipe) bool {
	a, ao, ap := credentialRecipient(before)
	b, bo, bp := credentialRecipient(after)
	return !slices.Equal(before.Launch.Hosts, after.Launch.Hosts) || before.Packaging.Endpoint != after.Packaging.Endpoint ||
		a != b || ao != bo || !slices.Equal(ap, bp)
}

func recipeChangeSummary(r Recipe, part string) string {
	switch part {
	case "hosts":
		hosts := slices.Clone(r.Launch.Hosts)
		if r.Packaging.Endpoint != "" {
			hosts = append(hosts, r.Packaging.Endpoint)
		}
		if recipient, _, _ := credentialRecipient(r); recipient != "" {
			hosts = append(hosts, recipient)
		}
		slices.Sort(hosts)
		return strings.Join(slices.Compact(hosts), ", ")
	case "environment":
		return recipeEnvironmentSummary(r)
	case "launch":
		parts := []string{r.Transport, r.Packaging.Image, r.Packaging.Commit, r.Launch.WorkDir}
		if len(r.Launch.Argv) != 0 {
			parts = append(parts, r.Launch.Argv[0])
		}
		return strings.TrimSpace(strings.Join(parts, " "))
	case "inventory":
		return strings.Join(slices.Sorted(maps.Keys(r.Inventory.Tools)), ", ")
	case "verification":
		if access := r.Access(); access != nil && access.Verification != nil {
			return access.Verification.Path + " " + access.Verification.Permission
		}
		if oauth := r.OAuth(); oauth != nil {
			return oauth.Issuer + " " + strings.Join(oauth.Scopes, ", ")
		}
	}
	return ""
}

func recipeEnvironmentSummary(r Recipe) string {
	names := make([]string, 0, len(r.Launch.Environment)+1)
	for _, entry := range r.Launch.Environment {
		name, _, _ := strings.Cut(entry, "=")
		names = append(names, name)
	}
	if env := ev1.WorkerEnvironment(r.Access()); env != "" {
		names = append(names, env)
	}
	return strings.Join(names, ", ")
}

func limitChangeSummary(s string) string {
	runes := []rune(s)
	if len(runes) <= 160 {
		return s
	}
	return string(runes[:160]) + "…"
}

func recipeLaunchWithoutAccess(r Recipe) RecipeLaunch {
	launch := r.Launch
	launch.Hosts, launch.Environment = nil, nil
	return launch
}

func credentialRecipient(r Recipe) (destination, operation string, routes []string) {
	if file := r.Launch.File; file != nil {
		return file.Recipient(), file.Tool, nil
	}
	if ssh := r.Launch.SSH; ssh != nil {
		return ssh.Address(), ssh.Tool, nil
	}
	if oauth := r.OAuth(); oauth != nil {
		return oauth.Resource, "mcp", nil
	}
	if access := r.Access(); access != nil {
		operation = "GET"
		if access.RemoteEndpoint != "" {
			operation = "mcp"
		}
		return cmp.Or(access.RemoteEndpoint, access.Origin), operation, access.Paths
	}
	return "", "", nil
}

func recipeEnvironment(r Recipe) map[string]string {
	if access := r.Access(); access != nil {
		return access.Environment
	}
	return nil
}
