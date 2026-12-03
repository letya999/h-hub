package backend

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

func BuildPackage(ctx context.Context, d *Docker, lock wv1.PackageLock, body []byte) (string, error) {
	if lock.MCPB != nil {
		return buildMCPB(ctx, d, lock, body)
	}
	if git, ok := lock.GitArchive(); ok {
		return BuildGitArchive(ctx, d, git, body)
	}
	name, err := lock.Wheel()
	if err != nil || !lock.Verify(body) {
		return "", fmt.Errorf("cannot build an unverified package")
	}
	id, err := d.ActivateOCI(ctx, lock.Base)
	if err != nil {
		return "", err
	}
	tag := "hhub-package:" + lock.Key()
	image, err := d.ImageID(ctx, tag)
	if !isNotFound(err) {
		return image, err
	}
	dockerfile := "FROM " + id + "\nUSER 0:0\nCOPY " + name + " /tmp/" + name +
		"\nRUN python3 -m pip install --no-index --no-deps --target /hhub-package /tmp/" + name +
		" && rm /tmp/" + name + "\nENV PYTHONPATH=/hhub-package\nUSER 65534:65534\n"
	build, err := buildContext(name, body, []byte(dockerfile))
	if err != nil {
		return "", err
	}
	if err := buildOffline(ctx, d, tag, build); err != nil {
		return "", err
	}
	return d.ImageID(ctx, tag)
}

func buildContext(name string, body, dockerfile []byte) (*bytes.Buffer, error) {
	var out bytes.Buffer
	writer := tar.NewWriter(&out)
	for _, file := range []struct {
		name string
		body []byte
	}{{"Dockerfile", dockerfile}, {name, body}} {
		if err := writer.WriteHeader(&tar.Header{Name: file.name, Size: int64(len(file.body)), Mode: 0o400}); err != nil {
			return nil, fmt.Errorf("write build file header: %w", err)
		}
		if _, err := writer.Write(file.body); err != nil {
			return nil, fmt.Errorf("write build file: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("close build context: %w", err)
	}
	return &out, nil
}

func buildOffline(ctx context.Context, d *Docker, tag string, body *bytes.Buffer) error {
	query := url.Values{"t": {tag}, "networkmode": {"none"}, "rm": {"true"}, "version": {"1"},
		"memory": {"536870912"}, "cpuquota": {"50000"}, "cpusetcpus": {""}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker/build?"+query.Encode(), body)
	if err != nil {
		return fmt.Errorf("build package request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-tar")
	client := http.Client{Transport: d.hc.Transport, Timeout: 2 * time.Minute}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("build reviewed package: %w", err)
	}
	defer res.Body.Close() //nolint:errcheck // consumes build stream below
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("build reviewed package: HTTP %d", res.StatusCode)
	}
	return pullResult(res.Body)
}
