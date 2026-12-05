package v1

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/letya999/h-hub/shared/locale"
)

const SkillPromptBytes = 4096

type skillSummary struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func RenderSkillPrompt(inventory SkillInventoryResp) (string, error) {
	if inventory.Total == 0 {
		return "", nil
	}
	heading := locale.T(locale.EN, "tool.skills.catalog", "revision", "")
	hint := locale.T(locale.EN, "tool.skills.search-hint")
	var list []string
	size := len(heading) + len(hint) + 2
	for _, item := range inventory.Packages {
		line, err := json.Marshal(skillSummary{Name: item.Name, Description: item.Description})
		if err != nil {
			return "", fmt.Errorf("encode skill summary: %w", err)
		}
		if size+len(line)+1 > SkillPromptBytes {
			continue
		}
		list = append(list, string(line))
		size += len(line) + 1
	}
	out := heading + "\n" + strings.Join(list, "\n")
	if len(list) < inventory.Total {
		out += "\n" + hint
	}
	return out, nil
}
