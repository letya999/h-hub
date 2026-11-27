package svc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
)

type scriptArguments struct {
	Name        string `json:"name"`
	Language    string `json:"language"`
	Source      string `json:"source"`
	Description string `json:"description"`
}

var scriptNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

var secretShapes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(api[_-]?key|secret|password|token)\s*[:=]\s*["'` + "`" + `][^"'` + "`" + `\s]{12,}`),
	regexp.MustCompile(`sk-[a-zA-Z0-9]{20,}`),
	regexp.MustCompile(`ghp_[a-zA-Z0-9]{30,}`),
	regexp.MustCompile(`AKIA[A-Z0-9]{16}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
}

func scanScriptSecrets(source string) error {
	for _, shape := range secretShapes {
		if shape.MatchString(source) {
			return herrors.New(herrors.CodeInvalid, "err.script-secret")
		}
	}
	return nil
}

func decodeScriptArguments(raw json.RawMessage) (scriptArguments, error) {
	var a scriptArguments
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return a, herrors.Wrap(herrors.CodeInvalid, "err.invalid-arg", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return a, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return a, nil
}

func scriptEntry(language string) (string, error) {
	switch language {
	case "python":
		return "main.py", nil
	case "ts":
		return "main.ts", nil
	case "go":
		return "main.go", nil
	case "rust":
		return "main.rs", nil
	}
	return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg").With("slot", "language") //nolint:wrapcheck // shared error form
}

func invokeScript(s *Server, ctx context.Context, c toolCall) (json.RawMessage, error) {
	a, err := decodeScriptArguments(c.args)
	if err != nil {
		return nil, err
	}
	switch c.name {
	case "script_save":
		return scriptSave(s, ctx, c, a)
	case "script_list":
		return scriptList(s, ctx, c)
	case "script_remove":
		return scriptRemove(s, ctx, c, a)
	}
	return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
}

func validScriptSave(a scriptArguments) error {
	if _, err := scriptEntry(a.Language); err != nil {
		return err
	}
	if !scriptNameRe.MatchString(a.Name) || a.Source == "" || len(a.Source) > 128<<10 {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return scanScriptSecrets(a.Source)
}

func scriptSave(s *Server, ctx context.Context, c toolCall, a scriptArguments) (json.RawMessage, error) {
	entry, err := scriptEntry(a.Language)
	if err != nil {
		return nil, err
	}
	if err := validScriptSave(a); err != nil {
		return nil, err
	}
	if pending, err := scriptApproval(s, ctx, c, a); err != nil || pending != nil {
		return pending, err
	}
	cl, err := s.spawnClient(ctx)
	if err != nil {
		return nil, err
	}
	if err := scriptWriteFiles(ctx, cl, c, a, entry); err != nil {
		return nil, err
	}
	verdict, err := scriptValidate(s, ctx, c, a, entry)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(verdict)
	if err != nil {
		return nil, fmt.Errorf("script result: %w", err)
	}
	return raw, nil
}

func scriptApproval(s *Server, ctx context.Context, c toolCall, a scriptArguments) (json.RawMessage, error) {
	id := sha256.Sum256([]byte("script\x00" + a.Name + "\x00" + a.Language + "\x00" + a.Source))
	prompt := locale.T(locale.EN, "tool.script.approve", "name", a.Name, "language", a.Language)
	pending, err := ownerreq.ApproveAction(s.oreq, ctx, c.claims, hex.EncodeToString(id[:]), prompt)
	if err != nil {
		return nil, fmt.Errorf("script approval: %w", err)
	}
	if pending.State == "pending" {
		return ownerRequestResult(pending)
	}
	return nil, nil
}

func scriptWriteFiles(ctx context.Context, cl *sv1.Client, c toolCall, a scriptArguments, entry string) error {
	manifest := fmt.Sprintf("name: %s\nlanguage: %s\nentry: %s\ndescription: %s\n",
		a.Name, a.Language, entry, strings.ReplaceAll(a.Description, "\n", " "))
	writes := []struct{ path, text string }{
		{"scripts/" + a.Name + "/script.yaml", manifest},
		{"scripts/" + a.Name + "/" + entry, a.Source},
	}
	for _, w := range writes {
		res, err := cl.Workspace(ctx, sv1.WorkspaceReq{Owner: c.claims.Owner, Space: c.claims.Space,
			Digest: c.specDigest, Key: c.receipt.ID + "-" + a.Name, Operation: "write", Path: w.path, Text: w.text})
		if err != nil || !res.OK {
			return fmt.Errorf("write script file %s: %w", w.path, err)
		}
	}
	return nil
}

type scriptVerdict struct {
	Name     string `json:"name"`
	Language string `json:"language"`
	OK       bool   `json:"ok"`
	Compiled bool   `json:"compiled,omitempty"`
	Errors   string `json:"errors,omitempty"`
	Shim     string `json:"shim,omitempty"`
}

// scriptValidate compiles or syntax-checks the script inside the worker.
// The validation command installs the executable PATH shim on success.
func scriptValidate(s *Server, ctx context.Context, c toolCall, a scriptArguments, entry string) (scriptVerdict, error) {
	cl, err := s.spawnClient(ctx)
	if err != nil {
		return scriptVerdict{}, err
	}
	worker, err := claimTerminal(ctx, cl, sv1.ClaimWorkerReq{
		Owner: c.claims.Owner, Space: c.claims.Space, Digest: c.specDigest, Profile: "terminal",
		Key: "script-" + a.Name + "-" + c.receipt.ID,
	})
	if err != nil {
		return scriptVerdict{}, err
	}
	checkCmd := scriptCheckCommands(a, entry)
	peer := wv1.NewHTTPClient(wv1.SocketPath(worker.SocketSlot), worker.Token, 5*time.Minute)
	var res wv1.ExecResp
	callErr := peer.DoLimit(ctx, httpapi.Call{Method: http.MethodPost, Path: wv1.ExecPath,
		Req:  wv1.ExecReq{Command: checkCmd, TimeoutMS: int((4 * time.Minute).Milliseconds()), YieldMS: int((4 * time.Minute).Milliseconds())},
		Resp: &res, Key: "script-check-" + a.Name + "-" + c.receipt.ID, Limit: 64 << 10})
	verdict := scriptVerdict{Name: a.Name, Language: a.Language}
	if callErr != nil {
		verdict.Errors = "worker validation unavailable: " + callErr.Error()
		return verdict, nil //nolint:nilerr // validation failure is data, not an error
	}
	out := res.Stdout + res.Output
	if res.ExitCode != 0 {
		verdict.Errors = trimScriptErrors(out)
		return verdict, nil
	}
	verdict.OK = true
	verdict.Compiled = a.Language == "go" || a.Language == "rust"
	verdict.Shim = "scripts/.bin/" + a.Name
	return verdict, nil
}

func trimScriptErrors(out string) string {
	out = strings.TrimSpace(out)
	if len(out) > 2000 {
		out = out[:1000] + "\n...\n" + out[len(out)-900:]
	}
	return out
}

// scriptCheckCommands renders the language-specific validation command.
// On success the command itself installs the executable PATH shim, so
// validation and publication are one atomic worker operation. Go and
// Rust compile into the workspace build cache keyed by source hash, so
// repeat runs start in milliseconds.
func scriptCheckCommands(a scriptArguments, entry string) string {
	sum := sha256.Sum256([]byte(a.Source))
	hash := hex.EncodeToString(sum[:8])
	src := "/workspace/scripts/" + a.Name + "/" + entry
	bin := "/workspace/scripts/.build/" + a.Name + "-" + hash
	shimPath := "/workspace/scripts/.bin/" + a.Name
	install := func(target string) string {
		return " && printf '#!/bin/bash\\nexec " + target + ` "$@"\n' > ` + shimPath + " && chmod +x " + shimPath
	}
	switch a.Language {
	case "go":
		return "mkdir -p /workspace/scripts/.build && go build -o " + bin + " " + src + " 2>&1" + install(bin)
	case "rust":
		return "mkdir -p /workspace/scripts/.build && rustc -O -o " + bin + " " + src + " 2>&1" + install(bin)
	case "python":
		return "python3 -m py_compile " + src + " 2>&1" + install("python3 "+src)
	case "ts":
		return "node --experimental-strip-types --check " + src + " 2>&1" + install("node --experimental-strip-types "+src)
	}
	return ""
}

func scriptList(s *Server, ctx context.Context, c toolCall) (json.RawMessage, error) {
	cl, err := s.spawnClient(ctx)
	if err != nil {
		return nil, err
	}
	res, err := cl.Workspace(ctx, sv1.WorkspaceReq{Owner: c.claims.Owner, Space: c.claims.Space,
		Digest: c.specDigest, Key: c.receipt.ID, Operation: "list", Path: "scripts"})
	if err != nil {
		return nil, fmt.Errorf("list scripts: %w", err)
	}
	names := make([]string, 0, len(res.Entries))
	for _, e := range res.Entries {
		if e != ".bin" && e != ".build" {
			names = append(names, e)
		}
	}
	raw, err := json.Marshal(map[string]any{"scripts": names})
	if err != nil {
		return nil, fmt.Errorf("encode script list: %w", err)
	}
	return raw, nil
}

func scriptRemove(s *Server, ctx context.Context, c toolCall, a scriptArguments) (json.RawMessage, error) {
	if !scriptNameRe.MatchString(a.Name) {
		return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	cl, err := s.spawnClient(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range []string{"scripts/" + a.Name, "scripts/.bin/" + a.Name} {
		if _, err := cl.Workspace(ctx, sv1.WorkspaceReq{Owner: c.claims.Owner, Space: c.claims.Space,
			Digest: c.specDigest, Key: c.receipt.ID + "-rm", Operation: "remove", Path: p}); err != nil {
			return nil, fmt.Errorf("remove %s: %w", p, err)
		}
	}
	raw, err := json.Marshal(map[string]any{"removed": a.Name})
	if err != nil {
		return nil, fmt.Errorf("encode script removal: %w", err)
	}
	return raw, nil
}
