//go:build hhube2e

package lifecycle

import (
	"strings"
	"testing"
	"time"

	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func volumePresent(t *testing.T, name string) bool {
	t.Helper()
	out := DockerOutput(t, "volume", "ls", "-q", "--filter", "name=^"+name+"$")
	return strings.TrimSpace(string(out)) == name
}

func TestOrphanVolumeRemoved(t *testing.T) {
	t.Parallel()
	orphan := "hhub-orphan-vol-" + Nonce
	keeper := "hhub-keeper-vol-" + Nonce
	DockerOutput(t, "volume", "create", "--label", "hhub.managed=true",
		"--label", "hhub.space=ghost-"+Nonce, orphan)
	DockerOutput(t, "volume", "create", "--label", "hhub.managed=true", keeper)
	t.Cleanup(func() {
		for _, name := range []string{orphan, keeper} {
			if volumePresent(t, name) {
				DockerOutput(t, "volume", "rm", name)
			}
		}
	})
	testkit.Poll(t, 15*time.Second, 500*time.Millisecond, func() bool {
		return !volumePresent(t, orphan)
	})
	// The janitor only reaps what it can blame on a concrete space: a
	// managed volume without space attribution survives the same pass.
	if !volumePresent(t, keeper) {
		t.Fatal("unattributed managed volume was reaped")
	}
}
