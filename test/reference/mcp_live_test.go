//go:build hhublive

package reference

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestLiveOfficialRegistry(t *testing.T) {
	t.Parallel()
	servers, err := MCP()
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	for _, server := range servers {
		t.Run(server.Target, func(t *testing.T) {
			t.Parallel()
			matchLiveSnapshot(t, client, server.Snapshot)
		})
	}
}

func matchLiveSnapshot(t *testing.T, client *http.Client, snapshot Snapshot) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, snapshot.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // response is consumed below
	if res.StatusCode != http.StatusOK {
		t.Fatalf("registry HTTP %d for %s", res.StatusCode, snapshot.URL)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 128<<10))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != snapshot.SHA256 {
		t.Fatalf("live registry record changed for %s", snapshot.URL)
	}
}
