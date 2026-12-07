// Package config is the single place this service reads its declared
// environment (rule 14).
package config

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/endpoints"
)

// C is the service configuration: the declared env list.
type C struct {
	Sub         string // HHUB_SUB
	DSN         string // HHUB_DSN
	Keys        string // HHUB_KEYS: service.key, pubs/, edges
	DockerSock  string // HHUB_DOCKER_SOCK: engine socket path
	RuntimeImg  string // HHUB_RUNTIME_IMAGE: pinned harness image
	HermesImage string // official release packaged with the controller
	ModelURL    string // model gateway route from HHUB_ENDPOINTS
	TaskURL     string // task-engine route from HHUB_ENDPOINTS
	BrokerURL   string // credential-broker route from HHUB_ENDPOINTS
	ToolURL     string // tool-hub route from HHUB_ENDPOINTS
	EgressURL   string
	Storage     Storage // HHUB_STORAGE: render and workspace volume mappings
	IdentityURL string  // identity-hub route from HHUB_ENDPOINTS
	NetworkName string  // HHUB_NETWORK: internal network for runtimes
	Workers     wv1.Policy
}

// Env loads C from the environment; every declared variable is
// required (missing input is a refusal).
func Env() (C, error) {
	c := C{
		Sub:         os.Getenv("HHUB_SUB"),
		DSN:         os.Getenv("HHUB_DSN"),
		Keys:        os.Getenv("HHUB_KEYS"),
		DockerSock:  os.Getenv("HHUB_DOCKER_SOCK"),
		RuntimeImg:  os.Getenv("HHUB_RUNTIME_IMAGE"),
		NetworkName: os.Getenv("HHUB_NETWORK"),
	}
	vals := []string{c.Sub, c.DSN, c.Keys, c.DockerSock, c.RuntimeImg,
		c.NetworkName}
	if slices.Contains(vals, "") {
		return c, fmt.Errorf("config: all declared HHUB_* values are required")
	}
	storage, err := parseStorage(os.Getenv("HHUB_STORAGE"))
	if err != nil {
		return c, err
	}
	if err := storage.setProjections(os.Getenv("HHUB_SKILL_PROJECTIONS")); err != nil {
		return c, err
	}
	storage.RequireTransfer, err = previousWorkspace(storage.Render.Path)
	if err != nil {
		return c, err
	}
	c.Storage = storage
	t, err := endpoints.Required(os.Getenv("HHUB_ENDPOINTS"),
		"identity-hub", "task-engine", "model-gateway", "credential-broker", "tool-hub", "egress-gateway")
	if err != nil {
		return c, fmt.Errorf("spawn endpoints: %w", err)
	}
	c.IdentityURL, c.TaskURL = t["identity-hub"], t["task-engine"]
	c.ModelURL, c.BrokerURL = t["model-gateway"], t["credential-broker"]
	c.ToolURL = t["tool-hub"]
	c.EgressURL = t["egress-gateway"]
	hermes, err := hermesImage()
	if err != nil {
		return c, err
	}
	c.HermesImage = hermes
	workers, err := readWorkerPolicy()
	if err != nil {
		return c, err
	}
	c.Workers = workers
	return c, nil
}

func readWorkerPolicy() (wv1.Policy, error) {
	policyPath := os.Getenv("HHUB_WORKER_POLICY")
	if policyPath == "" {
		return wv1.Policy{}, fmt.Errorf("worker policy: HHUB_WORKER_POLICY required")
	}
	raw, err := os.ReadFile(policyPath)
	if err != nil {
		return wv1.Policy{}, fmt.Errorf("worker policy: %w", err)
	}
	workers, err := wv1.ParsePolicy(raw)
	if err != nil {
		return wv1.Policy{}, fmt.Errorf("worker policy: %w", err)
	}
	return workers, nil
}

func hermesImage() (string, error) {
	raw, err := os.ReadFile("/usr/share/hhub/hermes-image.ref")
	if err != nil {
		return "", fmt.Errorf("hermes image pin: %w", err)
	}
	ref := strings.TrimSpace(string(raw))
	if !hermesRelease.MatchString(ref) {
		return "", fmt.Errorf("invalid Hermes image pin")
	}
	return ref, nil
}

var hermesRelease = regexp.MustCompile(`^docker\.io/nousresearch/hermes-agent:v[0-9]+\.[0-9]+\.[0-9]+@sha256:[0-9a-f]{64}$`)
