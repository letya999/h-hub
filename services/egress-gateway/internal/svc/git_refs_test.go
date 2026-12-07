package svc

import (
	"strings"
	"testing"
)

func TestGitRefProjectionRejectsReflectedCredential(t *testing.T) {
	t.Parallel()
	const synthetic = "synthetic-proof-value"
	hash := strings.Repeat("a", 40)
	head, refs := "ref: refs/heads/main\n", hash+"\trefs/heads/main\n"
	for _, c := range []struct{ path, body, want string }{
		{"/repo.git/HEAD", head, head},
		{"/repo.git/info/refs", refs, refs},
		{"/repo.git/info/refs", hash + "\trefs/heads/" + synthetic + "\n", ""},
		{"/repo.git/info/refs", head, ""},
		{"/repo.git/info/refs", refs + "location: unreviewed\n", ""},
	} {
		got, err := readGitRefs(strings.NewReader(c.body), c.path, []string{synthetic})
		if got != c.want || (err == nil) != (c.want != "") {
			t.Fatalf("incorrect projection for %s: %v", c.path, err)
		}
	}
}
