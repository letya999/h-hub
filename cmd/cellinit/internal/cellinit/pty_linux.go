//go:build linux

package cellinit

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// openPTY allocates a kernel pseudo-terminal pair without any external
// dependency: unlock the slave through the multiplexer and resolve it
// by number. winsize is applied to the slave before handout.
func openPTY(cols, rows int) (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open pty multiplexer: %w", err)
	}
	defer func() {
		if err != nil {
			master.Close() //nolint:errcheck // best-effort close
		}
	}()
	var unlock int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), ioctlTIOCSPTLCK,
		uintptr(unsafe.Pointer(&unlock))); errno != 0 {
		return nil, nil, fmt.Errorf("unlock pty slave: %w", errno)
	}
	var number uint32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), ioctlTIOCGPTN,
		uintptr(unsafe.Pointer(&number))); errno != 0 {
		return nil, nil, fmt.Errorf("resolve pty number: %w", errno)
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open pty slave: %w", err)
	}
	if err = setWinSize(slave, cols, rows); err != nil {
		slave.Close() //nolint:errcheck // best-effort close
		return nil, nil, err
	}
	return master, slave, nil
}

const (
	ioctlTIOCSPTLCK = 0x40045431
	ioctlTIOCGPTN   = 0x80045430
	ioctlTIOCSWINSZ = 0x5414
)

type winSize struct {
	rows, cols, xpixels, ypixels uint16
}

func setWinSize(terminal *os.File, cols, rows int) error {
	if cols == 0 {
		cols = 120
	}
	if rows == 0 {
		rows = 32
	}
	size := winSize{rows: uint16(rows), cols: uint16(cols)}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, terminal.Fd(), ioctlTIOCSWINSZ,
		uintptr(unsafe.Pointer(&size))); errno != 0 {
		return fmt.Errorf("size pty: %w", errno)
	}
	return nil
}
