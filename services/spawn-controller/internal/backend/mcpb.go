package backend

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

const maxBundleContent = 64 << 20
const maxBundleMembers = 20000

type bundleManifest struct {
	Version       string                  `json:"manifest_version"`
	Config        map[string]bundleConfig `json:"user_config"`
	Compatibility struct {
		Platforms []string `json:"platforms"`
	} `json:"compatibility"`
	Server struct {
		Type   string `json:"type"`
		Entry  string `json:"entry_point"`
		Launch struct {
			Command   string                     `json:"command"`
			Args      []string                   `json:"args"`
			Env       map[string]string          `json:"env"`
			Overrides map[string]json.RawMessage `json:"platform_overrides"`
		} `json:"mcp_config"`
	} `json:"server"`
}

type bundleConfig struct {
	Type      string          `json:"type"`
	Default   json.RawMessage `json:"default"`
	Sensitive bool            `json:"sensitive"`
	Required  bool            `json:"required"`
	Multiple  bool            `json:"multiple"`
}

func buildMCPB(ctx context.Context, d *Docker, lock wv1.PackageLock, data []byte) (string, error) {
	key := lock.Key()
	if key == "" || len(data) > wv1.MaxBundleArchive || !lock.Verify(data) {
		return "", fmt.Errorf("cannot build an unverified MCPB")
	}
	tag := "hhub-package:" + key
	archive, err := openMCPB(data, *lock.MCPB)
	if err != nil {
		return "", err
	}
	if image, err := d.ImageID(ctx, tag); !isNotFound(err) {
		return image, err
	}
	base, err := d.ActivateOCI(ctx, lock.Base)
	if err != nil {
		return "", err
	}
	content, err := mcpbContext(base, archive)
	if err != nil {
		return "", err
	}
	if err := buildOffline(ctx, d, tag, content); err != nil {
		return "", err
	}
	return d.ImageID(ctx, tag)
}

func openMCPB(raw []byte, input wv1.MCPBInput) ([]*zip.File, error) {
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(archive.File) > maxBundleMembers {
		return nil, fmt.Errorf("invalid MCPB archive")
	}
	files, err := bundleFiles(archive.File)
	if err != nil {
		return nil, err
	}
	manifest, entry := files["manifest.json"], files[input.Entry]
	if manifest == nil || entry == nil || manifest.UncompressedSize64 > 64<<10 ||
		(input.Runtime == "binary" && entry.Mode().Perm()&0o111 == 0) {
		return nil, fmt.Errorf("missing MCPB manifest or entry point")
	}
	if err := checkBundleManifest(manifest, input); err != nil {
		return nil, err
	}
	return archive.File, nil
}

func bundleFiles(members []*zip.File) (map[string]*zip.File, error) {
	files := make(map[string]*zip.File, len(members))
	var total uint64
	for _, f := range members {
		name := strings.TrimSuffix(f.Name, "/")
		_, duplicate := files[name]
		if duplicate || !validBundleMember(f, name, maxBundleContent-total) {
			return nil, fmt.Errorf("unsafe or oversized MCPB archive member")
		}
		total += f.UncompressedSize64
		files[name] = nil
		if f.Mode().IsRegular() {
			files[name] = f
		}
	}
	for name := range files {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if files[parent] != nil {
				return nil, fmt.Errorf("MCPB file conflicts with a directory")
			}
		}
	}
	return files, nil
}

func validBundleMember(f *zip.File, name string, remaining uint64) bool {
	mode := f.Mode().Type()
	return (mode == 0 || mode == fs.ModeDir) && wv1.ValidBundlePath(name) && f.UncompressedSize64 <= remaining
}

func checkBundleManifest(file *zip.File, input wv1.MCPBInput) error {
	reader, err := file.Open()
	if err != nil {
		return fmt.Errorf("open MCPB manifest: %w", err)
	}
	raw, err := io.ReadAll(io.LimitReader(reader, 64<<10+1))
	if err := errors.Join(err, reader.Close()); err != nil {
		return fmt.Errorf("read MCPB manifest: %w", err)
	}
	return verifyBundleLaunch(raw, input)
}

