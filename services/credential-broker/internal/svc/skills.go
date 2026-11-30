package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
)

var bindingScope = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func skillRefPrefix(owner, space string) (string, error) {
	if !bindingScope.MatchString(owner) || !bindingScope.MatchString(space) {
		return "", skillCredentialRefusal()
	}
	return "cred://builtin/space/" + owner + "/" + space + "/", nil
}

func skillCredentialRefusal() error { return herrors.New(herrors.CodeInvalid, "err.invalid-arg") }

func skillOperatorScope(ctx context.Context, owner, space string) error {
	claims, err := idv1.ScopeFrom(ctx)
	caller := httpapi.CallerScope(ctx)
	if err != nil || !auth.CanAct(auth.Scope{Purpose: caller.Purpose, Owner: claims.Owner, Space: claims.Space},
		auth.Scope{Purpose: "operator", Owner: owner, Space: space}) {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return nil
}

func (s *Server) setSkillCredential(ctx context.Context, r cv1.SetSkillCredentialReq) (cv1.SetSecretResp, error) {
	var out cv1.SetSecretResp
	if err := skillOperatorScope(ctx, r.Owner, r.Space); err != nil {
		return out, err
	}
	prefix, err := skillRefPrefix(r.Owner, r.Space)
	if err != nil {
		return out, err
	}
	if !nameRe.MatchString(r.Name) || r.Value == "" || len(r.Value) > 8192 {
		return out, skillCredentialRefusal()
	}
	return s.storeSecretValue(ctx, prefix+r.Name, r.Name, r.Value)
}

func (s *Server) bindSkill(ctx context.Context, r cv1.BindSkillReq) (cv1.RevokeResp, error) {
	var out cv1.RevokeResp
	if err := skillOperatorScope(ctx, r.Owner, r.Space); err != nil {
		return out, err
	}
	prefix, err := skillRefPrefix(r.Owner, r.Space)
	if err != nil {
		return out, err
	}
	b := r.Binding
	if validateSkillBinding(b) != nil || !cv1.ValidSkillSlot(b.Slot) {
		return out, skillCredentialRefusal()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, fmt.Errorf("private skill binding transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	if err := updateSkillBinding(ctx, tx, r, prefix); err != nil {
		return out, err
	}
	if err := audit(ctx, tx, auditEvent{actor: actorOf(ctx), event: "skill-binding", ref: r.Ref, detail: b.Name + "/" + b.Slot}); err != nil {
		return out, err
	}
	if err := tx.Commit(); err != nil {
		return out, fmt.Errorf("commit skill binding: %w", err)
	}
	return cv1.RevokeResp{OK: true}, nil
}

func updateSkillBinding(ctx context.Context, tx *sql.Tx, r cv1.BindSkillReq, prefix string) error {
	b := r.Binding
	args := []any{r.Owner, r.Space, b.Name, b.Revision, b.Script, b.Slot}
	if r.Ref == "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM skill_bindings WHERE owner=? AND space=? AND skill=? AND revision=? AND script=? AND slot=?`, args...); err != nil {
			return fmt.Errorf("revoke skill binding: %w", err)
		}
		return nil
	}
	ref, version, err := parseBoundSkillRef(r.Ref, prefix)
	if err != nil {
		return err
	}
	if _, err := skillCredentialVersion(ctx, tx, ref, version); err != nil {
		return err
	}
	args = append(args, ref, version)
	if _, err := tx.ExecContext(ctx, `INSERT INTO skill_bindings(owner,space,skill,revision,script,slot,ref,version)
        VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(owner,space,skill,revision,script,slot)
        DO UPDATE SET ref=excluded.ref,version=excluded.version`, args...); err != nil {
		return fmt.Errorf("write skill binding: %w", err)
	}
	return nil
}

func validateSkillBinding(b cv1.SkillBinding) error {
	if err := (wv1.SkillRun{Name: b.Name, Revision: b.Revision, Script: b.Script}).Validate(); err != nil {
		return fmt.Errorf("credential binding scope: %w", err)
	}
	return nil
}

