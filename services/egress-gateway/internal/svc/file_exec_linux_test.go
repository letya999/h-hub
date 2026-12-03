package svc

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func TestTrustedFileDeliveryReadsAndRemovesPrivateFile(t *testing.T) {
	t.Parallel()
	if err := PrepareCredentialFiles(); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := bin.Close(); err != nil {
			t.Error(err)
		}
	}()
	secret := rand.Text()
	for _, format := range []string{"bytes", "json"} {
		checkTrustedFile(t, bin, secret, format)
	}
	left, err := os.ReadDir(credentialFileRoot)
	if err != nil || len(left) != 0 {
		t.Fatalf("credential files left behind: %v", err)
	}
}

func checkTrustedFile(t *testing.T, bin *os.File, secret, format string) {
	t.Helper()
	recipe := ev1.FileCommand{Path: "config/credential", FileFlag: "--credential-file", Format: format, Fields: "token",
		Executor: "fixture", Launch: wv1.CommandTemplate{TimeoutMillis: 2000, OutputBytes: 2048}}
	value := secret
	if format == "bytes" {
		value = base64.StdEncoding.EncodeToString([]byte(secret))
	}
	fields := map[string]string{"token": value}
	args := []string{"fixture", "-test.run=^TestFixtureReadsCredentialFile$", "--"}
	got, err := runFileExecutor(t.Context(), recipe, bin, args, fields)
	if err != nil || got.ExitCode != 0 || !strings.Contains(got.Stdout, "private-file-read") ||
		strings.Contains(got.Stdout+got.Stderr, secret) {
		t.Fatalf("unexpected trusted file outcome: %v", err)
	}
	args = append(args, "--reflect")
	if got, err := runFileExecutor(t.Context(), recipe, bin, args, fields); herrors.CodeOf(err) != herrors.CodeForbidden ||
		got.Stdout != "" || got.Stderr != "" {
		t.Fatalf("credential reflection was returned: %v", err)
	}
	recipe.Launch.TimeoutMillis = 60
	args[len(args)-1] = "--block"
	if got, err := runFileExecutor(t.Context(), recipe, bin, args, fields); herrors.CodeOf(err) != herrors.CodeUnavailable ||
		got.Stdout != "" || got.Stderr != "" {
		t.Fatalf("timed-out executor returned its output: %v", err)
	}
}

func TestFixtureReadsCredentialFile(t *testing.T) {
	t.Parallel()
	flag := slices.Index(os.Args, "--credential-file")
	if flag == -1 {
		return
	}
	file := os.Args[flag+1]
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("CLI did not receive a private file")
	}
	raw, err := os.ReadFile(file)
	if err != nil || len(raw) == 0 {
		t.Fatal("CLI could not read credential file")
	}
	if slices.Contains(os.Args, "--reflect") {
		if _, err := os.Stdout.Write(raw); err != nil {
			t.Fatal(err)
		}
		return
	}
	if slices.Contains(os.Args, "--block") {
		timer := time.NewTimer(time.Minute)
		defer timer.Stop()
		<-timer.C
		return
	}
	if _, err := fmt.Fprintln(os.Stdout, "private-file-read"); err != nil {
		t.Fatal(err)
	}
}
