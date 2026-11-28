package v1

import (
	"context"
	"fmt"
	"net/http"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/httpapi"
)

const (
	// MaxSkillWorkspaceArchive includes ZIP framing for up to MaxSkillFiles
	// files whose uncompressed contents fit MaxSkillTree.
	MaxSkillWorkspaceArchive = sv1.MaxSkillTree + (256 << 10)
	// MaxSkillWorkspaceBody includes base64 and JSON framing.
	MaxSkillWorkspaceBody int64 = 6 << 20
)

type SkillWorkspaceReadReq struct {
	Space string `json:"space"`
	Path  string `json:"path"`
	Name  string `json:"name"`
	Key   string `json:"key"`
}

// SkillWorkspaceReadResp contains the untouched ZIP or the files of a directory.
type SkillWorkspaceReadResp struct {
	Archive []byte            `json:"archive"`
	Files   map[string][]byte `json:"files,omitempty"`
}

type SkillWorkspaceWriteReq struct {
	Space    string `json:"space"`
	Filename string `json:"filename"`
	Key      string `json:"key"`
	Archive  []byte `json:"archive"`
}

type SkillWorkspaceWriteResp struct{}

// SkillWorkspaceClient reads and writes artifacts for the skill registry.
type SkillWorkspaceClient struct{ C *httpapi.Client }

func (c SkillWorkspaceClient) SkillWorkspaceRead(ctx context.Context, r SkillWorkspaceReadReq) (SkillWorkspaceReadResp, error) {
	var out SkillWorkspaceReadResp
	if err := c.C.DoLimit(ctx, httpapi.Call{
		Method: http.MethodPost, Path: "/v1/SkillWorkspaceRead", Req: r,
		Resp: &out, Limit: MaxSkillWorkspaceBody, Key: r.Key,
	}); err != nil {
		return out, fmt.Errorf("SkillWorkspaceRead: %w", err)
	}
	return out, nil
}

func (c SkillWorkspaceClient) SkillWorkspaceWrite(ctx context.Context, r SkillWorkspaceWriteReq) (SkillWorkspaceWriteResp, error) {
	var out SkillWorkspaceWriteResp
	if err := c.C.DoLimit(ctx, httpapi.Call{
		Method: http.MethodPost, Path: "/v1/SkillWorkspaceWrite", Req: r,
		Resp: &out, Limit: httpapi.MaxBody, Key: r.Key,
	}); err != nil {
		return out, fmt.Errorf("SkillWorkspaceWrite: %w", err)
	}
	return out, nil
}

type SkillWorkspaceHandlers struct {
	Read  func(context.Context, SkillWorkspaceReadReq) (SkillWorkspaceReadResp, error)
	Write func(context.Context, SkillWorkspaceWriteReq) (SkillWorkspaceWriteResp, error)
}

func SkillWorkspaceOps(h SkillWorkspaceHandlers) map[string]httpapi.Handler {
	return map[string]httpapi.Handler{
		"SkillWorkspaceRead":  op(h.Read),
		"SkillWorkspaceWrite": op(h.Write),
	}
}
