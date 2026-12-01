package auth

import "testing"

func TestCanActRequiresExactVerifiedScope(t *testing.T) {
	t.Parallel()
	expected := Scope{Purpose: "operator", Subject: "operator", Owner: "alice", Space: "home", Target: "edit"}
	for _, trial := range []struct {
		name string
		s    Scope
		ok   bool
	}{
		{"complete scope", expected, true},
		{"missing space", Scope{Purpose: "operator", Subject: "operator", Owner: "alice", Target: "edit"}, false},
		{"foreign owner", Scope{Purpose: "operator", Subject: "operator", Owner: "boris", Space: "home", Target: "edit"}, false},
		{"no claims", Scope{}, false},
	} {
		if CanAct(trial.s, expected) != trial.ok {
			t.Errorf("%s: unexpected admission for %+v", trial.name, trial.s)
		}
	}
	if CanAct(Scope{}, Scope{}) {
		t.Fatal("empty scope was admitted")
	}
}
