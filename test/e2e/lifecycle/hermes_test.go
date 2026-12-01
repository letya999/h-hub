//go:build hhube2e

package lifecycle

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

func TestHermesPinnedProcess(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.harness-pinned")
	owner := "hermes_image_" + Nonce
	scope := OwnerSpace{Owner: owner, Space: EnsureSpace(t, owner, Idem("hermes-pin"))}
	cid := warmRuntime(t, scope)
	raw, err := os.ReadFile("/src/deploy/hermes-image.ref")
	if err != nil {
		t.Fatal(err)
	}
	ref := strings.TrimSpace(string(raw))
	image := strings.TrimSpace(string(DockerOutput(t, "inspect", "--format", "{{.Config.Image}}", cid)))
	memory := strings.TrimSpace(string(DockerOutput(t, "inspect", "--format", "{{.HostConfig.Memory}}", cid)))
	if memory != strconv.Itoa(384<<20) {
		t.Fatalf("base passport memory limit in Docker: %s bytes", memory)
	}
	top := string(DockerOutput(t, "top", cid, "-eo", "pid,args"))
	if image != ref || !strings.Contains(top, "/opt/hermes/.venv/bin/python -P -m hermes_cli.main gateway run") {
		t.Fatalf("expected a pinned, running upstream process, got %s\n%s", image, top)
	}
	assertRuntimeEnv(t, cid)
	if strings.Contains(string(DockerOutput(t, "logs", cid)), "PLAYWRIGHT_BROWSERS_PATH") {
		t.Fatal("runtime log exposes an inherited image environment key")
	}
	service := TaskServiceSpawnClient(t, scope.Space)
	first, err := service.EnsureRuntime(context.Background(), sv1.EnsureRuntimeReq{Space: scope.Space})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.EnsureRuntime(context.Background(), sv1.EnsureRuntimeReq{Space: scope.Space})
	if err != nil || first.Runtime != second.Runtime {
		t.Fatalf("repeated EnsureRuntime changed the runtime: %q != %q, %v", first.Runtime, second.Runtime, err)
	}
	var same string
	if err := AdminDB(t, "spawn_controller").QueryRow(`SELECT container FROM runtimes WHERE id=$1`, first.Runtime).Scan(&same); err != nil || same != cid {
		t.Fatalf("repeated EnsureRuntime changed the container: %q != %q, %v", same, cid, err)
	}
	for _, path := range []string{"/var/tmp/config.yaml", "/var/tmp/tools.json", "/var/tmp/.env", "/var/tmp/.op.env"} {
		if _, err := ExecDocker(cid, "sh", "-c", `exec 3>>"$1"`, "sh", path); err == nil {
			t.Fatalf("Hermes can write its launch policy at %s", path)
		}
	}
	tag, _, _ := strings.Cut(ref, "@")
	badDigest := "sha256:" + strings.Repeat("a", 64)
	c := SpawnClient(t, scope)
	db := AdminDB(t, "spawn_controller")
	for _, image := range []string{tag, tag + "@" + badDigest, badDigest} {
		doc, err := json.Marshal(map[string]any{"stack": map[string]string{"image": image}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.SubmitLayers(context.Background(), sv1.SubmitLayersReq{Space: scope.Space, Role: "platform", Docs: doc})
		testkit.Deny(t, "sys.harness-pinned", herrors.CodeOf(err) == herrors.CodeInvalid)
		// Fault-inject a corrupted stored passport as well: a warm container cannot mask it.
		if _, err := db.ExecContext(context.Background(), `UPDATE spaces SET
			spec=jsonb_set(spec,'{stack,image}',to_jsonb($2::text)) WHERE id=$1`, scope.Space, image); err != nil {
			t.Fatal(err)
		}
		ready, err := service.EnsureRuntime(context.Background(), sv1.EnsureRuntimeReq{Space: scope.Space})
		testkit.Deny(t, "sys.harness-pinned", !ready.Ready && herrors.CodeOf(err) == herrors.CodeInvalid)
	}
}

func assertRuntimeEnv(t *testing.T, cid string) {
	t.Helper()
	actual := runtimeProcessEnv(t, cid)
	assertExactEnv(t, "adapter", actual["adapter"], map[string]string{
		"HHUB_SUB": "harness-runtime", "HHUB_CONFIG": "/etc/hhub/render/config.json",
		"PATH": "/usr/local/bin:/usr/bin:/bin", "HOME": "/var/tmp", "HOSTNAME": "<runtime>",
	})
	assertExactEnv(t, "hermes", actual["hermes"], map[string]string{
		"PATH": "/opt/hermes/bin:/opt/hermes/.venv/bin:/usr/local/bin:/usr/bin:/bin",
		"HOME": "/var/tmp", "HERMES_HOME": "/var/tmp", "HERMES_ENABLE_PROJECT_PLUGINS": "0",
		"HERMES_WRITE_SAFE_ROOT": "/var/tmp/workspace", "PYTHONDONTWRITEBYTECODE": "1",
		"PYTHONNOUSERSITE": "1", "PYTHONUNBUFFERED": "1", "XDG_RUNTIME_DIR": "/tmp/hermes-runtime",
		"API_SERVER_ENABLED": "true", "API_SERVER_HOST": "127.0.0.1", "API_SERVER_KEY": "<secret>",
	})
}

func runtimeProcessEnv(t *testing.T, cid string) map[string]map[string]string {
	t.Helper()
	script := `import os,json
out={}
for pid in os.listdir("/proc"):
    if not pid.isdigit(): continue
    try:
        cmd=open("/proc/"+pid+"/cmdline","rb").read().split(b"\0")
        env=open("/proc/"+pid+"/environ","rb").read().decode().split("\0")
    except (OSError,UnicodeDecodeError): continue
    kind=""
    if cmd and cmd[0]==b"/hhub-adapter": kind="adapter"
    if any(b"hermes_cli.main" in part for part in cmd): kind="hermes"
    if kind and kind not in out: out[kind]=[x for x in env if x]
print(json.dumps(out))`
	raw, err := ExecDocker(cid, "/usr/bin/python3", "-c", script)
	if err != nil {
		t.Fatalf("read runtime process environment: %v: %s", err, raw)
	}
	var listed map[string][]string
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatalf("decode runtime process environment: %v", err)
	}
	out := map[string]map[string]string{}
	for kind, entries := range listed {
		out[kind] = map[string]string{}
		for _, entry := range entries {
			key, value, _ := strings.Cut(entry, "=")
			out[kind][key] = value
		}
	}
	return out
}

func envKeys(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for key := range env {
		out = append(out, key)
	}
	slices.Sort(out)
	return out
}

func assertExactEnv(t *testing.T, process string, actual, expected map[string]string) {
	t.Helper()
	if len(actual) == 0 {
		t.Fatalf("%s process environment missing", process)
	}
	compare := make(map[string]string, len(actual)+1)
	for key, value := range actual {
		compare[key] = value
	}
	masked := make(map[string]string, len(expected)+1)
	for key, value := range expected {
		masked[key] = value
	}
	for _, key := range []string{"HOSTNAME", "API_SERVER_KEY"} {
		if _, ok := masked[key]; !ok {
			continue
		}
		if compare[key] == "" {
			t.Fatalf("%s process misses dynamic key %s", process, key)
		}
		compare[key], masked[key] = "<dynamic>", "<dynamic>"
	}
	if len(compare) != len(masked) {
		t.Fatalf("%s process environment keys differ: got %v want %v", process, envKeys(compare), envKeys(masked))
	}
	for key, want := range masked {
		if compare[key] != want {
			t.Fatalf("%s process environment differs at key %s", process, key)
		}
	}
}

func TestHermesPassportTools(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.harness-tool-list", "adr.harness-boundary.adapter-ownership")
	owner := "hermes_tools_" + Nonce
	space, code := AddUser(t, owner)
	scope := OwnerSpace{Owner: owner, Space: space}
	cursor := int64(0)
	talk := func(text, answer string) {
		t.Helper()
		_, err := MockClient(t, owner, "Inject").Inject(context.Background(), cv1.InjectReq{
			External: owner, UpdateID: Idem("tools", owner, strconv.FormatInt(cursor, 10)), Text: text})
		if err != nil {
			t.Fatal(err)
		}
		cursor = WaitMock(t, owner, cursor, answer, 3*time.Minute)
	}
	talk("/start "+code, "Account linked")
	_, err := SpawnClient(t, scope).SubmitLayers(context.Background(), sv1.SubmitLayersReq{Space: space, Role: "user",
		Docs: json.RawMessage(`{"workspace":{"files":{"soul.md":"public space persona","agents.md":"public space instructions","other.md":"private workspace fixture"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	previous := ""
	for _, selected := range [][]string{{"probe"}, {}} {
		digest := activateToolsets(t, scope, selected)
		expected := "probe_echo"
		if len(selected) == 0 {
			expected = ""
		}
		talk("list my current tools", "answer: tools ["+expected+"]")
		cid := strings.TrimSpace(string(DockerOutput(t, "ps", "-q", "--filter", "label=hhub.space="+space,
			"--filter", "label=hhub.digest="+digest)))
		if cid == "" || cid == previous {
			t.Fatalf("expected a new runtime for %v, got %q", selected, cid)
		}
		rejectStartupFault(t, scope.Space, digest, cid, len(selected) == 0)
		previous = cid
	}
}

func activateToolsets(t *testing.T, scope OwnerSpace, names []string) string {
	t.Helper()
	doc, err := json.Marshal(map[string]any{"tools": map[string][]string{"core": names, "extended": {}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = SpawnClient(t, scope).SubmitLayers(context.Background(), sv1.SubmitLayersReq{
		Space: scope.Space, Role: "platform", Docs: doc})
	if err != nil {
		t.Fatal(err)
	}
	_, act := apply(t, scope)
	return act.Digest
}

func rejectStartupFault(t *testing.T, space, digest, cid string, digestFault bool) {
	t.Helper()
	raw, err := ExecDocker(cid, "cat", "/etc/hhub/render/projection.json")
	if err != nil {
		t.Fatal(err)
	}
	var projection map[string]any
	if err := json.Unmarshal(raw, &projection); err != nil {
		t.Fatal(err)
	}
	reason := "unknown native Hermes tool"
	if digestFault {
		projection["digest"] = "sha256:" + strings.Repeat("a", 64)
		reason = "digest does not match"
	} else {
		projection["native"] = []string{"not-a-hermes-tool"}
	}
	corrupt, err := json.Marshal(projection)
	if err != nil {
		t.Fatal(err)
	}
	write := func(value []byte) error {
		_, err := ExecDocker(StackContainer("spawn-controller"), "sh", "-c", `printf %s "$1" > "$2"`, "sh",
			string(value), "/render/"+space+"/"+digest+"/projection.json")
		return err
	}
	if err := write(corrupt); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := write(raw); err != nil {
			t.Errorf("restore the disposable space's projection: %v", err)
		}
	})
	DockerOutput(t, "restart", cid)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	d := testkit.NewDocker(t)
	code, err := d.Wait(ctx, cid)
	if err != nil {
		t.Fatal(err)
	}
	logs, err := d.Logs(ctx, cid)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Deny(t, "sys.harness-tool-list", code == 1 && strings.Contains(logs, reason))
	testkit.Deny(t, "adr.harness-boundary.adapter-ownership", code == 1 && strings.Contains(logs, reason))
}
