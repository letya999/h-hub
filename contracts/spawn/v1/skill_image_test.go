package v1

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/letya999/h-hub/shared/httpapi"
)

func TestSkillImageRequiresCompleteArchive(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, want string }{
		{"complete", "pinned-image"}, {"incomplete", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(skillImageFixture(t, tc.want != ""))
			t.Cleanup(server.Close)
			got, err := ReadSkillImage(httpapi.NewClient(server.URL, "peer"), t.Context(),
				"harness-bundled", func(r io.Reader) error {
					_, err := io.CopyN(io.Discard, r, 1)
					if err != nil {
						return fmt.Errorf("read skill archive: %w", err)
					}
					return nil
				})
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("pin = %q, error = %v, want pin %q", got, err, tc.want)
			}
		})
	}
}

func skillImageFixture(t *testing.T, complete bool) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/SkillImage" ||
			r.Header.Get("Authorization") != "Bearer peer" || r.Header.Get("Idempotency-Key") != "harness-bundled" {
			http.Error(w, "wrong image request", http.StatusBadRequest)
			return
		}
		w.Header().Set(SkillImagePin, "pinned-image")
		w.Header().Set("Trailer", SkillImageComplete)
		if _, err := io.WriteString(w, "archive"); err != nil {
			t.Error(err)
		}
		if complete {
			w.Header().Set(SkillImageComplete, "1")
		}
	}
}
