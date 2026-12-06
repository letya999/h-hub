package descriptor

import (
	"bytes"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"text/template"
)

// composeView is the flattened data the template renders.
type composeView struct {
	Postgres       Postgres
	Volumes        []Volume
	Services       []svcView
	Infrastructure []infraView
	Keys           []string // keys-* volumes keydist populates
}

type infraView struct {
	Name        string
	Profile     string
	Image       string
	Mem         string
	CPU         float64
	Pids        int
	Privileged  bool
	Command     []string
	Healthcheck string
	Networks    []string
	Mounts      []string
}

type svcView struct {
	Name     string
	Mem      string
	CPU      float64
	Pids     int
	Env      []envKV
	Mounts   []string
	Networks []networkView
}

type networkView struct {
	Name    string
	Aliases string
}

type envKV struct{ K, V string }

const (
	keysPath       = "/etc/hhub"
	keysPref       = "keys-"
	composeProject = "hhub"
	runtimeImage   = "${HHUB_RUNTIME_IMAGE:-hhub-harness-runtime:${HHUB_IMAGE_TAG:-local}}"
)

var composeTpl = template.Must(template.New("compose").Funcs(template.FuncMap{
	"quote": strconv.Quote,
}).Parse(`# GENERATED from deploy/descriptor.yaml by tools/descriptor - do not edit.
name: ${HHUB_PROJECT:-hhub}
services:
  postgres:
    image: {{ .Postgres.Image }}
    container_name: ${HHUB_CONTAINER_PREFIX:-}postgres
    restart: unless-stopped
    mem_limit: {{ .Postgres.Mem }}
    cpus: {{ .Postgres.CPU }}
    pids_limit: {{ .Postgres.Pids }}
    environment:
      POSTGRES_HOST_AUTH_METHOD: trust
    volumes:
      - {{ .Postgres.Volume }}:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U postgres"]
      interval: 5s
      timeout: 3s
      retries: 12
    networks: [hhub]
  init:
    image: hhub-hubctl:local
    command: ["init"]
    profiles: [install]
    environment:
      HHUB_ADMIN_DSN: postgres://postgres@postgres:5432/postgres?sslmode=disable
      HHUB_CONFIG_DIR: /etc/hhub
      HHUB_DESCRIPTOR: /descriptor.yaml
      HHUB_KEK_DIR: /run/hhub-secrets
    volumes:
      - hhub-conf:/etc/hhub
      - ./descriptor.yaml:/descriptor.yaml:ro
      - ${HHUB_DATA_DIR:-./../../h-hub-data}/secrets:/run/hhub-secrets
    networks: [hhub]
  keydist:
    image: hhub-hubctl:local
    container_name: ${HHUB_CONTAINER_PREFIX:-}keydist
    entrypoint: ["keydist"]
    command: ["--conf", "/conf", "--keys", "/keys", "--descriptor", "/descriptor.yaml"]
    volumes:
      - hhub-conf:/conf:ro
      - ./descriptor.yaml:/descriptor.yaml:ro
{{- range .Keys }}
      - {{ . }}:/keys/{{ . }}
{{- end }}
    networks: [hhub]
  runtime-image:
    image: ` + runtimeImage + `
    pull_policy: never
    entrypoint: ["/bin/sh", "-ec"]
    command: ["test -x /svc"]
    network_mode: none
    read_only: true
    restart: "no"
{{- range .Services }}
  {{ .Name }}:
    image: hhub-{{ .Name }}:${HHUB_IMAGE_TAG:-local}
    container_name: ${HHUB_CONTAINER_PREFIX:-}{{ .Name }}
    restart: unless-stopped
    mem_limit: {{ .Mem }}
    cpus: {{ .CPU }}
    pids_limit: {{ .Pids }}
{{- if eq .Name "ingress-gateway" }}
    ports: ["127.0.0.1:${HHUB_FORM_BIND_PORT:-0}:9000"]
{{- end }}
    environment:
{{- range .Env }}
      {{ .K }}: {{ .V }}
{{- end }}
{{- if .Mounts }}
    volumes:
{{- range .Mounts }}
      - {{ . }}
{{- end }}
{{- end }}
    depends_on:
      postgres: {condition: service_healthy}
      keydist: {condition: service_completed_successfully}
{{- if eq .Name "spawn-controller" }}
      runtime-image: {condition: service_completed_successfully}
{{- end }}
    networks:
{{- range .Networks }}
      {{ .Name }}:
{{- if .Aliases }}
        aliases: [{{ .Aliases }}]
{{- end }}
{{- end }}
{{- end }}
{{- range .Infrastructure }}
  {{ .Name }}:
    image: {{ .Image }}
    restart: unless-stopped
    profiles: [{{ .Profile }}]
    mem_limit: {{ .Mem }}
    cpus: {{ .CPU }}
    pids_limit: {{ .Pids }}
{{- if .Privileged }}
    privileged: true
{{- end }}
{{- if .Command }}
    command:
{{- range .Command }}
      - {{ quote . }}
{{- end }}
{{- end }}
{{- if .Healthcheck }}
    healthcheck:
      test: ["CMD-SHELL", {{ quote .Healthcheck }}]
      interval: 1s
      timeout: 2s
      retries: 30
{{- end }}
{{- if .Mounts }}
    volumes:
{{- range .Mounts }}
      - {{ . }}
{{- end }}
{{- end }}
    networks:
{{- range .Networks }}
      - {{ . }}
{{- end }}
{{- end }}
volumes:
  # hhub-conf is shared with install-time hubctl runs outside compose;
  # pin the name so the project prefix does not split it in two.
  hhub-conf:
    name: ${HHUB_PROJECT:-hhub}-conf
{{- range .Volumes }}
  {{ .Name }}:
{{- if eq .Name "hhub-space-worker-sockets" }}
    name: hhub_${HHUB_PROJECT:-hhub}-space-worker-sockets
{{- end }}
{{- end }}
networks:
  hhub:
    name: ${HHUB_PROJECT:-hhub}
    internal: true
  # hhub-space is the space zone: runtimes join only this net.
  hhub-space:
    name: ${HHUB_PROJECT:-hhub}-space
    internal: true
  # hhub-connectors is the leased connector plane: the proxy is its only service.
  hhub-connectors:
    name: ${HHUB_PROJECT:-hhub}-connectors
    internal: true
  # hhub-egress is the only net with outbound.
  hhub-egress:
    name: ${HHUB_PROJECT:-hhub}-egress
`))

