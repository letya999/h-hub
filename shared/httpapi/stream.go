package httpapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
)

// ReadStream passes a bounded response to read, then drains it so trailers can be checked.
func (c *Client) ReadStream(ctx context.Context, call Call, read func(io.Reader) error) (*http.Response, error) {
	res, err := c.open(ctx, call)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close() //nolint:errcheck // best-effort close
	if res.StatusCode >= 400 {
		return nil, decodeError(res)
	}
	body := &io.LimitedReader{R: res.Body, N: call.Limit + 1}
	if err := read(body); err != nil {
		return nil, fmt.Errorf("read response stream: %w", err)
	}
	if _, err := io.Copy(io.Discard, body); err != nil {
		return nil, fmt.Errorf("drain response stream: %w", err)
	}
	if body.N == 0 {
		return nil, fmt.Errorf("response stream exceeded %d bytes", call.Limit)
	}
	return res, nil
}
