package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

func ImageSkillArchive(d *Docker, ctx context.Context, image, root string, read func(io.Reader) error) (retErr error) {
	var container struct{ ID string }
	err := d.req(ctx, http.MethodPost, "/containers/create", createReq{Image: image,
		HostConfig: hostConfig{NetworkMode: "none", ReadonlyRootfs: true},
		Labels:     map[string]string{"hhub.purpose": "skill-inventory"}}, &container)
	if err != nil {
		return err
	}
	if container.ID == "" {
		return errors.New("no container for pinned skills")
	}
	defer func() {
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		err := d.req(clean, http.MethodDelete, "/containers/"+url.PathEscape(container.ID), nil, nil)
		if !isNotFound(err) {
			retErr = errors.Join(retErr, err)
		}
	}()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://docker/containers/"+url.PathEscape(container.ID)+"/archive?path="+url.QueryEscape(root), nil)
	if err != nil {
		return fmt.Errorf("build skill archive request: %w", err)
	}
	res, err := d.hc.Do(request)
	if err != nil {
		return fmt.Errorf("read skill archive: %w", err)
	}
	defer res.Body.Close() //nolint:errcheck // read-only transport body
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("skill archive path unavailable: %s", res.Status)
	}
	return read(io.LimitReader(res.Body, 64<<20))
}
