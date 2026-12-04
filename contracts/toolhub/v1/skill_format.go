package v1

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	herrors "github.com/letya999/h-hub/shared/errors"
)

const (
	MaxSkillFiles = 256
	MaxSkillFile  = 512 << 10
	MaxSkillTree  = 4 << 20
)

const SkillRevisionDirectory = ".hhub-revisions"

var skillRevision = regexp.MustCompile(`^[0-9a-f]{64}$`)

func ValidSkillRevision(revision string) bool { return skillRevision.MatchString(revision) }

var skillName = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func packageRefusal(key string) error { return herrors.New(herrors.CodeInvalid, key) }

func ValidSkillMetadata(name string, m SkillMetadata) bool {
	return m.Name == name && strings.TrimSpace(m.Description) != "" &&
		utf8.RuneCountInString(m.Description) <= 1024 && utf8.RuneCountInString(m.Compatibility) <= 500
}

func ValidSkillName(name string) bool { return len(name) <= 64 && skillName.MatchString(name) }

func ValidSkillPath(p string) bool {
	if p == "." || len(p) > 240 || !fs.ValidPath(p) || strings.ContainsAny(p, "\\\x00:") {
		return false
	}
	for part := range strings.SplitSeq(p, "/") {
		if part == ".git" || strings.HasPrefix(part, ".hhub-") {
			return false
		}
	}
	return true
}

func SkillFrontmatter(raw []byte) []byte {
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	first, rest, _ := bytes.Cut(raw, []byte{'\n'})
	if !skillYAMLBoundary(first) {
		return nil
	}
	offset := 0
	for line := range bytes.SplitSeq(rest, []byte{'\n'}) {
		if skillYAMLBoundary(line) {
			return rest[:offset]
		}
		offset += len(line) + 1
	}
	return nil
}

func skillYAMLBoundary(line []byte) bool {
	return bytes.Equal(bytes.TrimSuffix(line, []byte{'\r'}), []byte("---"))
}

func DecodeSkillZIP(raw []byte) (string, map[string][]byte, error) {
	if len(raw) > MaxSkillTree {
		return "", nil, packageRefusal("err.skill-limit")
	}
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", nil, packageRefusal("err.skill-format")
	}
	if len(archive.File) == 0 || len(archive.File) > MaxSkillFiles*2 {
		return "", nil, packageRefusal("err.skill-limit")
	}
	tree := map[string][]byte{}
	seen := map[string]bool{}
	total := 0
	outer, _, _ := strings.Cut(archive.File[0].Name, "/")
	for _, file := range archive.File {
		rel, err := validateZIPPath(file, seen, outer)
		if err != nil {
			return "", nil, err
		}
		if rel == "" {
			continue
		}
		data, err := zipSkillFile(file)
		if err != nil {
			return "", nil, err
		}
		total += len(data)
		if total > MaxSkillTree {
			return "", nil, packageRefusal("err.skill-limit")
		}
		tree[rel] = data
	}
	return outer, tree, nil
}

func zipSkillFile(file *zip.File) ([]byte, error) {
	if file.UncompressedSize64 > MaxSkillFile {
		return nil, packageRefusal("err.skill-limit")
	}
	reader, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("open %s in skill archive: %w", path.Base(file.Name), err)
	}
	data, readErr := io.ReadAll(io.LimitReader(reader, MaxSkillFile+1))
	if err := errors.Join(readErr, reader.Close()); err != nil {
		return nil, fmt.Errorf("read skill archive: %w", err)
	}
	if len(data) > MaxSkillFile {
		return nil, packageRefusal("err.skill-limit")
	}
	return data, nil
}

func validateZIPPath(file *zip.File, seen map[string]bool, outer string) (string, error) {
	name := strings.TrimSuffix(file.Name, "/")
	folded := strings.ToLower(name)
	base, rel, nested := strings.Cut(name, "/")
	if !ValidSkillPath(name) || seen[folded] || base != outer || !ValidSkillName(base) {
		return "", packageRefusal("err.skill-format")
	}
	seen[folded] = true
	if file.Mode().IsDir() {
		return "", nil
	}
	if !nested || !file.Mode().IsRegular() {
		return "", packageRefusal("err.skill-format")
	}
	return rel, nil
}

func DecodeSkillPackage(raw []byte) (map[string][]byte, error) {
	name, tree, err := DecodeSkillZIP(raw)
	if err != nil {
		return nil, fmt.Errorf("decode skill package archive: %w", err)
	}
	if _, err := InspectSkill(name, tree, false); err != nil {
		return nil, err
	}
	return tree, nil
}

func EncodeSkillZIP(name string, tree map[string][]byte) ([]byte, error) {
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	for _, p := range slices.Sorted(maps.Keys(tree)) {
		f, err := writer.Create(path.Join(name, p))
		if err != nil {
			return nil, errors.Join(err, writer.Close())
		}
		if _, err := f.Write(tree[p]); err != nil {
			return nil, errors.Join(err, writer.Close())
		}
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("finish skill export: %w", err)
	}
	return data.Bytes(), nil
}
