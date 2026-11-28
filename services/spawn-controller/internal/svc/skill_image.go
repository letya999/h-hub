package svc

import (
	"fmt"
	"io"
	"net/http"
	"path"

	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/services/spawn-controller/internal/backend"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

func handleSkillImage(s *Server, w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if err := workerCaller(ctx); err != nil {
		return err
	}
	var req sv1.SkillImageReq
	if err := httpapi.Decode(r, &req); err != nil {
		return fmt.Errorf("skill image request: %w", err)
	}
	directory, ok := sv1.SkillImageDirectory(req.Source)
	if !ok || r.Header.Get("Idempotency-Key") != req.Source {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	started := false
	err := backend.ImageSkillArchive(s.deps.Docker, ctx, s.deps.Hermes, path.Join("/opt/hermes", directory), func(in io.Reader) error {
		w.Header().Set("Content-Type", "application/x-tar")
		w.Header().Set(sv1.SkillImagePin, s.deps.Hermes)
		w.Header().Set("Trailer", sv1.SkillImageComplete)
		w.WriteHeader(http.StatusOK)
		started = true
		n, err := io.Copy(w, io.LimitReader(in, sv1.SkillImageMaxBody+1))
		if err != nil {
			return fmt.Errorf("stream image skills: %w", err)
		}
		if n > sv1.SkillImageMaxBody {
			return fmt.Errorf("image skill archive exceeds size limit")
		}
		return nil
	})
	if err != nil {
		if !started {
			return fmt.Errorf("open pinned image archive: %w", err)
		}
		if s.deps.Log != nil {
			s.deps.Log.Error(ctx, "stream pinned image archive", err)
		}
		return nil // client requires the completion trailer
	}
	w.Header().Set(sv1.SkillImageComplete, "1")
	return nil
}
