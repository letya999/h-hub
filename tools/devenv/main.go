// Command devenv checks the Docker disk budget of the dev machine
// (v0 pain: unbounded build cache eating the WSL disk). It is a dev
// tool, not a product component and not a second check system.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const (
	buildCacheLimit = 10 << 30
	goCacheLimitKiB = (20 << 30) / 1024
	localBuildLabel = "org.hhub.local-build=1"
)

type row struct {
	Type        string `json:"Type"`
	Total       string `json:"TotalCount"`
	Size        string `json:"Size"`
	Reclaimable string `json:"Reclaimable"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "devenv:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch strings.Join(args, " ") {
	case "prune-images":
		return pruneImages()
	case "go-cache":
		return checkGoCache()
	case "":
		return reportDisk()
	default:
		return fmt.Errorf("unknown arguments %q", args)
	}
}

func reportDisk() error {
	out, err := exec.Command("docker", "system", "df", "--format", "{{json .}}").Output()
	if err != nil {
		return fmt.Errorf("docker system df: %w", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		var r row
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return fmt.Errorf("read docker usage: %w", err)
		}
		if _, err := fmt.Fprintf(os.Stdout, "%-12s %-6s %s\n", r.Type, r.Total, r.Size); err != nil {
			return fmt.Errorf("write Docker usage report: %w", err)
		}
		if r.Type == "Build Cache" && parseSize(r.Reclaimable) > buildCacheLimit {
			return fmt.Errorf("unused build cache %s exceeds 10 GiB", r.Reclaimable)
		}
	}
	return checkGoCache()
}

func checkGoCache() error {
	out, err := exec.Command("du", "-sk", "/root/.cache", "/go").Output()
	if err != nil {
		return fmt.Errorf("measure shared Go caches: %w", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		size, path, _ := strings.Cut(line, "\t")
		kib, err := strconv.ParseInt(strings.TrimSpace(size), 10, 64)
		if err != nil {
			return fmt.Errorf("read cache size: %w", err)
		}
		if kib > goCacheLimitKiB {
			return fmt.Errorf("shared cache %s exceeds 20 GiB", path)
		}
	}
	return nil
}

func pruneImages() error {
	out, err := exec.Command("docker", "image", "ls", "-q", "--no-trunc",
		"--filter", "dangling=true", "--filter", "label="+localBuildLabel).Output()
	if err != nil {
		return fmt.Errorf("list superseded local images: %w", err)
	}
	for _, id := range strings.Fields(string(out)) {
		if err := removeUnusedImage(id); err != nil {
			return err
		}
	}
	return nil
}

func removeUnusedImage(id string) error {
	out, err := exec.Command("docker", "ps", "-aq", "--filter", "ancestor="+id).Output()
	if err != nil {
		return fmt.Errorf("look up image consumers: %w", err)
	}
	if len(out) != 0 {
		return nil
	}
	if out, err := exec.Command("docker", "image", "rm", "--no-prune", id).CombinedOutput(); err != nil {
		return fmt.Errorf("remove local image %s: %w: %s", id, err, strings.TrimSpace(string(out)))
	}
	return nil
}

var units = []struct {
	suffix string
	mult   float64
}{
	{"TB", 1e12}, {"GB", 1e9}, {"MB", 1e6}, {"kB", 1e3}, {"B", 1},
}

func parseSize(s string) float64 {
	s = strings.TrimSpace(s)
	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			f, err := strconv.ParseFloat(strings.TrimSuffix(s, u.suffix), 64)
			if err != nil {
				return 0
			}
			return f * u.mult
		}
	}
	return 0
}
