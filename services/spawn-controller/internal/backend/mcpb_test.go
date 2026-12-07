package backend

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io/fs"
	"testing"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

const bundleManifestFixture = `{"manifest_version":"0.4","server":{"type":%q,"entry_point":"server/main","mcp_config":{"command":%q,"args":%s}}}`

func TestMCPBSupportedLaunchesMatchTheManifest(t *testing.T) {
	t.Parallel()
	for _, runtime := range []struct{ kind, command, args string }{
		{"binary", "${__dirname}/server/main", "[]"},
		{"node", "node", `["${__dirname}/server/main"]`},
		{"python", "python", `["${__dirname}/server/main"]`},
	} {
		t.Run(runtime.kind, func(t *testing.T) {
			t.Parallel()
			input := wv1.MCPBInput{Runtime: runtime.kind, Entry: "server/main"}
			manifest := fmt.Sprintf(bundleManifestFixture, runtime.kind, runtime.command, runtime.args)
			files, err := openMCPB(bundleArchiveFixture(t, manifest, []bundleMember{{input.Entry, 0o755}}), input)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := mcpbContext("sha256:base", files); err != nil {
				t.Fatal(err)
			}
			input.Args = []string{"--different"}
			if _, err := openMCPB(bundleArchiveFixture(t, manifest, []bundleMember{{input.Entry, 0o755}}), input); err == nil {
				t.Fatal("MCPB launch drift was accepted")
			}
		})
	}
}

func TestMCPBRefusesUnsafeArchiveMembers(t *testing.T) {
	t.Parallel()
	input := wv1.MCPBInput{Runtime: "binary", Entry: "server/main"}
	manifest := fmt.Sprintf(bundleManifestFixture, "binary", "${__dirname}/server/main", "[]")
	for _, extra := range []bundleMember{{"../outside", 0o644}, {"manifest.json", 0o644},
		{"server/main/child", 0o644}, {"server/link", fs.ModeSymlink | 0o777}} {
		t.Run(extra.name, func(t *testing.T) {
			t.Parallel()
			data := bundleArchiveFixture(t, manifest, []bundleMember{{input.Entry, 0o755}, extra})
			if _, err := openMCPB(data, input); err == nil {
				t.Fatal("unsafe MCPB path was accepted")
			}
		})
	}
}

func TestMCPBUsesOnlyReviewedCredentialPlaceholders(t *testing.T) {
	t.Parallel()
	const manifest = `{"manifest_version":"0.4","server":{"type":"python","entry_point":"server/main.py","mcp_config":{
		"command":"python","args":["server/main.py"],"env":{"PYTHONPATH":"${__dirname}/server/lib","API_KEY":"${user_config.token}"}
	}},"user_config":{"token":{"type":"string","required":true,"sensitive":true}}}`
	input := wv1.MCPBInput{Runtime: "python", Entry: "server/main.py", PythonLib: true, SecretEnv: map[string]string{"API_KEY": "token"}}
	if err := verifyBundleLaunch([]byte(manifest), input); err != nil {
		t.Fatal(err)
	}
	input.SecretEnv["API_KEY"] = "unreviewed"
	if err := verifyBundleLaunch([]byte(manifest), input); err == nil {
		t.Fatal("accepted an unmapped manifest credential")
	}
}

type bundleMember struct {
	name string
	mode fs.FileMode
}

func bundleArchiveFixture(t *testing.T, manifest string, members []bundleMember) []byte {
	t.Helper()
	var body bytes.Buffer
	z := zip.NewWriter(&body)
	for _, m := range append([]bundleMember{{"manifest.json", 0o644}}, members...) {
		header := &zip.FileHeader{Name: m.name}
		header.SetMode(m.mode)
		w, err := z.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(manifest)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes()
}
