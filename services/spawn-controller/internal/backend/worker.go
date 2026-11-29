package backend

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"syscall"
)

const (
	workerKeyLabel        = "hhub.worker"
	workerGenerationLabel = "hhub.generation"
	workerInstallLabel    = "hhub.installation"
)

// WorkerRef identifies one generation of a worker key within this installation.
type WorkerRef struct {
	Key, Generation string
	Container       string
}

func workerName(installation, key string) string {
	sum := sha256.Sum256([]byte(installation + "|" + key))
	return fmt.Sprintf("hhub-worker-%x", sum[:16])
}

func workerLabels(installation string, ref WorkerRef) map[string]string {
	return map[string]string{
		workerKeyLabel: ref.Key, workerGenerationLabel: ref.Generation, workerInstallLabel: installation,
	}
}

func workerInspect(ctx context.Context, d *Docker, ref WorkerRef) (containerInspect, error) {
	var c containerInspect
	if d.network == "" || ref.Key == "" || ref.Generation == "" {
		return c, errors.New("incomplete Docker worker identity")
	}
	target := ref.Container
	if target == "" {
		target = workerName(d.network, ref.Key)
	}
	err := d.req(ctx, http.MethodGet, "/containers/"+url.PathEscape(target)+"/json", nil, &c)
	if err != nil {
		return c, err
	}
	for name, value := range workerLabels(d.network, ref) {
		if c.ID == "" || c.Config.Labels[name] != value {
			return c, fmt.Errorf("Docker worker %s differs from registered generation", ref.Key)
		}
	}
	return c, nil
}

// Workers lists labelled worker generations from this Docker installation.
func (d *Docker) Workers(ctx context.Context) ([]WorkerRef, error) {
	var rows []struct {
		ID     string `json:"Id"`
		Labels map[string]string
	}
	filter := url.QueryEscape(fmt.Sprintf(`{"label":[%q]}`, workerInstallLabel+"="+d.network))
	if err := d.req(ctx, http.MethodGet, "/containers/json?all=1&filters="+filter, nil, &rows); err != nil {
		return nil, fmt.Errorf("list workers: %w", err)
	}
	var out []WorkerRef
	for _, row := range rows {
		ref := WorkerRef{Key: row.Labels[workerKeyLabel], Generation: row.Labels[workerGenerationLabel], Container: row.ID}
		if d.network != "" && row.Labels[workerInstallLabel] == d.network && ref.Key != "" &&
			ref.Generation != "" && ref.Container != "" {
			out = append(out, ref)
		}
	}
	return out, nil
}

// StopWorker attempts removal and confirms absence with Inspect.
func (d *Docker) StopWorker(ctx context.Context, ref WorkerRef) (bool, error) {
	c, err := workerInspect(ctx, d, ref)
	if err != nil {
		if isNotFound(err) {
			return true, nil
		}
		return false, err
	}
	removeErr := d.req(ctx, http.MethodDelete, "/containers/"+c.ID+"?force=true", nil, nil)
	if isNotFound(removeErr) {
		removeErr = nil
	}
	_, inspectErr := workerInspect(ctx, d, ref)
	if isNotFound(inspectErr) {
		return true, removeErr
	}
	return false, errors.Join(removeErr, inspectErr)
}

// Freezer owns worker freeze and memory reclaim operations.
type Freezer struct{ d *Docker }

// Freezer exposes freeze operations without growing the Docker surface.
func (d *Docker) Freezer() *Freezer { return &Freezer{d} }

// PauseWorker freezes a worker generation; the kernel keeps its memory.
func (f *Freezer) PauseWorker(ctx context.Context, ref WorkerRef) error {
	d := f.d
	c, err := workerInspect(ctx, d, ref)
	if err != nil {
		return err
	}
	if c.State.Paused {
		return nil
	}
	if err := d.req(ctx, http.MethodPost, "/containers/"+c.ID+"/pause", nil, nil); err != nil {
		return fmt.Errorf("pause worker: %w", err)
	}
	return nil
}

// ResumeWorker wakes a frozen worker generation.
func (f *Freezer) ResumeWorker(ctx context.Context, ref WorkerRef) error {
	d := f.d
	c, err := workerInspect(ctx, d, ref)
	if err != nil {
		return err
	}
	if !c.State.Paused {
		return nil
	}
	if err := d.req(ctx, http.MethodPost, "/containers/"+c.ID+"/unpause", nil, nil); err != nil {
		return fmt.Errorf("resume worker: %w", err)
	}
	return nil
}

// WorkerPaused reports whether the worker generation is frozen.
func (f *Freezer) WorkerPaused(ctx context.Context, ref WorkerRef) (bool, error) {
	d := f.d
	c, err := workerInspect(ctx, d, ref)
	if err != nil {
		return false, err
	}
	return c.State.Paused, nil
}

// ReclaimWorker asks the kernel to move the frozen worker's anonymous
// memory to swap through the narrow cgroupfs mount. A missing mount or
// a missing file is a no-op: freeze still bounds CPU, reclaim is the
// best-effort bonus.
func (f *Freezer) ReclaimWorker(ctx context.Context, ref WorkerRef) error {
	d := f.d
	c, err := workerInspect(ctx, d, ref)
	if err != nil {
		return err
	}
	return reclaimWorkerMemory([]string{
		"/run/hhub-cgroup/docker/" + c.ID,
		"/sys/fs/cgroup/system.slice/docker-" + c.ID + ".scope",
	})
}

func reclaimWorkerMemory(bases []string) error {
	var errs []error
	for _, base := range bases {
		if err := requestMemoryReclaim(base + "/memory.reclaim"); err == nil {
			return nil
		} else {
			errs = append(errs, err)
		}
	}
	return fmt.Errorf("memory.reclaim unavailable: %w", errors.Join(errs...))
}

func requestMemoryReclaim(path string) error {
	// kernfs can return EAGAIN after a partial reclaim. os.File.Write would
	// register the file with the poller and wait forever for writability.
	fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	n, writeErr := syscall.Write(fd, []byte("2G"))
	closeErr := syscall.Close(fd)
	if err := errors.Join(writeErr, closeErr); err != nil {
		return fmt.Errorf("request reclaim through %s: %w", path, err)
	}
	if n != 2 {
		return fmt.Errorf("request reclaim through %s: %w", path, io.ErrShortWrite)
	}
	return nil
}
