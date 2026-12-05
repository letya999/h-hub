package svc

import (
	"fmt"
	"strings"
	"testing"

	regwire "github.com/letya999/h-hub/contracts/toolhub/registry"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/shared/locale"
)

func TestSkillCatalogOverflowDoesNotRejectLargeCatalog(t *testing.T) {
	t.Parallel()
	var entries []thv1.SkillEntry
	for n := range 250 {
		entries = append(entries, thv1.SkillEntry{SkillMetadata: thv1.SkillMetadata{
			Name: fmt.Sprintf("skill-%03d", n), Description: strings.Repeat("description ", 10),
		}})
	}
	prompt, err := thv1.RenderSkillPrompt(thv1.SkillInventoryResp{Packages: entries, Total: len(entries)})
	if err != nil || len(prompt) > thv1.SkillPromptBytes || !strings.Contains(prompt, "skill-000") ||
		!strings.Contains(prompt, locale.T(locale.EN, "tool.skills.search-hint")) {
		t.Fatalf("oversized catalog = %d bytes, %v", len(prompt), err)
	}
	if strings.Contains(prompt, "skill-249") {
		t.Fatal("catalog ignored its budget")
	}
}

func TestPlatformGuideUsesEffectiveToolProjection(t *testing.T) {
	t.Parallel()
	ask, ok := registry.Lookup("ownerreq", "ask")
	if !ok {
		t.Fatal("ask missing from registry")
	}
	projection := thv1.ProjectionResp{Core: []thv1.ToolInfo{ask.Info("ownerreq")}}
	guide := regwire.RenderSkillGuide(registry, projection, map[string]string{"tools.use": "Fixture capability summary", "other.unused": "Unimplemented capability"})
	if !strings.Contains(guide, ask.Description) ||
		!strings.Contains(guide, "Fixture capability summary") ||
		!strings.Contains(guide, locale.T(locale.EN, "tool.skills.guide-ask")) ||
		strings.Contains(guide, "Unimplemented capability") ||
		strings.Contains(guide, "`files_write`") {
		t.Fatal("platform guide did not reflect the capability catalog and the agent's available tools")
	}
}
