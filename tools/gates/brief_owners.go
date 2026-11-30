package gates

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

func currentBrief(root string) (string, error) {
	files, err := os.ReadDir(filepath.Join(root, "docs", "phases"))
	if err != nil {
		return "", fmt.Errorf("read phase briefs: %w", err)
	}
	var brief string
	for _, file := range files {
		name := file.Name()
		if file.IsDir() || name == "template-brief.md" || !strings.HasSuffix(name, "-brief.md") {
			continue
		}
		if brief != "" {
			return "", fmt.Errorf("expected one current phase brief")
		}
		brief = "docs/phases/" + name
	}
	if brief == "" {
		return "", fmt.Errorf("current phase brief is missing")
	}
	return brief, nil
}

// BriefOwners checks the ownership declarations of the current phase.
func BriefOwners(root string) error {
	name, err := currentBrief(root)
	if err != nil {
		return err
	}
	ownership, err := readOwnership(root)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		return fmt.Errorf("brief-owners: %w", err)
	}
	return checkBriefOwners(root, name, string(data), ownership)
}

func checkBriefOwners(root, name, body string, ownership ownershipMap) error {
	seen, base, err := briefDeclarations(body)
	if err != nil {
		return err
	}
	for item, owner := range seen {
		if ownership.owners[item] != owner && ownership.target[item] != owner {
			return fmt.Errorf("brief-owners: %s %s is not owned by %s", item.kind, item.name, owner)
		}
	}
	if base == "initial inventory" && name == "docs/phases/s2-docs-brief.md" {
		return nil
	}
	prior, err := ownershipAt(root, base)
	if err != nil {
		return err
	}
	if err := checkBriefAdditions(ownership.owners, prior.owners, seen); err != nil {
		return err
	}
	return checkBriefAdditions(ownership.target, prior.target, seen)
}

func briefDeclarations(body string) (map[ownedItem]string, string, error) {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	seen := map[ownedItem]string{}
	base := ""
	_, section, found := strings.Cut(body, "\n## Owners\n")
	if !found {
		return nil, "", fmt.Errorf("brief-owners: missing Owners section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	for _, line := range strings.Split(section, "\n") {
		if value, ok := strings.CutPrefix(line, "Ownership base: "); ok {
			if base != "" {
				return nil, "", fmt.Errorf("brief-owners: multiple ownership bases")
			}
			base = strings.TrimSpace(value)
		}
		fields := markdownCells(line)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "Kind", "---":
			continue
		}
		if len(fields) != 3 {
			return nil, "", fmt.Errorf("brief-owners: expected Kind, Item, Owner")
		}
		if err := addOwned(seen, fields[0], fields[1], fields[2]); err != nil {
			return nil, "", err
		}
	}
	return seen, base, nil
}

var ownershipBase = regexp.MustCompile(`^[0-9a-f]{40}$`)

func ownershipAt(root, base string) (ownershipMap, error) {
	if !ownershipBase.MatchString(base) {
		return ownershipMap{}, fmt.Errorf("brief-owners: expected the phase start commit as ownership base")
	}
	if err := exec.Command("git", "-C", root, "merge-base", "--is-ancestor", base, "HEAD").Run(); err != nil {
		return ownershipMap{}, fmt.Errorf("brief-owners: ownership base %s is not an ancestor: %w", base, err)
	}
	data, err := exec.Command("git", "-C", root, "show", base+":docs/ownership.md").Output()
	if err != nil {
		return ownershipMap{}, fmt.Errorf("brief-owners: read ownership at %s: %w", base, err)
	}
	return parseOwnership(string(data))
}

func checkBriefAdditions(current, prior, declared map[ownedItem]string) error {
	for item, owner := range current {
		switch item.kind {
		case "table", "volume", "operation", "concept":
			if prior[item] != owner && declared[item] != owner {
				return fmt.Errorf("brief-owners: declare %s %s for %s", item.kind, item.name, owner)
			}
		}
	}
	return nil
}
