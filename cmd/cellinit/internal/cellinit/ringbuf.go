package cellinit

import "sync"

// ringbuf keeps the last capacity bytes of a session's output with a
// monotonic write cursor: readers resume from a byte position and
// learn how much was overwritten while they were away.
type ringbuf struct {
	mu    sync.Mutex
	buf   []byte // always contiguous: the last written bytes
	total uint64 // bytes ever written
	spill *spillWriter
}

func newRingbuf(capacity int, spill *spillWriter) *ringbuf {
	return &ringbuf{buf: make([]byte, 0, capacity), spill: spill}
}

func (r *ringbuf) Write(p []byte) (int, error) {
	r.append(p)
	return len(p), nil
}

func (r *ringbuf) append(p []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.spill != nil {
		r.spill.Write(p)
	}
	keep := p
	if len(keep) > cap(r.buf) {
		keep = keep[len(keep)-cap(r.buf):]
	}
	if overflow := len(r.buf) + len(keep) - cap(r.buf); overflow > 0 {
		copy(r.buf, r.buf[overflow:])
		r.buf = r.buf[:len(r.buf)-overflow]
	}
	r.buf = append(r.buf, keep...)
	r.total += uint64(len(p))
}

func (r *ringbuf) held() uint64 {
	return uint64(len(r.buf))
}

// ringView is one consistent read of the buffer.
type ringView struct {
	data    []byte
	cursor  uint64
	dropped uint64
	missed  bool
}

// readSince copies bytes written after the cursor. missed reports that
// the requested position was overwritten; dropped counts the lost bytes.
func (r *ringbuf) readSince(since uint64, maxBytes int) ringView {
	r.mu.Lock()
	defer r.mu.Unlock()
	oldest := r.total - r.held()
	missed := since < oldest
	if missed {
		since = oldest
	}
	if since > r.total {
		since = r.total
	}
	avail := r.total - since
	if maxBytes > 0 && avail > uint64(maxBytes) {
		avail = uint64(maxBytes)
	}
	start := int(since - oldest)
	out := make([]byte, avail)
	copy(out, r.buf[start:start+int(avail)])
	return ringView{data: out, cursor: since + avail, dropped: oldest, missed: missed}
}

func (r *ringbuf) snapshot(maxBytes int) ([]byte, uint64, uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	oldest := r.total - r.held()
	since := oldest
	if maxBytes > 0 && r.total-since > uint64(maxBytes) {
		since = r.total - uint64(maxBytes)
	}
	start := int(since - oldest)
	out := make([]byte, r.total-since)
	copy(out, r.buf[start:])
	return out, r.total, oldest
}
