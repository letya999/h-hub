//go:build linux

package cellinit

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

// Hand-built seccomp BPF denylist applied by the shim before execve.
// The filter audits x86_64 only, denies cross-process memory access,
// namespace creation, the mount family and kernel attack surface.
// clone3 reports ENOSYS so libc falls back to flag-filtered clone.

const (
	bpfLd  = 0x00
	bpfW   = 0x00
	bpfAbs = 0x20
	bpfJmp = 0x05
	bpfJeq = 0x10
	bpfJst = 0x40
	bpfK   = 0x00
	bpfRet = 0x06

	retAllow     = 0x7fff0000
	retErrnoBase = 0x00050000
	retKillProc  = 0x80000000

	errnoEPERM  = 1
	errnoENOSYS = 38

	auditX8664 = 0xc000003e

	sysSeccomp          = 317
	seccompSetModeFiltr = 1

	offNr    = 0
	offArch  = 4
	offArg0L = 16
)

// x86_64 syscall numbers.
const (
	nrClone           = 56
	nrPtrace          = 101
	nrPivotRoot       = 155
	nrMount           = 165
	nrUmount2         = 166
	nrInitModule      = 175
	nrDeleteModule    = 176
	nrQuotactl        = 179
	nrUnshare         = 272
	nrPerfEventOpen   = 298
	nrNameToHandleAt  = 303
	nrOpenByHandleAt  = 304
	nrSetns           = 308
	nrProcVmReadv     = 310
	nrProcVmWritev    = 311
	nrKcmp            = 312
	nrFinitModule     = 313
	nrKexecFileLoad   = 320
	nrBpf             = 321
	nrUserfaultfd     = 323
	nrKexecLoad       = 246
	nrKeyctl          = 250
	nrAddKey          = 248
	nrRequestKey      = 249
	nrIoUringSetup    = 425
	nrIoUringEnter    = 426
	nrIoUringRegister = 427
	nrOpenTree        = 428
	nrMoveMount       = 429
	nrFsopen          = 430
	nrFsconfig        = 431
	nrFsmount         = 432
	nrFspick          = 433
	nrClone3          = 435
	nrPidfdGetfd      = 438
	nrMountSetattr    = 442
	nrQuotactlFd      = 443
	nrMemfdSecret     = 447
)

// cloneNewMask covers every namespace-creating clone flag.
const cloneNewMask = 0x00020000 | 0x02000000 | 0x04000000 | 0x08000000 |
	0x10000000 | 0x20000000 | 0x40000000 | 0x00000080

var denyEPERM = []uint32{
	nrPtrace, nrPivotRoot, nrMount, nrUmount2, nrInitModule, nrDeleteModule,
	nrQuotactl, nrUnshare, nrPerfEventOpen, nrNameToHandleAt, nrOpenByHandleAt,
	nrSetns, nrProcVmReadv, nrProcVmWritev, nrKcmp, nrFinitModule, nrKexecFileLoad,
	nrBpf, nrUserfaultfd, nrKexecLoad, nrKeyctl, nrAddKey, nrRequestKey,
	nrIoUringSetup, nrIoUringEnter, nrIoUringRegister, nrOpenTree, nrMoveMount,
	nrFsopen, nrFsconfig, nrFsmount, nrFspick, nrPidfdGetfd, nrMountSetattr,
	nrQuotactlFd, nrMemfdSecret,
}

type bpfBuilder struct{ ins []syscall.SockFilter }

func (b *bpfBuilder) emit(code uint16, jt, jf uint8, k uint32) {
	b.ins = append(b.ins, syscall.SockFilter{Code: code, Jt: jt, Jf: jf, K: k})
}

func (b *bpfBuilder) load(off uint32)            { b.emit(bpfLd|bpfW|bpfAbs, 0, 0, off) }
func (b *bpfBuilder) ret(v uint32)               { b.emit(bpfRet|bpfK, 0, 0, v) }
func (b *bpfBuilder) jeq(k uint32, jt, jf uint8) { b.emit(bpfJmp|bpfJeq|bpfK, jt, jf, k) }
func (b *bpfBuilder) jset(k uint32, jt, jf uint8) {
	b.emit(bpfJmp|bpfJst|bpfK, jt, jf, k)
}

// buildSeccomp lays out the filter with forward-only jumps, as classic
// BPF cannot jump backward: the arch check, then per-number compares,
// then the clone flag filter, with the allow return last.
func buildSeccomp() []syscall.SockFilter {
	var b bpfBuilder
	n := len(denyEPERM)
	idxJumpAllow := 6 + n            // ja to allow
	idxCloneLoad := idxJumpAllow + 1 // load arg0lo
	idxCloneTest := idxCloneLoad + 1 // jset mask
	idxErrno := idxCloneTest + 1     // ret errno EPERM
	idxEnosys := idxErrno + 1        // ret errno ENOSYS
	idxAllow := idxEnosys + 1        // ret allow, always last
	jump := func(from, to int) uint8 {
		d := to - from - 1
		if d < 0 || d > 255 {
			panic("seccomp jump out of range")
		}
		return uint8(d)
	}
	b.load(offArch)                          // 0
	b.jeq(auditX8664, 1, 0)                  // 1: mismatch falls into kill
	b.ret(retKillProc)                       // 2
	b.load(offNr)                            // 3
	b.jeq(nrClone, jump(4, idxCloneLoad), 0) // 4
	b.jeq(nrClone3, jump(5, idxEnosys), 0)   // 5
	for i, nr := range denyEPERM {
		from := 6 + i
		b.jeq(nr, jump(from, idxErrno), 0)
	}
	b.emit(bpfJmp|bpfK, 0, 0, uint32(jump(idxJumpAllow, idxAllow))) // ja allow
	b.load(offArg0L)                                                // idxCloneLoad
	b.jset(cloneNewMask, jump(idxCloneTest, idxErrno), jump(idxCloneTest, idxAllow))
	b.ret(retErrnoBase | errnoEPERM)  // idxErrno
	b.ret(retErrnoBase | errnoENOSYS) // idxEnosys
	b.ret(retAllow)                   // idxAllow
	if len(b.ins) != idxAllow+1 {
		panic("seccomp layout mismatch")
	}
	return b.ins
}

func installSeccomp() error {
	prog := buildSeccomp()
	type fprog struct {
		length uint16
		pad    [6]byte
		filter *syscall.SockFilter
	}
	fp := fprog{length: uint16(len(prog)), filter: &prog[0]}
	if _, _, errno := syscall.RawSyscall(sysSeccomp, seccompSetModeFiltr, 0,
		uintptr(unsafe.Pointer(&fp))); errno != 0 {
		if errors.Is(errno, syscall.EINVAL) || errors.Is(errno, syscall.ENOSYS) {
			return fmt.Errorf("seccomp unavailable: %w", errno)
		}
		return fmt.Errorf("seccomp install: %w", errno)
	}
	return nil
}
