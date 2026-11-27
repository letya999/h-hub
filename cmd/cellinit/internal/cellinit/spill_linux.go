//go:build linux

package cellinit

import (
	"errors"
	"fmt"
	"os"
	"path"
	"sync"
)

// spillWriter mirrors session output into a bounded file under tmpfs so
// nothing is lost past the ring capacity. The file never exceeds maxSize;
// past it, writes stop but the dropped counter keeps the loss visible.
type spillWriter struct {
	mu      sync.Mutex
	file    *os.File
	size    int64
	max     int64
	dropped uint64
	path    string
}

const (
	spillDir     = "/tmp/hhub-out"
	spillMaxSize = 10 << 20
)

func newSpillWriter(id string) *spillWriter {
	if err := os.MkdirAll(spillDir, 0o700); err != nil {
		return nil
	}
	file := path.Join(spillDir, id+".log")
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil
	}
	return &spillWriter{file: f, max: spillMaxSize, path: file}
}

func (s *spillWriter) Write(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	room := s.max - s.size
	if room <= 0 {
		s.dropped += uint64(len(p))
		return
	}
	if int64(len(p)) > room {
		s.dropped += uint64(len(p)) - uint64(room)
		p = p[:room]
	}
	n, err := s.file.Write(p)
	s.size += int64(n)
	if err != nil {
		s.dropped += uint64(len(p) - n)
	}
}

// readAt serves ranged reads from the spill file.
func (s *spillWriter) readAt(offset uint64, maxBytes int) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.file.Sync(); err != nil {
		return nil, fmt.Errorf("sync spill: %w", err)
	}
	buf := make([]byte, maxBytes)
	n, err := s.file.ReadAt(buf, int64(offset))
	if n > 0 {
		return buf[:n], nil
	}
	if err != nil && err.Error() == "EOF" {
		return nil, nil
	}
	if err != nil {
		return buf[:n], fmt.Errorf("read spill: %w", err)
	}
	return buf[:n], nil
}

func (s *spillWriter) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	if err != nil {
		return fmt.Errorf("close spill: %w", err)
	}
	return nil
}

func (s *spillWriter) remove() error {
	return errors.Join(s.close(), os.Remove(s.path))
}
