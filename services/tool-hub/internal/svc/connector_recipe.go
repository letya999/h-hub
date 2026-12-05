package svc

import (
	"time"

	"github.com/letya999/h-hub/shared/fsm"
)

const recipeDraft = "draft"
const recipePublished = "published"

var recipeMachine = newRecipeMachine()

func newRecipeMachine() *fsm.Machine {
	m, err := fsm.New(fsm.Spec{Kind: "connector-recipe",
		Final: []string{"superseded", "retired"}, LongLived: []string{recipePublished},
		Deadlines: map[string]fsm.Deadline{recipeDraft: {Event: "review-due", Actor: "connector-reviewer", TTL: 30 * 24 * time.Hour}},
		Edges: []fsm.Edge{
			{From: recipeDraft, Event: "review-due", To: recipeDraft},
			{From: recipeDraft, Event: "publish", To: recipePublished},
			{From: recipePublished, Event: "replace", To: "superseded"},
			{From: recipePublished, Event: "retire", To: "retired"},
		}})
	if err != nil {
		panic(err)
	}
	return m
}
