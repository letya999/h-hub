package v1

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/letya999/h-hub/shared/httpapi"
)

const (
	SkillImagePin      = "X-Hhub-Image-Pin"
	SkillImageComplete = "X-Hhub-Archive-Complete"
	SkillImageMaxBody  = 64 << 20
)

type SkillImageReq struct {
	Source string `json:"source"`
}

// SkillImageDirectory identifies a bundled skill directory inside the pinned image.
func SkillImageDirectory(source string) (string, bool) {
	switch source {
	case "harness-bundled":
		return "skills", true
	case "harness-optional":
		return "optional-skills", true
	default:
		return "", false
	}
}

func ReadSkillImage(c *httpapi.Client, ctx context.Context, source string, read func(io.Reader) error) (string, error) {
	res, err := c.ReadStream(ctx, httpapi.Call{
		Method: http.MethodPost, Path: "/v1/SkillImage", Req: SkillImageReq{Source: source},
		Key: source, Limit: SkillImageMaxBody,
	}, read)
	if err != nil {
		return "", fmt.Errorf("read pinned image: %w", err)
	}
	pin := res.Header.Get(SkillImagePin)
	if pin == "" || res.Trailer.Get(SkillImageComplete) != "1" {
		return "", fmt.Errorf("pinned image archive incomplete")
	}
	return pin, nil
}
