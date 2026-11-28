// Package config reads the tool hub's declared environment.
package config

import (
	"fmt"
	"os"

	"github.com/letya999/h-hub/shared/endpoints"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

type C struct {
	Sub, DSN, Keys, IdentityURL, SpawnURL, ChannelURL, TaskURL string
	WorkerSlots                                                int
}

func Env() (C, error) {
	c := C{Sub: os.Getenv("HHUB_SUB"), DSN: os.Getenv("HHUB_DSN"), Keys: os.Getenv("HHUB_KEYS")}
	for _, v := range []string{c.Sub, c.DSN, c.Keys} {
		if v == "" {
			return c, fmt.Errorf("tool config: HHUB_SUB, HHUB_DSN and HHUB_KEYS required")
		}
	}
	t, err := endpoints.Required(os.Getenv("HHUB_ENDPOINTS"),
		"identity-hub", "spawn-controller", "channel-hub", "task-engine")
	if err != nil {
		return c, fmt.Errorf("tool endpoints: %w", err)
	}
	c.IdentityURL, c.SpawnURL = t["identity-hub"], t["spawn-controller"]
	c.ChannelURL, c.TaskURL = t["channel-hub"], t["task-engine"]
	slots, err := readWorkerSlots()
	if err != nil {
		return c, err
	}
	c.WorkerSlots = slots
	return c, nil
}

func readWorkerSlots() (int, error) {
	policyPath := os.Getenv("HHUB_WORKER_POLICY")
	if policyPath == "" {
		return 0, fmt.Errorf("worker policy: HHUB_WORKER_POLICY required")
	}
	raw, err := os.ReadFile(policyPath)
	if err != nil {
		return 0, fmt.Errorf("worker policy: %w", err)
	}
	policy, err := wv1.ParsePolicy(raw)
	if err != nil {
		return 0, fmt.Errorf("worker policy: %w", err)
	}
	return policy.MaxTotal, nil
}