func (s *Server) acquireSkill(ctx context.Context, r cv1.AcquireSkillReq) (cv1.AcquireResp, error) {
	var out cv1.AcquireResp
	caller := httpapi.CallerScope(ctx)
	if !auth.CanAct(caller, auth.Scope{Purpose: "service", Subject: "spawn-controller"}) {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if _, err := skillRefPrefix(r.Owner, r.Space); err != nil {
		return out, err
	}
	if !validSkillLease(r) {
		return out, skillCredentialRefusal()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, fmt.Errorf("begin skill lease: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // closed by commit
	fields, err := s.boundSkillFields(ctx, tx, r)
	if err != nil {
		return out, err
	}
	id, exp := s.leases.issue(r.Generation, caller.Subject, s.deps.Now())
	if err := audit(ctx, tx, auditEvent{actor: caller.Subject, event: "acquire-skill", ref: r.Skill.Name, detail: id + "/" + r.Generation}); err != nil {
		return out, err
	}
	if err := tx.Commit(); err != nil {
		return out, fmt.Errorf("commit skill lease: %w", err)
	}
	return cv1.AcquireResp{Lease: id, ExpiresAt: exp, Fields: fields}, nil
}

func (s *Server) boundSkillFields(ctx context.Context, tx *sql.Tx, r cv1.AcquireSkillReq) (map[string]string, error) {
	b := r.Skill
	fields := map[string]string{}
	for _, slot := range r.Slots {
		if !cv1.ValidSkillSlot(slot) || fields[slot] != "" {
			return nil, skillCredentialRefusal()
		}
		var ref string
		var version int
		if err := tx.QueryRowContext(ctx, `SELECT ref,version FROM skill_bindings
            WHERE owner=? AND space=? AND skill=? AND revision=? AND script=? AND slot=?`,
			r.Owner, r.Space, b.Name, b.Revision, b.Script, slot).Scan(&ref, &version); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, herrors.New(herrors.CodeNotFound, "err.not-found")
			}
			return nil, fmt.Errorf("read scope binding: %w", err)
		}
		value, err := s.boundSkillValue(ctx, tx, ref, version)
		if err != nil {
			return nil, err
		}
		fields[slot] = value
	}
	return fields, nil
}

func (s *Server) boundSkillValue(ctx context.Context, tx *sql.Tx, ref string, version int) (string, error) {
	ver, err := skillCredentialVersion(ctx, tx, ref, version)
	if err != nil {
		return "", err
	}
	plain, err := s.deps.Sealer.Open(sealPurpose, ver.kid, ver.blob)
	if err != nil {
		return "", fmt.Errorf("open skill connection: %w", err)
	}
	var fields map[string]string
	if err := json.Unmarshal(plain, &fields); err != nil || fields["value"] == "" {
		return "", skillCredentialRefusal()
	}
	return fields["value"], nil
}

func validSkillLease(r cv1.AcquireSkillReq) bool {
	return validateSkillBinding(r.Skill) == nil && len(r.Slots) > 0 && len(r.Slots) <= 16 &&
		strings.HasPrefix(r.Generation, "hhub-worker-") && r.Call != ""
}

func parseBoundSkillRef(value, prefix string) (string, int, error) {
	ref, fragment, pinned := strings.Cut(value, "#")
	short, scoped := strings.CutPrefix(ref, prefix)
	if !scoped || !nameRe.MatchString(short) {
		return "", 0, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if !pinned {
		return ref, 0, nil
	}
	version, err := strconv.Atoi(fragment)
	if err != nil || version < 1 || strconv.Itoa(version) != fragment {
		return "", 0, skillCredentialRefusal()
	}
	return ref, version, nil
}

func skillCredentialVersion(ctx context.Context, tx *sql.Tx, ref string, version int) (credVersion, error) {
	if version == 0 {
		return currentVersion(ctx, tx, ref)
	}
	var out credVersion
	err := tx.QueryRowContext(ctx, `SELECT version,sealed,kid FROM versions WHERE ref=? AND version=? AND deleted_at IS NULL`,
		ref, version).Scan(&out.v, &out.blob, &out.kid)
	if errors.Is(err, sql.ErrNoRows) {
		return out, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if err != nil {
		return out, fmt.Errorf("read pinned skill credential version: %w", err)
	}
	return out, nil
}
