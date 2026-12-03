// Package config reads the tool hub's declared environment.
package config

import (
	_ "embed"
	"fmt"
	"os"
	"path"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/endpoints"
	"github.com/letya999/h-hub/shared/store"
)

//go:embed remote-access.yaml
var remoteAccess []byte

type C struct {
	Sub, DSN, Keys, IdentityURL, SpawnURL, ChannelURL, TaskURL, MemoryURL string
	WorkspaceDir                                                          string
	EgressURL                                                             string
	BrokerURL                                                             string
	ModelURL                                                              string
	SkillProjectionsDir                                                   string
	Workers                                                               wv1.Policy
	ReviewedAccess                                                        []ev1.DeclaredAccess
}

func Env() (C, error) {
	c := C{Sub: os.Getenv("HHUB_SUB"), DSN: os.Getenv("HHUB_DSN"), Keys: os.Getenv("HHUB_KEYS")}
	if c.Sub == "" || c.DSN == "" || c.Keys == "" {
		return c, fmt.Errorf("tool config: HHUB_SUB, HHUB_DSN and HHUB_KEYS required")
	}
	c.WorkspaceDir = os.Getenv("HHUB_WORKSPACE_DIR")
	if err := checkWorkspaceMount(c.WorkspaceDir); err != nil {
		return c, err
	}
	c.SkillProjectionsDir = os.Getenv("HHUB_SKILL_PROJECTIONS_DIR")
	if err := checkProjectionMount(c.SkillProjectionsDir, c.WorkspaceDir); err != nil {
		return c, err
	}
	t, err := endpoints.Required(os.Getenv("HHUB_ENDPOINTS"),
		"identity-hub", "spawn-controller", "channel-hub", "task-engine", "memory-hub", "egress-gateway", "credential-broker", "model-gateway")
	if err != nil {
		return c, fmt.Errorf("tool endpoints: %w", err)
	}
	c.IdentityURL, c.SpawnURL = t["identity-hub"], t["spawn-controller"]
	c.ChannelURL, c.TaskURL = t["channel-hub"], t["task-engine"]
	c.MemoryURL, c.ModelURL = t["memory-hub"], t["model-gateway"]
	c.EgressURL, c.BrokerURL = t["egress-gateway"], t["credential-broker"]
	c.Workers, err = readWorkerPolicy()
	if err != nil {
		return c, err
	}
	raw, err := store.ReadOptionalBoundedFile("/run/hhub-connector-config", "access.yaml", 64<<10)
	if err != nil {
		return c, fmt.Errorf("read connector declarations: %w", err)
	}
	c.ReviewedAccess, err = ev1.MergeDeclaredAccess(remoteAccess, raw)
	if err != nil {
		return c, fmt.Errorf("decode connector declarations: %w", err)
	}
	return c, nil
}

func checkWorkspaceMount(dir string) error {
	if !validMountPath(dir) {
		return fmt.Errorf("HHUB_WORKSPACE_DIR requires an absolute workspace mount")
	}
	if err := checkStorageDirectory(dir, "workspace"); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("open workspace mount: %w", err)
	}
	defer root.Close() //nolint:errcheck // directory handle
	return checkSkillTransfer(root)
}

func validMountPath(dir string) bool { return path.IsAbs(dir) && dir != "/" && path.Clean(dir) == dir }

func readWorkerPolicy() (wv1.Policy, error) {
	policyPath := os.Getenv("HHUB_WORKER_POLICY")
	if policyPath == "" {
		return wv1.Policy{}, fmt.Errorf("worker policy: HHUB_WORKER_POLICY required")
	}
	raw, err := os.ReadFile(policyPath)
	if err != nil {
		return wv1.Policy{}, fmt.Errorf("worker policy: %w", err)
	}
	policy, err := wv1.ParsePolicy(raw)
	if err != nil {
		return wv1.Policy{}, fmt.Errorf("worker policy: %w", err)
	}
	return policy, nil
}
