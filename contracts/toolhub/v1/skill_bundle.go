package v1

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const MaxSkillWorkspaceArchive = MaxSkillTree + (256 << 10)

var skillExportName = regexp.MustCompile(`^([a-z0-9-]{1,64})-[a-f0-9]{12}\.zip$`)

func ValidateSkillExport(name string, raw []byte) error {
	parts := skillExportName.FindStringSubmatch(name)
	if len(parts) != 2 || !ValidSkillName(parts[1]) {
		return packageRefusal("err.invalid-arg")
	}
	if len(raw) > MaxSkillWorkspaceArchive {
		return packageRefusal("err.skill-limit")
	}
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return packageRefusal("err.skill-format")
	}
	if len(archive.File) == 0 || len(archive.File) > MaxSkillFiles {
		return packageRefusal("err.skill-limit")
	}
	return nil
}

// DecodeSkillBundle opens a pinned harness artifact using the skill package limits.
func DecodeSkillBundle(src io.Reader) (map[string][]byte, error) {
	stream, err := gzip.NewReader(src)
	if err != nil {
		return nil, fmt.Errorf("open compressed skill bundle: %w", err)
	}
	defer stream.Close() //nolint:errcheck // validated by reading through EOF
	bounded := &io.LimitedReader{R: stream, N: 64<<20 + 1}
	tree, err := readHarnessSkillArchive(bounded, ".")
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(io.Discard, bounded); err != nil {
		return nil, fmt.Errorf("verify compressed skill bundle: %w", err)
	}
	if bounded.N == 0 {
		return nil, packageRefusal("err.skill-limit")
	}
	return tree, nil
}
func readHarnessSkillArchive(in io.Reader, root string) (map[string][]byte, error) {
	files := map[string][]byte{}
	tarReader := tar.NewReader(in)
	total := 0
	for {
		h, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read pinned image skills: %w", err)
		}
		rel := harnessTarPath(h, root)
		if rel == "" {
			continue
		}
		if total+int(h.Size) > 32<<20 || len(files) >= 8000 {
			return nil, packageRefusal("err.skill-limit")
		}
		raw, err := io.ReadAll(io.LimitReader(tarReader, h.Size))
		if err != nil {
			return nil, fmt.Errorf("read bundled skill resource: %w", err)
		}
		if _, duplicate := files[rel]; duplicate {
			return nil, packageRefusal("err.skill-format")
		}
		total += len(raw)
		files[rel] = raw
	}
	return files, nil
}

func harnessTarPath(h *tar.Header, root string) string {
	relative, inside := strings.CutPrefix(h.Name, root+"/")
	if !inside || !ValidSkillPath(relative) || h.Typeflag != tar.TypeReg || h.Size > MaxSkillFile {
		return ""
	}
	return relative
}
