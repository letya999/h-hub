//go:build linux

package cellinit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"time"

	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
)

const (
	credentialDirectory = "/run/hhub"
	credentialStage     = credentialDirectory + "/skill-credentials"
)

func InstallSkillCredentials(in io.Reader) error {
	raw, err := io.ReadAll(io.LimitReader(in, wv1.MaxBody+1))
	if err != nil || len(raw) > wv1.MaxBody {
		return errors.New("invalid skill credential delivery")
	}
	var item wv1.SkillCredentials
	if err := json.Unmarshal(raw, &item); err != nil || item.Scope.Validate() != nil || item.Call == "" || len(item.Fields) == 0 {
		return errors.New("invalid skill credential envelope")
	}
	return stageEnvelope(raw, credentialStage)
}

func stageEnvelope(data []byte, dest string) (retErr error) {
	f, err := os.CreateTemp(credentialDirectory, "skill-credentials-")
	if err != nil {
		return fmt.Errorf("open private delivery: %w", err)
	}
	defer func() {
		if err := os.Remove(f.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			retErr = errors.Join(retErr, err)
		}
	}()
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return fmt.Errorf("write private delivery: %w", err)
	}
	if err := os.Rename(f.Name(), dest); err != nil {
		return fmt.Errorf("commit private delivery: %w", err)
	}
	return nil
}

func skillCredentials(req wv1.ExecReq, key string) (wv1.SkillCredentials, error) {
	var item wv1.SkillCredentials
	if req.Skill == nil {
		return item, nil
	}
	raw, err := os.ReadFile(credentialStage)
	if errors.Is(err, os.ErrNotExist) {
		return item, nil
	}
	if err != nil {
		return item, fmt.Errorf("read skill credential envelope: %w", err)
	}
	if err := os.Remove(credentialStage); err != nil {
		return item, fmt.Errorf("consume skill credential envelope: %w", err)
	}
	if err := json.Unmarshal(raw, &item); err != nil || item.Scope != *req.Skill || item.Call != key || item.ExpiresAt <= time.Now().Unix() {
		return wv1.SkillCredentials{}, errors.New("invalid or expired skill credential delivery")
	}
	return item, nil
}

func passSkillCredentials(cmd *exec.Cmd, item wv1.SkillCredentials, dir string) (err error) {
	names := make([]string, 0, len(item.Fields))
	for slot := range item.Fields {
		names = append(names, slot)
	}
	slices.Sort(names)
	for _, slot := range names {
		file, err := makeSkillDescriptor(dir, item.Fields[slot])
		if err != nil {
			return err
		}
		cmd.Env = append(cmd.Env, fmt.Sprintf("%s_FILE=/proc/self/fd/%d", slot, len(cmd.ExtraFiles)+firstChildFile))
		cmd.ExtraFiles = append(cmd.ExtraFiles, file)
	}
	return nil
}

func makeSkillDescriptor(dir, value string) (*os.File, error) {
	file, err := os.CreateTemp(dir, "slot-")
	if err != nil {
		return nil, fmt.Errorf("open credential descriptor: %w", err)
	}
	if err := os.Remove(file.Name()); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if _, err := io.WriteString(file, value); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func closeSkillDescriptors(cmd *exec.Cmd) error {
	var errs []error
	for _, f := range cmd.ExtraFiles {
		errs = append(errs, f.Close())
	}
	return errors.Join(errs...)
}
