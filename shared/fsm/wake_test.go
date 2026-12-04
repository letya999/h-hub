package fsm

import (
	"context"
	"testing"
	"time"
)

func TestWakeKeepsAnIdleWorkerAsleep(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wake Wake
	passes, resume := make(chan struct{}), make(chan struct{})
	first := true
	go wake.Run(ctx, time.Now, func(ctx context.Context) (time.Time, error) {
		select {
		case passes <- struct{}{}:
		case <-ctx.Done():
			return time.Time{}, ctx.Err()
		}
		if first {
			first = false
			select {
			case <-resume:
			case <-ctx.Done():
			}
		}
		return time.Time{}, nil
	}, func(err error) { t.Error(err) })
	awaitWakePass(t, passes)
	wake.Signal()
	close(resume)
	awaitWakePass(t, passes)
	select {
	case <-passes:
		t.Fatal("worker queried its schedule with no work or deadline")
	case <-time.After(300 * time.Millisecond):
	}
	wake.Signal()
	awaitWakePass(t, passes)
}

func awaitWakePass(t *testing.T, passes <-chan struct{}) {
	t.Helper()
	select {
	case <-passes:
	case <-time.After(time.Second):
		t.Fatal("worker missed a signal")
	}
}
