package gates

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	passingProofLabel = regexp.MustCompile("(?i)^\\s*(?:[-*]\\s+)?`?passing\\b")
	proofRunLink      = regexp.MustCompile(`\]\(https://github\.com/letya999/h-hub/actions/runs/[1-9][0-9]*\)`)
	proofRevision     = regexp.MustCompile("\x60([0-9a-f]{40})\x60")
	proofMarker       = regexp.MustCompile(`\bTRACE_(?:REQ|DENY) (?:adr|cap|sys)\.[a-z0-9_.-]+\b`)
)

func checkPassingProof(root, line string) error {
	revision := proofRevision.FindStringSubmatch(line)
	if revision == nil || !proofRunLink.MatchString(line) {
		return fmt.Errorf("passing proof needs a CI run link and a full commit SHA")
	}
	return checkProofAncestor(root, revision[1])
}

func checkProofAncestor(root, revision string) error {
	common, err := gitOut(root, "merge-base", revision, "HEAD")
	if err != nil || strings.TrimSpace(common) != revision {
		return errors.Join(fmt.Errorf("passing proof revision %s is not an ancestor of HEAD", revision), err)
	}
	return nil
}

type testEvent struct {
	Action  string
	Package string
	Test    string
	Output  string
}

type proofState struct {
	passed bool
	marks  map[string]bool
}

// TraceExecuted verifies that each proved scenario passed and exercised refusal.
func TraceExecuted(root string, r io.Reader) error {
	return traceExecuted(root, r, nil)
}

// TraceSelected verifies the scenarios selected by the jobs that ran.
func TraceSelected(root string, r io.Reader, selected map[string]bool) error {
	return traceExecuted(root, r, selected)
}

func traceExecuted(root string, r io.Reader, selected map[string]bool) error {
	rows, err := invariantRows(root, false)
	if err != nil {
		return err
	}
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return fmt.Errorf("trace: read module: %w", err)
	}
	module := strings.TrimPrefix(strings.SplitN(string(mod), "\n", 2)[0], "module ")
	states, err := readProofEvents(r)
	if err != nil {
		return err
	}
	var missing []string
	for id, row := range rows {
		if row.status != "proved" {
			continue
		}
		pkg := module + "/" + filepath.ToSlash(filepath.Dir(row.file))
		state := states[proofKey(pkg, row.test)]
		if selected != nil && !selected[row.test] {
			continue
		}
		if !state.passed || !state.marks["TRACE_REQ "+id] || !state.marks["TRACE_DENY "+id] {
			missing = append(missing, id+" ("+row.test+")")
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("trace: unproved scenarios: %s", strings.Join(missing, ", "))
	}
	return nil
}

func readProofEvents(r io.Reader) (map[string]proofState, error) {
	states := map[string]proofState{}
	dec := json.NewDecoder(r)
	for {
		var ev testEvent
		if err := dec.Decode(&ev); err != nil {
			if err == io.EOF {
				return states, nil
			}
			return nil, fmt.Errorf("trace: test JSON: %w", err)
		}
		applyProofEvent(states, ev)
	}
}

func applyProofEvent(states map[string]proofState, ev testEvent) {
	if ev.Test == "" {
		return
	}
	key := proofKey(ev.Package, ev.Test)
	state := states[key]
	if state.marks == nil {
		state.marks = map[string]bool{}
	}
	state.passed = state.passed || ev.Action == "pass"
	if ev.Action == "output" {
		for _, marker := range proofMarker.FindAllString(ev.Output, -1) {
			state.marks[marker] = true
		}
	}
	states[key] = state
	if parent, _, nested := strings.Cut(ev.Test, "/"); nested && ev.Action == "pass" {
		parentKey := proofKey(ev.Package, parent)
		root := states[parentKey]
		if root.marks == nil {
			root.marks = map[string]bool{}
		}
		maps.Copy(root.marks, state.marks)
		states[parentKey] = root
	}
}

func proofKey(pkg, test string) string { return pkg + "#" + test }