// Compose renders deploy/compose.yaml: postgres, the key materializer
// and every service marked deploy:true. Space-zone runtimes are
// spawned dynamically and never appear here.
func (f *File) Compose() ([]byte, error) {
	v, err := f.composeView()
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := composeTpl.Execute(&b, v); err != nil {
		return nil, fmt.Errorf("compose render: %w", err)
	}
	return b.Bytes(), nil
}

func (f *File) composeView() (composeView, error) {
	v := composeView{Postgres: f.Postgres}
	endpointTable := f.Endpoints().String()
	v.Volumes = append(v.Volumes, f.Volumes...)
	targets := f.spaceTargets()
	for _, s := range f.Services {
		if !s.Deploy {
			continue
		}
		sv, err := s.view(targets[s.Name], endpointTable, f)
		if err != nil {
			return v, err
		}
		v.Services = append(v.Services, sv)
	}
	for _, infra := range f.Infrastructure {
		v.Infrastructure = append(v.Infrastructure, infra.view())
	}
	for _, vol := range f.Volumes {
		if len(vol.Name) > len(keysPref) && vol.Name[:len(keysPref)] == keysPref {
			v.Keys = append(v.Keys, vol.Name)
		}
	}
	return v, nil
}

func (s Service) view(spaceTarget bool, endpointTable string, f *File) (svcView, error) {
	v := svcView{Name: s.Name, Mem: s.Mem, CPU: s.CPU, Pids: s.Pids}
	for _, e := range s.Env {
		if e == "HHUB_SUB" {
			v.Env = append(v.Env, envKV{K: e, V: s.Name})
			continue
		}
		val, err := s.envValue(e, endpointTable, f)
		if err != nil {
			return v, err
		}
		v.Env = append(v.Env, envKV{K: e, V: val})
	}
	v.Mounts = s.mounts()
	v.Networks = s.networks(spaceTarget)
	return v, nil
}

