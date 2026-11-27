package cellinit

import "testing"

func TestRingbufFixedCapAndCursorPaging(t *testing.T) {
	t.Parallel()
	r := newRingbuf(8, nil)
	mustRingWrite(t, r, "abcdefgh")
	mustRingWrite(t, r, "ij")
	if len(r.buf) != 8 || cap(r.buf) != 8 || r.total != 10 {
		t.Fatalf("ring len=%d cap=%d total=%d", len(r.buf), cap(r.buf), r.total)
	}
	view := r.readSince(0, 3)
	requireRingView(t, view, "cde", 5, true)
	view = r.readSince(view.cursor, 3)
	requireRingView(t, view, "fgh", 8, false)
	data, cursor, dropped := r.snapshot(4)
	if string(data) != "ghij" || cursor != 10 || dropped != 2 {
		t.Fatalf("snapshot %q cursor=%d dropped=%d", data, cursor, dropped)
	}
}

func TestRingbufOverflowFromPartialBuffer(t *testing.T) {
	t.Parallel()
	r := newRingbuf(8, nil)
	mustRingWrite(t, r, "abcde")
	mustRingWrite(t, r, "fghi")
	requireRingView(t, r.readSince(1, 8), "bcdefghi", 9, false)
	if len(r.buf) != 8 || cap(r.buf) != 8 {
		t.Fatalf("partial overflow len=%d cap=%d", len(r.buf), cap(r.buf))
	}
}

func mustRingWrite(t *testing.T, r *ringbuf, data string) {
	t.Helper()
	if _, err := r.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
}

func requireRingView(t *testing.T, view ringView, data string, cursor uint64, missed bool) {
	t.Helper()
	if string(view.data) != data || view.cursor != cursor || view.missed != missed {
		t.Fatalf("view %+v, want data=%q cursor=%d missed=%t", view, data, cursor, missed)
	}
}
