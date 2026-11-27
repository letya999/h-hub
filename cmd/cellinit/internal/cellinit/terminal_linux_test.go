//go:build linux

package cellinit

import (
	"testing"
)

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