func (i Infra) view() infraView {
	v := infraView{
		Name: i.Name, Profile: i.Profile, Image: i.Image,
		Mem: i.Mem, CPU: i.CPU, Pids: i.Pids, Privileged: i.Privileged,
		Command: i.Command, Healthcheck: i.Healthcheck, Networks: i.Networks,
	}
	for _, m := range i.Volumes {
		mount := m.Name + ":" + m.Path + ":ro"
		if m.RW {
			mount = m.Name + ":" + m.Path
		}
		v.Mounts = append(v.Mounts, mount)
	}
	return v
}

// spaceTargets names the services a space-zone edge may reach: they
// join the space network so a runtime can call them.
func (f *File) spaceTargets() map[string]bool {
	out := map[string]bool{}
	spaceServices := map[string]bool{}
	for _, s := range f.Services {
		if s.Zone == "space" {
			spaceServices[s.Name] = true
		}
	}
	for _, s := range f.Services {
		for _, e := range s.Edges {
			if spaceServices[s.Name] {
				out[e.To] = true
			}
			if spaceServices[e.To] {
				out[s.Name] = true
			}
		}
	}
	return out
}

// networks is the service's compose network attachment: the control
// net always, the space net when a runtime edge names the service, and
// the egress net for outward-facing zones. A renamed endpoint host is
// attached as an alias while the service keeps its stable name.
func (s Service) networks(spaceTarget bool) []networkView {
	names := []string{"hhub"}
	if spaceTarget {
		names = append(names, "hhub-space")
	}
	if s.Zone == "egress" || s.Zone == "edge" {
		names = append(names, "hhub-egress")
	}
	var alias string
	if u, err := url.Parse(s.Endpoint); err == nil && u.Hostname() != s.Name {
		alias = u.Hostname()
	}
	out := make([]networkView, 0, len(names))
	for _, name := range names {
		out = append(out, networkView{Name: name, Aliases: alias})
	}
	if s.Name == "egress-gateway" {
		out[0].Aliases = strings.TrimPrefix(alias+", egress-control", ", ")
		out = append(out, networkView{Name: "hhub-connectors"})
	}
	return out
}

func (s Service) mounts() []string {
	var mounts []string
	for _, m := range s.Volumes {
		mount := m.Name + ":" + m.Path + ":ro"
		if m.RW {
			mount = m.Name + ":" + m.Path
		}
		mounts = append(mounts, mount)
	}
	if s.Name == "spawn-controller" {
		mounts = append(mounts, "/var/run/docker.sock:/var/run/docker.sock",
			"hhub-space-worker-sockets:/run/hhub-worker-slots:ro",
			"/sys/fs/cgroup/docker:/run/hhub-cgroup/docker")
	}
	if s.Name == "identity-hub" || s.Name == "credential-broker" {
		mounts = append(mounts, "${HHUB_DATA_DIR:-./../../h-hub-data}/secrets:/run/hhub-secrets")
	}
	return mounts
}

// envFixed is the closed set of compose values independent of the
// service identity. A name outside it (and the per-service cases
// below) fails generation.
var envFixed = map[string]string{
	"HHUB_EGRESS_PRIVATE_MCP":     "${HHUB_EGRESS_PRIVATE_MCP:-}",
	"HHUB_EGRESS_LOCAL_MCP":       "${HHUB_EGRESS_LOCAL_MCP:-}",
	"HHUB_EGRESS_PRIVATE_SSH":     "${HHUB_EGRESS_PRIVATE_SSH:-}",
	"HHUB_EGRESS_PRIVATE_CONNECT": "${HHUB_EGRESS_PRIVATE_CONNECT:-}",
	"HHUB_FORM_ORIGIN":            "${HHUB_FORM_ORIGIN:-}",
	"HHUB_KEYS":                   keysPath,
	"HHUB_KEK_PATH":               "/run/hhub-secrets/seal-kek",
	"HHUB_CONFIG":                 keysPath + "/config.json",
	"HHUB_WORKER_POLICY":          keysPath + "/worker-policy.json",
	"HHUB_RUNTIME_IMAGE":          runtimeImage,
	"HHUB_DOCKER_SOCK":            "/var/run/docker.sock",
	"HHUB_DB_PATH":                "/data/broker.db",
	"HHUB_NETWORK":                "${HHUB_PROJECT:-hhub}-space",
}

