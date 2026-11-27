package gates

import (
	"fmt"
	"regexp"
)

// golangci-lint loads only files whose build tags are satisfied, so the
// forbidigo bans never reach the hhube2e/hhubdb test files. This gate
// scans test sources as text and needs no type information.
var (
	testSleepRe = regexp.MustCompile(`\btime\.Sleep\s*\(`)
	testSkipRe  = regexp.MustCompile(`\bt\.Skip(f|Now)?\s*\(`)
	testEnvRe   = regexp.MustCompile(`\bos\.(Getenv|LookupEnv)\s*\(`)
)

// envFixtureFile embeds os.Getenv calls as string literals: they are
// the env-declared gate's test data, not environment reads.
const envFixtureFile = "tools/gates/env_test.go"

// TestHygiene enforces rule 20 in every test file whatever its build
// tags: no sleeps, no skips, no direct environment reads — testkit
// owns the overrides.
func TestHygiene(root string) error {
	return findInFiles(root, []string{"_test.go"}, func(rel, line string, n int) error {
		if testSleepRe.MatchString(line) {
			return fmt.Errorf("test-hygiene: %s:%d: time.Sleep in a test (rule 20)", rel, n)
		}
		if testSkipRe.MatchString(line) {
			return fmt.Errorf("test-hygiene: %s:%d: t.Skip in a test (rule 20)", rel, n)
		}
		if rel != envFixtureFile && testEnvRe.MatchString(line) {
			return fmt.Errorf("test-hygiene: %s:%d: environment read in a test, use testkit (rule 20)", rel, n)
		}
		return nil
	})
}
