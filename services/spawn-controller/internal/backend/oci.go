package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ActivateOCI installs a reviewed digest during policy or dynamic-profile activation.
// Claims receive its local content ID and never contact the registry.
func (d *Docker) ActivateOCI(ctx context.Context, ref string) (string, error) {
	name, digest, ok := strings.Cut(ref, "@")
	if !ok || !imageID.MatchString(digest) {
		return "", errors.New("OCI image is missing its reviewed digest")
	}
	id, err := d.ImageID(ctx, ref)
	if !isNotFound(err) {
		return id, err
	}
	query := url.Values{"fromImage": {name}, "tag": {digest}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker/images/create?"+query.Encode(), nil)
	if err != nil {
		return "", fmt.Errorf("build OCI pull request: %w", err)
	}
	client := http.Client{Transport: d.hc.Transport, Timeout: 5 * time.Minute}
	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("pull reviewed OCI image: %w", err)
	}
	defer res.Body.Close() //nolint:errcheck // response consumed below
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("pull reviewed OCI image: HTTP %d", res.StatusCode)
	}
	if err := pullResult(res.Body); err != nil {
		return "", err
	}
	return d.ImageID(ctx, ref)
}

func pullResult(body io.Reader) error {
	decoder := json.NewDecoder(io.LimitReader(body, 16<<20))
	for {
		var event struct {
			Error       string
			ErrorDetail *struct{ Message string }
		}
		err := decoder.Decode(&event)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read OCI pull result: %w", err)
		}
		if event.Error != "" || event.ErrorDetail != nil {
			return errors.New("registry refused the reviewed OCI image")
		}
	}
}