func verifyBundleLaunch(raw []byte, input wv1.MCPBInput) error {
	var m bundleManifest
	if json.Unmarshal(raw, &m) != nil || !slices.Contains([]string{"0.3", "0.4"}, m.Version) ||
		m.Server.Type != input.Runtime || m.Server.Entry != input.Entry || !m.supportsLinux() {
		return fmt.Errorf("MCPB manifest differs from the reviewed launch")
	}
	launch := m.Server.Launch
	if len(launch.Overrides) != 0 || !slices.Equal(m.bundleArgv(input), input.Program()) || !m.validEnvironment(input) {
		return fmt.Errorf("unsupported or unreviewed MCPB launch")
	}
	return nil
}

func (m bundleManifest) supportsLinux() bool {
	return len(m.Compatibility.Platforms) == 0 || slices.Contains(m.Compatibility.Platforms, "linux")
}

func (m bundleManifest) bundleArgv(input wv1.MCPBInput) []string {
	launch := m.Server.Launch
	command := launch.Command
	if input.Runtime == "python" && command == "python" {
		command = "python3"
	}
	argv := append([]string{command}, launch.Args...)
	for i, arg := range argv {
		argv[i] = strings.ReplaceAll(arg, "${__dirname}", wv1.BundleDir)
	}
	entry := 1
	if input.Runtime == "binary" {
		entry = 0
	}
	if len(argv) > entry && argv[entry] == input.Entry {
		argv[entry] = wv1.BundleDir + "/" + input.Entry
	}
	return argv
}

func (m bundleManifest) validEnvironment(input wv1.MCPBInput) bool {
	env := m.Server.Launch.Env
	if input.PythonLib {
		if env["PYTHONPATH"] != "${__dirname}/server/lib" {
			return false
		}
		delete(env, "PYTHONPATH")
	}
	return len(env) == len(input.SecretEnv) && m.validCredentialPlaceholders(input, env)
}

func (m bundleManifest) validCredentialPlaceholders(input wv1.MCPBInput, env map[string]string) bool {
	fields := make(map[string]bool)
	for name, field := range input.SecretEnv {
		if env[name] != "${user_config."+field+"}" || !m.Config[field].validSecret() {
			return false
		}
		fields[field] = true
	}
	return len(fields) == len(m.Config)
}

func (c bundleConfig) validSecret() bool {
	return c.Type == "string" && c.Required && c.Sensitive && !c.Multiple && len(c.Default) == 0
}

func mcpbContext(base string, files []*zip.File) (*bytes.Buffer, error) {
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	dockerfile := "FROM " + base + "\nCOPY bundle/ " + wv1.BundleDir + "/\nWORKDIR " + wv1.BundleDir + "\nUSER 65534:65534\n"
	if err := writeGitFile(w, "Dockerfile", int64(len(dockerfile)), 0o444, strings.NewReader(dockerfile)); err != nil {
		return nil, err
	}
	for _, file := range files {
		if file.Mode().IsRegular() {
			if err := copyBundleMember(w, file); err != nil {
				return nil, err
			}
		}
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("finish MCPB build context: %w", err)
	}
	return &out, nil
}

func copyBundleMember(w *tar.Writer, file *zip.File) error {
	reader, err := file.Open()
	if err != nil {
		return fmt.Errorf("open MCPB member: %w", err)
	}
	mode := int64(0o444)
	if file.Mode().Perm()&0o111 != 0 {
		mode = 0o555
	}
	err = writeGitFile(w, "bundle/"+file.Name, int64(file.UncompressedSize64), mode, reader)
	_, tailErr := io.Copy(io.Discard, io.LimitReader(reader, 1))
	return errors.Join(err, tailErr, reader.Close())
}
