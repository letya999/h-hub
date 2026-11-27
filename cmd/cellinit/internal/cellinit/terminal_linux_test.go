//go:build linux

package cellinit

import (
	"os/exec"
	"testing"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

func TestExitedCommandHasCompleteOutput(t *testing.T) {
	t.Parallel()
	s := &session{
		cmd:  exec.CommandContext(t.Context(), "/bin/sh", "-c", "printf one; printf two >&2; printf three"),
		ring: newRingbuf(64, nil),
	}
	if err := wireSessionIO(s, wv1.ExecReq{}); err != nil {
		t.Fatal(err)
	}
	if err := s.cmd.Run(); err != nil {
		t.Fatal(err)
	}
	out, cursor, _ := s.ring.snapshot(64)
	if string(out) != "onetwothree" || cursor != uint64(len("onetwothree")) {
		t.Fatalf("completed output = %q at cursor %d", out, cursor)
	}
}

// TestRingCursorResume pins the cursor contract: bytes written to the ring
// are readable exactly once per monotonic cursor, and a slow reader learns
// about dropped bytes instead of silently skipping output.
func TestRingCursorResume(t *testing.T) {
	t.Parallel()
	r := newRingbuf(16, nil)
	if _, err := r.Write([]byte("hello ")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Write([]byte("world")); err != nil {
		t.Fatal(err)
	}
	view := r.readSince(0, 1<<20)
	if string(view.data) != "hello world" || view.cursor != 11 {
		t.Fatalf("out = %q cursor = %d", view.data, view.cursor)
	}
	view = r.readSince(view.cursor, 1<<20)
	if len(view.data) != 0 || view.cursor != 11 {
		t.Fatalf("resume out = %q cursor = %d", view.data, view.cursor)
	}
	if _, err := r.Write([]byte("0123456789ABCDEF0123456789abcdef0123456789")); err != nil { // overflows the 16-byte ring
		t.Fatal(err)
	}
	view = r.readSince(11, 1<<20)
	if !view.missed || view.dropped == 0 {
		t.Fatalf("overflow must report missed bytes: %+v", view)
	}
}
