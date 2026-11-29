package svc

import (
	"strings"
	"testing"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestSkillWorkerOperationsRefuseWrongActorOrScope(t *testing.T) {
	t.Parallel()
	_, client := workspaceEndpoint(t, "PrepareSkillWorker")
	req := thv1.PrepareSkillWorkerReq{
		Space: "space-1", Worker: "worker-1", Key: "worker-1",
		Skill: wv1.SkillRun{Name: "report", Revision: strings.Repeat("a", 64), Script: "scripts/run.sh"},
	}
	foreign := thv1.Client{T: thv1.HTTP{C: client("task-engine")}}
	if _, err := foreign.PrepareSkillWorker(t.Context(), req); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("foreign prepare returned %v, want forbidden", err)
	}
	spawn := thv1.Client{T: thv1.HTTP{C: client("spawn-controller")}}
	req.Skill.Script = "../escape.sh"
	if _, err := spawn.PrepareSkillWorker(t.Context(), req); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("unscoped script returned %v, want invalid", err)
	}
	req.Skill.Script = "scripts/run.sh"
	req.Worker = "../worker-1"
	if _, err := spawn.PrepareSkillWorker(t.Context(), req); herrors.CodeOf(err) != herrors.CodeInvalid {
		t.Fatalf("unscoped worker returned %v, want invalid", err)
	}
}
