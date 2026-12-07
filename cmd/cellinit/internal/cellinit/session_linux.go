//go:build linux

package cellinit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

const (
	maxSessions  = 32
	keptFinished = 8
	ringCapacity = 1 << 20
	sessionGrace = 500 * time.Millisecond
	workspace    = "/workspace"
)

// session is one managed process tree: a one-shot command still inside
// its yield window or a long-lived interactive shell.
type session struct {
	id       string
	cmd      *exec.Cmd
	pgid     int
	pty      bool
	master   *os.File
	stdin    io.WriteCloser
	ring     *ringbuf
	spill    *spillWriter
	done     chan struct{}
	mu       sync.Mutex
	running  bool
	exitCode int
	command  string
	started  time.Time
	closers  []io.Closer
}

func newSessionID() string {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		panic(err)
	}
	return "s-" + hex.EncodeToString(raw)
}

// sessions is the worker's registry of live and finished sessions.
type sessions struct {
	mu   sync.Mutex
	byID map[string]*session
}

func newSessions() *sessions {
	return &sessions{byID: make(map[string]*session)}
}

func (s *sessions) get(id string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byID[id]
}

func (s *sessions) list() []wv1.SessionView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]wv1.SessionView, 0, len(s.byID))
	for _, sess := range s.byID {
		out = append(out, sess.view())
	}
	return out
}

func (sess *session) view() wv1.SessionView {
	sess.mu.Lock()
	running := sess.running
	code := sess.exitCode
	sess.mu.Unlock()
	_, cursor, dropped := sess.ring.snapshot(0)
	active := running && (!sess.pty || processGroupSize(sess.pgid) > 1)
	return wv1.SessionView{ID: sess.id, Running: running, Active: active, ExitCode: code,
		Pty: sess.pty, Cursor: cursor, Dropped: dropped, StartedAt: sess.started.Unix(), Command: sess.command}
}

// processGroupSize counts live processes in one session group. An idle
// PTY shell is alone in its group; a foreground or background command
// adds a live child and therefore proves activity without a client read.
func processGroupSize(pgid int) int {
	if pgid <= 0 {
		return 0
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if processInGroup(entry, pgid) {
			count++
		}
	}
	return count
}

func processInGroup(entry os.DirEntry, pgid int) bool {
	if !entry.IsDir() {
		return false
	}
	if _, err := strconv.Atoi(entry.Name()); err != nil {
		return false
	}
	group, zombie, ok := procStatGroup(entry.Name())
	return ok && !zombie && group == pgid
}

func procStatGroup(pid string) (int, bool, bool) {
	raw, err := os.ReadFile("/proc/" + pid + "/stat")
	if err != nil {
		return 0, false, false
	}
	end := strings.LastIndexByte(string(raw), ')')
	if end < 0 || end+2 >= len(raw) {
		return 0, false, false
	}
	fields := strings.Fields(string(raw[end+2:]))
	if len(fields) < 3 {
		return 0, false, false
	}
	group, err := strconv.Atoi(fields[2])
	return group, fields[0] == "Z", err == nil
}

func (s *sessions) register(sess *session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	running := 0
	for _, other := range s.byID {
		if other.isRunning() {
			running++
		}
	}
	if running >= maxSessions {
		return errors.New("worker session capacity")
	}
	s.byID[sess.id] = sess
	s.evictLocked()
	return nil
}

// evictLocked drops the oldest finished sessions past the retention cap.
func (s *sessions) evictLocked() {
	finished := []*session{}
	for _, sess := range s.byID {
		if !sess.isRunning() {
			finished = append(finished, sess)
		}
	}
	for len(finished) > keptFinished {
		oldest := finished[0]
		for _, cand := range finished {
			if cand.started.Before(oldest.started) {
				oldest = cand
			}
		}
		delete(s.byID, oldest.id)
		oldest.spillClose()
		finished = removeSession(finished, oldest)
	}
}

func removeSession(list []*session, target *session) []*session {
	out := list[:0]
	for _, sess := range list {
		if sess != target {
			out = append(out, sess)
		}
	}
	return out
}

func (s *session) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *session) spillClose() {
	if s.spill != nil {
		if err := s.spill.close(); err != nil {
			log.Print("close worker output spill failed")
		}
	}
}

