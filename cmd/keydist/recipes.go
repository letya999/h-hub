package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/internal/descriptor"
	"gopkg.in/yaml.v3"
)

// loadRecipes validates the whole approval before distributing either copy.
func loadRecipes(f *descriptor.File, file string) error {
	if file == "" {
		return nil
	}
	input, err := os.Open(file)
	if err != nil {
		return fmt.Errorf("read approved OCI profiles: %w", err)
	}
	defer input.Close() //nolint:errcheck // read-only file
	decoder := yaml.NewDecoder(input)
	decoder.KnownFields(true)
	var profiles map[string]wv1.Profile
	if err := decoder.Decode(&profiles); err != nil {
		return fmt.Errorf("parse approved OCI profiles: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) || len(profiles) == 0 {
		return errors.New("expected one non-empty OCI profile map")
	}
	return installApprovedProfiles(f, profiles)
}

func installApprovedProfiles(f *descriptor.File, profiles map[string]wv1.Profile) error {
	policy, err := workerPolicy(f)
	if err != nil {
		return err
	}
	original := policy.Profiles
	policy.Profiles = maps.Clone(original)
	for name, profile := range profiles {
		if _, exists := policy.Profiles[name]; exists || profile.OCI == nil {
			return fmt.Errorf("invalid or duplicate OCI profile %q", name)
		}
		policy.Profiles[name] = profile
	}
	if err := policy.Validate(); err != nil {
		return fmt.Errorf("validate approved worker profiles: %w", err)
	}
	maps.Copy(original, profiles)
	return nil
}
