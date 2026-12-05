package registry

import (
	"maps"
	"path"
	"slices"
	"strings"

	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
)

func ListImageSkills(source string, archive map[string][]byte) ([]thv1.SkillCandidate, []string) {
	var found []thv1.SkillCandidate
	var rejected []string
	for _, file := range slices.Sorted(maps.Keys(archive)) {
		if path.Base(file) != thv1.SkillFile {
			continue
		}
		dir := path.Dir(file)
		item, err := thv1.InspectSkillOrigin(path.Base(dir), source, PackageInArchive(archive, dir))
		if err != nil {
			rejected = append(rejected, dir)
			continue
		}
		found = append(found, thv1.SkillCandidate{Entry: item, Folder: dir})
	}
	return found, rejected
}

func PackageInArchive(archive map[string][]byte, folder string) map[string][]byte {
	tree := map[string][]byte{}
	for file, data := range archive {
		rel, ok := strings.CutPrefix(file, folder+"/")
		if ok {
			tree[rel] = data
		}
	}
	return tree
}
