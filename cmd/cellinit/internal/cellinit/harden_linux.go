//go:build linux

package cellinit

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"strings"
	"syscall"
	"unsafe"
)

// hardeningPolicy is the workspace layout rendered by spawn-controller.
type hardeningPolicy struct {
	RO []string `json:"ro"`
	RW []string `json:"rw"`
}

const (
	oPath             = 0o10000000
	policyPath        = "/run/hhub/hardening.json"
	sysCreateRuleset  = 444
	sysAddRule        = 445
	sysRestrictSelf   = 446
	rulePathBeneath   = 1
	landlockABIMin    = 1
	accessFSRO        = 1<<0 | 1<<2 | 1<<3 // execute, read_file, read_dir
	accessFSReadFile  = 1 << 2
	accessFSWriteFile = 1 << 1
	maxLandlockRights = 0x7fff // abi1 bits 0-12, refer 13, truncate 14
)

var systemRO = []string{"/usr", "/lib", "/lib64", "/bin", "/sbin", "/etc", "/opt", "/proc", "/workspace"}

// LoadHardening reads the staged workspace policy; a missing or invalid
// policy is a refusal, never a quiet pass.
func LoadHardening() (hardeningPolicy, error) {
	raw, err := os.ReadFile(policyPath)
	if err != nil {
		return hardeningPolicy{}, fmt.Errorf("read hardening policy: %w", err)
	}
	var p hardeningPolicy
	if err := json.Unmarshal(raw, &p); err != nil || len(p.RW) == 0 {
		return hardeningPolicy{}, errors.New("invalid hardening policy")
	}
	for _, dir := range append(append([]string{}, p.RO...), p.RW...) {
		if !path.IsAbs(dir) || path.Clean(dir) != dir || strings.ContainsRune(dir, 0) {
			return hardeningPolicy{}, errors.New("invalid hardening path")
		}
	}
	return p, nil
}

// StageHardening installs the policy atomically over the exec channel.
func StageHardening(raw []byte) error {
	var p hardeningPolicy
	if err := json.Unmarshal(raw, &p); err != nil || len(raw) > 32<<10 {
		return errors.New("invalid hardening policy")
	}
	pending := policyPath + ".pending"
	if err := os.WriteFile(pending, raw, 0o600); err != nil {
		return fmt.Errorf("stage hardening policy: %w", err)
	}
	if err := os.Rename(pending, policyPath); err != nil {
		return fmt.Errorf("install hardening policy: %w", err)
	}
	return nil
}

// landlockABI reports the kernel ABI level; 0 means unavailable.
func landlockABI() int {
	r1, _, errno := syscall.Syscall(sysCreateRuleset, 0, 0, 1)
	if errno != 0 {
		return 0
	}
	return int(r1)
}

// HardeningAvailable proves the kernel primitive before serving exec calls.
func HardeningAvailable() bool {
	return landlockABI() >= landlockABIMin
}

type llRulesetAttr struct{ handledAccessFS uint64 }
type llPathBeneath struct {
	allowedAccess uint64
	parentFD      int32
	pad           int32
}

func landlockRights() (ro, rw uint64) {
	rw = maxLandlockRights
	return accessFSRO, rw
}

// applyLandlock restricts the calling process to the policy paths.
// Every failure is fatal to the caller: there is no degraded mode.
func applyLandlock(p hardeningPolicy) error {
	if abi := landlockABI(); abi < landlockABIMin {
		return errors.New("kernel landlock is unavailable")
	}
	ro, rw := landlockRights()
	attr := llRulesetAttr{handledAccessFS: rw}
	fd, _, errno := syscall.Syscall(sysCreateRuleset, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("landlock ruleset: %w", errno)
	}
	defer syscall.Close(int(fd)) //nolint:errcheck // best-effort close
	if err := landlockAllow(int(fd), rw, append(append([]string{}, p.RW...), "/tmp", "/cache")...); err != nil {
		return err
	}
	if err := landlockAllow(int(fd), ro, append(systemRO, p.RO...)...); err != nil {
		return err
	}
	// File rules accept only file-applicable rights; directory bits are EINVAL.
	if err := landlockAllow(int(fd), accessFSReadFile|accessFSWriteFile, "/dev/null"); err != nil {
		return err
	}
	if err := landlockAllow(int(fd), accessFSReadFile, "/dev/urandom", "/dev/zero"); err != nil {
		return err
	}
	if _, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, 38, 1, 0, 0, 0, 0); errno != 0 { // prSetNoNewPrivs
		return fmt.Errorf("landlock no-new-privs: %w", errno)
	}
	if _, _, errno := syscall.Syscall(sysRestrictSelf, fd, 0, 0); errno != 0 {
		return fmt.Errorf("landlock restrict: %w", errno)
	}
	return nil
}

func landlockAllow(ruleset int, access uint64, dirs ...string) error {
	seen := map[string]bool{}
	for _, dir := range dirs {
		if seen[dir] {
			continue
		}
		seen[dir] = true
		fd, err := syscall.Open(dir, oPath|syscall.O_CLOEXEC, 0)
		if err != nil {
			continue // absent system paths are fine; workspace paths exist by construction
		}
		pb := llPathBeneath{allowedAccess: access, parentFD: int32(fd)}
		_, _, errno := syscall.Syscall6(sysAddRule, uintptr(ruleset), rulePathBeneath, uintptr(unsafe.Pointer(&pb)), 0, 0, 0)
		syscall.Close(fd) //nolint:errcheck // best-effort close
		if errno != 0 {
			return fmt.Errorf("landlock rule %s: %w", dir, errno)
		}
	}
	return nil
}

// Shim is the pre-exec hardening entry: it never returns on success.
func Shim(argv []string) {
	if len(argv) == 0 || argv[0] == "" {
		fmt.Fprintln(os.Stderr, "shim: missing target")
		os.Exit(125)
	}
	policy, err := LoadHardening()
	if err != nil {
		fmt.Fprintln(os.Stderr, "shim:", err)
		os.Exit(125)
	}
	if err := raiseOOMScore(); err != nil {
		fmt.Fprintln(os.Stderr, "shim:", err)
		os.Exit(125)
	}
	if err := applyLandlock(policy); err != nil {
		fmt.Fprintln(os.Stderr, "shim:", err)
		os.Exit(125)
	}
	if err := installSeccomp(); err != nil {
		fmt.Fprintln(os.Stderr, "shim:", err)
		os.Exit(125)
	}
	binary, err := lookShimBinary(argv[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "shim:", err)
		os.Exit(127)
	}
	if err := syscall.Exec(binary, argv, os.Environ()); err != nil {
		fmt.Fprintln(os.Stderr, "shim: exec:", err)
		os.Exit(127)
	}
}

func raiseOOMScore() error {
	if err := os.WriteFile("/proc/self/oom_score_adj", []byte("900"), 0); err != nil {
		return fmt.Errorf("oom score adjustment: %w", err)
	}
	return nil
}

func lookShimBinary(name string) (string, error) {
	if strings.ContainsRune(name, '/') {
		if _, err := os.Stat(name); err != nil {
			return "", fmt.Errorf("target %s: %w", name, err)
		}
		return name, nil
	}
	resolved, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("target %s: %w", name, err)
	}
	return resolved, nil
}
