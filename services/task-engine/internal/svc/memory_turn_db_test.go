//go:build hhubdb

package svc

import (
	"testing"

	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	"github.com/letya999/h-hub/shared/testkit"
)

func TestExtractionUsesOnlyCompletedUserTurn(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name          string
		user, settled bool
	}{
		{name: "complete_user_turn", user: true, settled: true},
		{name: "active_user_turn", user: true},
		{name: "settled_system_turn", settled: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			s, db, job, run := waitingFixture(t)
			const input = "Owner preference from this turn only"
			if _, err := db.ExecContext(t.Context(), `UPDATE jobs SET input=$2,user_turn=$3 WHERE id=$1`, job, input, scenario.user); err != nil {
				t.Fatal(err)
			}
			if scenario.settled {
				if err := s.rep.applyEvent(t.Context(), run, tv1.RunEvent{Seq: 2, Kind: "final-ok", Data: "assistant text"}); err != nil {
					t.Fatal(err)
				}
			}
			actual, err := extractionSource(t.Context(), db, run)
			if err != nil {
				t.Fatal(err)
			}
			if scenario.user && scenario.settled {
				if actual.Owner != "o" || actual.Space != "s" || actual.Job != job || actual.Run != run || actual.Input != input {
					t.Fatalf("unexpected extraction source: %+v", actual)
				}
				return
			}
			testkit.Deny(t, "adr.memory-source-text.derived-facts", actual.Run == "" && actual.Input == "")
		})
	}
}