// envValue resolves each declared variable to its compose value.
func (s Service) envValue(e, endpointTable string, f *File) (string, error) {
	if e == "HHUB_ENDPOINTS" {
		return endpointTable, nil
	}
	if e == "HHUB_CATALOG_SOURCES" {
		return providerEnv(f.CatalogSources.Encode())
	}
	if e == "HHUB_EGRESS_WEB_SEARCH" {
		return providerEnv(f.WebSearch.Encode())
	}
	if e == "HHUB_STORAGE" {
		value, err := f.Storage()
		return composeStorage(value), err
	}
	if e == "HHUB_WORKSPACE_DIR" {
		mount, err := f.storageMount("tool-hub", "hhub-workspace")
		return mount.Path, err
	}
	if e == "HHUB_SKILL_PROJECTIONS_DIR" {
		mount, err := f.storageMount("tool-hub", "hhub-skill-projections")
		return mount.Path, err
	}
	if e == "HHUB_MEMORY_VAULT" {
		mount, err := f.storageMount("memory-hub", "memory-vault")
		return mount.Path, err
	}
	if e == "HHUB_SKILL_PROJECTIONS" {
		value, err := f.SkillProjections()
		return composeStorage(value), err
	}
	if e == "HHUB_DSN" {
		db := strings.ReplaceAll(s.Name, "-", "_")
		return "postgres://" + db + "@postgres:5432/" + db + "?sslmode=disable", nil
	}
	if e == "HHUB_DB_KEY" {
		return "/run/hhub-secrets/" + strings.ReplaceAll(s.Name, "-", "_") + "-db-key", nil
	}
	if v, ok := envFixed[e]; ok {
		return v, nil
	}
	return "", fmt.Errorf("descriptor: %s: no compose value for env %q", s.Name, e)
}

func providerEnv(raw string, err error) (string, error) {
	if err != nil {
		return "", fmt.Errorf("descriptor provider data: %w", err)
	}
	return strconv.Quote(raw), nil
}

func composeStorage(value string) string {
	return strings.ReplaceAll(value, composeProject+"_", "${HHUB_PROJECT:-hhub}_")
}

// Storage returns the render and workspace volume/path pairs in that order.
func (f *File) Storage() (string, error) {
	render, err := f.storageMount("spawn-controller", "hhub-render")
	if err != nil {
		return "", err
	}
	workspace, err := f.storageMount("tool-hub", "hhub-workspace")
	if err != nil {
		return "", err
	}
	return storagePair(render) + " " + storagePair(workspace), nil
}

// SkillProjections returns the volume/path pair for generated skill files.
func (f *File) SkillProjections() (string, error) {
	return f.singleStoragePair("tool-hub", "hhub-skill-projections")
}

// MemoryVault returns the volume/path pair for published memory files.
func (f *File) MemoryVault() (string, error) {
	return f.singleStoragePair("memory-hub", "memory-vault")
}

func (f *File) singleStoragePair(service, volume string) (string, error) {
	mount, err := f.storageMount(service, volume)
	if err != nil {
		return "", err
	}
	return storagePair(mount), nil
}

func (f *File) storageMount(service, volume string) (Mount, error) {
	for _, s := range f.Services {
		if s.Name == service {
			m := s.volumeMount(volume)
			if m.Path != "" && m.RW {
				return m, nil
			}
			break
		}
	}
	return Mount{}, fmt.Errorf("descriptor: %s: writable %s mount required", service, volume)
}

func storagePair(m Mount) string {
	return composeProject + "_" + m.Name + ":" + m.Path
}
