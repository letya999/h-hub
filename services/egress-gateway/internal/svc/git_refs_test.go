package svc

import (
	"strings"
	"testing"
)

func TestGitRefProjectionRejectsReflectedCredential(t *testing.T) {
	t.Parallel()
	const synthetic = "synthetic-proof-value"
	hash := strings.Repeat("a", 40)
	for _, c := range []struct {
		path, body string
		want       bool
	}{
		{"/repo.git/HEAD", "ref: refs/heads/main\n", true},
		{"/repo.git/info/refs", hash + "\trefs/heads/main\n", true},
		{"/repo.git/info/refs", hash + "\trefs/heads/" + synthetic + "\n", false},
		{"/repo.git/info/refs", "ref: refs/heads/main\n", false},
		{"/repo.git/info/refs", hash + "\trefs/heads/main\nlocation: unreviewed\n", false},
	} {
		got, err := readGitRefs(strings.NewReader(c.body), c.path, []string{synthetic})
		if c.want && (err != nil || got != c.body) || !c.want && (err == nil || got != "") {
			t.Fatalf("incorrect projection for %s: %v", c.path, err)
		}
	}
}
