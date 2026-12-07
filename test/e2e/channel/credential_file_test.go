//go:build hhube2e

package channel

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

const fileProofExecutable = `#!/bin/sh
set -eu
test "$1" = --credential-file
case "$2" in /dev/shm/hhub-credential-files/call-*/nested/credential.bin) ;; *) exit 2 ;; esac
test "$(/bin/busybox stat -c %a "$2")" = 600
/bin/busybox sha256sum < "$2" | /bin/busybox cut -d ' ' -f1
`

func TestTrustedCLIUsesApprovedCredentialFile(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.credential-application.approved-recipient")
	ref := installFileProofRecipe(t)
	f := newWorkspaceProof(t, "file-credential-"+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]}}`)
	p := f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]},"tools":{"connectors":["fileproof"]}}`)
	input := f.load("connect-file", []workspaceStep{
		{Calls: []workspaceCall{{"connectors_begin", fmt.Sprintf(`{"recipe":%q,"target":"fileproof"}`, ref)}}},
		{ToolResult: `"state":"pending"`, Respond: "File credential review pending."},
	})
	f.chat("connect-file", input, "fileproof")
	f.inject("approve-file", "1", f.cursor)
	link := awaitMockForm(t, f)
	secret := rand.Text()
	submitMockForm(t, link, "http://"+link.Host, map[string]string{"token": base64.StdEncoding.EncodeToString([]byte(secret))}, http.StatusNoContent)
	const tool = "conn_fileproof_read_file"
	awaitMockFormTool(t, f, p.Digest, tool)
	f.script("read-file", []workspaceCheck{{tool, "{}", fmt.Sprintf("%x", sha256.Sum256([]byte(secret)))}})
	if got := DockerOutput(t, "exec", StackContainer("egress-gateway"), "ls", "-A", "/dev/shm/hhub-credential-files"); strings.TrimSpace(string(got)) != "" {
		t.Fatal("the credential file survived the tool call")
	}
	assertFormCanary(t, f, map[string]string{"token": secret})
}

func installFileProofRecipe(t *testing.T) string {
	t.Helper()
	name := "credential-file-proof"
	path := ev1.TrustedExecutorDir + "/" + name
	container := StackContainer("egress-gateway")
	DockerOutput(t, "exec", container, "sh", "-ec", `mkdir -p "$(dirname "$1")"; printf '%s' "$2" > "$1"; chmod 0555 "$1"`, "install", path, fileProofExecutable)
	t.Cleanup(func() { DockerOutput(t, "exec", container, "rm", "-f", path) })
	command := ev1.FileCommand{Executor: name, Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(fileProofExecutable))),
		Tool: "read_file", Path: "nested/credential.bin", Format: "bytes", Fields: "token", FileFlag: "--credential-file",
		Launch: wv1.CommandTemplate{Argv: []string{path}, TimeoutMillis: 2000, OutputBytes: 2048,
			Parameters: json.RawMessage(`{"type":"object","additionalProperties":false}`)}, Probe: json.RawMessage(`{}`)}
	ref := "command:credential-file-" + Nonce + "@1"
	if _, err := operatorPackageClient(t).RecipeImport(t.Context(), thv1.RecipeImportReq{Ref: ref, File: &command}); err != nil {
		t.Fatal(err)
	}
	return ref
}
