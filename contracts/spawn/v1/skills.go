package v1

import "context"

const (
	SkillFile      = "SKILL.md"
	SkillWorkspace = "/workspace/skills"
)

type SkillMetadata struct {
	Name          string            `json:"name" yaml:"name"`
	Description   string            `json:"description" yaml:"description"`
	License       string            `json:"license,omitempty" yaml:"license,omitempty"`
	Compatibility string            `json:"compatibility,omitempty" yaml:"compatibility,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	AllowedTools  string            `json:"allowed_tools,omitempty" yaml:"allowed-tools,omitempty"`
}

type SkillEntry struct {
	SkillMetadata
	Revision string `json:"revision"`
	Origin   string `json:"origin"`
}

type SkillInventoryReq struct {
	Owner           string `json:"owner"`
	Space           string `json:"space"`
	Digest          string `json:"digest"`
	Query           string `json:"query,omitempty"`
	Offset          int    `json:"offset,omitempty"`
	Limit           int    `json:"limit,omitempty"`
	Source          string `json:"source_filter,omitempty"`
	CatalogRevision string `json:"catalog_revision,omitempty"`
}

type SkillInventoryResp struct {
	Packages        []SkillEntry      `json:"packages"`
	Total           int               `json:"total"`
	NextOffset      int               `json:"next_offset,omitempty"`
	CatalogRevision string            `json:"catalog_revision"`
	Capabilities    map[string]string `json:"capabilities"`
}

type SkillResourceReq struct {
	SkillInventoryReq
	SkillResource
}

type SkillResource struct {
	Name     string `json:"name"`
	Revision string `json:"revision,omitempty"`
	Path     string `json:"path,omitempty"`
	Offset   int    `json:"resource_offset,omitempty"`
}

type SkillResourceResp struct {
	Entry        SkillEntry        `json:"entry"`
	Capabilities map[string]string `json:"capabilities,omitempty"`
	Root         string            `json:"root"`
	Files        []string          `json:"files,omitempty"`
	Data         []byte            `json:"data"`
	NextOffset   int               `json:"next_offset,omitempty"`
}

type SkillEdit struct {
	Action       string  `json:"action"`
	Name         string  `json:"name"`
	Path         string  `json:"path,omitempty"`
	Source       string  `json:"source,omitempty"`
	BaseRevision string  `json:"base_revision,omitempty"`
	Revision     string  `json:"revision,omitempty"`
	Content      *string `json:"content,omitempty"`
	Before       string  `json:"before,omitempty"`
	Encoding     string  `json:"encoding,omitempty"`
}

type SkillChangeReq struct {
	SkillInventoryReq
	SkillEdit
	Key      string `json:"key"`
	Expected string `json:"expected,omitempty"`
}

type SkillChangeResp struct {
	Revision string   `json:"revision,omitempty"`
	Approval bool     `json:"approval"`
	Applied  bool     `json:"applied"`
	Files    []string `json:"files,omitempty"`
	Path     string   `json:"path,omitempty"`
}

func (c *Client) SkillInventory(ctx context.Context, req SkillInventoryReq) (SkillInventoryResp, error) {
	var out SkillInventoryResp
	err := call(c, ctx, "SkillInventory", req, &out)
	return out, err
}

func ReadSkillResource(c *Client, ctx context.Context, req SkillResourceReq) (SkillResourceResp, error) {
	var out SkillResourceResp
	err := call(c, ctx, "SkillResource", req, &out)
	return out, err
}

func SkillChange(c *Client, ctx context.Context, req SkillChangeReq) (SkillChangeResp, error) {
	var out SkillChangeResp
	err := call(c, ctx, "SkillChange", req, &out)
	return out, err
}

type SkillSourceReq struct {
	Space    string     `json:"space"`
	Action   string     `json:"action"`
	Name     string     `json:"name,omitempty"`
	Source   string     `json:"source,omitempty"`
	Folder   string     `json:"folder,omitempty"`
	Edit     *SkillEdit `json:"edit,omitempty"`
	Revision string     `json:"revision,omitempty"`
	Key      string     `json:"key,omitempty"`
}

type SkillCandidate struct {
	Entry  SkillEntry `json:"entry"`
	Folder string     `json:"folder"`
}

type SkillSourceResp struct {
	Image      string           `json:"image,omitempty"`
	Candidates []SkillCandidate `json:"candidates,omitempty"`
	Rejected   []string         `json:"rejected,omitempty"`
	Change     *SkillChangeResp `json:"change,omitempty"`
}

func ChangeSkillSource(c *Client, ctx context.Context, req SkillSourceReq) (SkillSourceResp, error) {
	var out SkillSourceResp
	err := call(c, ctx, "SkillSource", req, &out)
	return out, err
}