// spawnSession builds the hardened child through the shim in its own
// process group, wires pipes or a PTY and pumps output into the ring.
func spawnSession(ctx context.Context, req wv1.ExecReq, dir string, env []string) (*session, error) {
	argv := req.ShellArgv()
	cmd := hardenedCommand(context.WithoutCancel(ctx), argv, 0)
	cmd.Dir = dir
	cmd.Env = env
	sess := &session{id: newSessionID(), cmd: cmd, ring: newRingbuf(ringCapacity, nil),
		done: make(chan struct{}), running: true, started: time.Now(), pty: req.Pty,
		command: strings.Join(argv, " "), exitCode: -1}
	sess.spill = newSpillWriter(sess.id)
	if sess.spill != nil {
		sess.ring.spill = sess.spill
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := wireSessionIO(sess, req); err != nil {
		return nil, err
	}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("kill session group: %w", err)
		}
		return nil
	}
	cmd.WaitDelay = 3 * sessionGrace
	if err := cmd.Start(); err != nil {
		sess.closeIO()
		return nil, fmt.Errorf("start hardened command: %w", err)
	}
	sess.pgid = cmd.Process.Pid
	go sess.reap()
	if req.TimeoutMS > 0 {
		time.AfterFunc(time.Duration(req.TimeoutMS)*time.Millisecond, func() {
			if sess.isRunning() {
				sess.mu.Lock()
				sess.exitCode = -1
				sess.mu.Unlock()
				reportWorkerHandleError("stop timed-out worker session", killSessionGroup(sess, syscall.SIGKILL))
			}
		})
	}
	return sess, nil
}

func wireSessionIO(sess *session, req wv1.ExecReq) error {
	if req.Pty {
		master, slave, err := openPTY(req.Cols, req.Rows)
		if err != nil {
			return err
		}
		sess.master = master
		sess.cmd.Stdin = slave
		sess.cmd.Stdout = slave
		sess.cmd.Stderr = slave
		sess.cmd.SysProcAttr.Setctty = true
		sess.closers = append(sess.closers, slave)
		go pumpIO(sess, master)
		return nil
	}
	stdin, err := sess.cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("wire command stdin: %w", err)
	}
	sess.stdin = stdin
	// Wait drains command-owned output before the session exposes its final cursor.
	sess.cmd.Stdout, sess.cmd.Stderr = sess.ring, sess.ring
	if req.Stdin != "" {
		go func() {
			if _, err := io.WriteString(stdin, req.Stdin); err != nil && !errors.Is(err, os.ErrClosed) {
				log.Print("write worker stdin failed")
			}
			closeWorkerHandle(stdin)
		}()
	}
	return nil
}

func pumpIO(sess *session, src io.Reader) {
	buf := make([]byte, 8192)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			sess.ring.append(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

func (s *session) reap() {
	err := s.cmd.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	if err == nil && s.cmd.ProcessState != nil {
		s.exitCode = s.cmd.ProcessState.ExitCode()
	} else if s.cmd.ProcessState != nil {
		s.exitCode = s.cmd.ProcessState.ExitCode()
	}
	s.closeIO()
	close(s.done)
}

func (s *session) closeIO() {
	for _, c := range s.closers {
		closeWorkerHandle(c)
	}
	if s.master != nil {
		closeWorkerHandle(s.master)
	}
}

func closeWorkerHandle(c io.Closer) {
	reportWorkerHandleError("close worker handle", c.Close())
}

func reportWorkerHandleError(operation string, err error) {
	if err != nil && !errors.Is(err, os.ErrClosed) {
		log.Print(operation + " failed")
	}
}

func killSessionGroup(sess *session, sig syscall.Signal) error {
	pgid := sess.pgid
	if pgid <= 0 {
		return errors.New("session has no process group")
	}
	if err := syscall.Kill(-pgid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("signal session group: %w", err)
	}
	return nil
}

// input writes bytes into a live session through the pty master or pipe.
func (s *session) input(data []byte) error {
	if !s.isRunning() {
		return errors.New("session is finished")
	}
	if s.pty {
		if s.master == nil {
			return errors.New("session pty is gone")
		}
		if _, err := s.master.Write(data); err != nil {
			return fmt.Errorf("write session pty: %w", err)
		}
		return nil
	}
	if s.stdin == nil {
		return errors.New("session stdin is closed")
	}
	if _, err := s.stdin.Write(data); err != nil {
		return fmt.Errorf("write session stdin: %w", err)
	}
	return nil
}

// ReapZombies is the PID 1 duty loop: orphans of dead session leaders
// are reaped worker-wide so the process table never fills with zombies.
func ReapZombies(ctx context.Context) {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		for {
			pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
			if pid <= 0 || err != nil {
				break
			}
		}
	}
}
