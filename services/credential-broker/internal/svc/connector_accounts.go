package svc

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/letya999/h-hub/shared/clock"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
)

var candidateDeadline = fsm.Deadline{Event: "expire", Actor: "broker", TTL: 10 * time.Minute}

var credentialVersionMachine = mustConnectorMachine(fsm.Spec{
	Kind: "credential-version", SQLite: true, LongLived: []string{"published", "uncertain"}, Final: []string{"discarded", "superseded"},
	Edges: []fsm.Edge{
		{From: "writing", Event: "written", To: "staged"},
		{From: "writing", Event: "discard", To: "discarded"},
		{From: "writing", Event: "expire", To: "discarded"},
		{From: "staged", Event: "publish", To: "published"},
		{From: "staged", Event: "discard", To: "discarded"},
		{From: "staged", Event: "expire", To: "discarded"},
		{From: "published", Event: "replace", To: "superseded"},
		{From: "published", Event: "reject-account", To: "discarded"},
		{From: "published", Event: "lose-outcome", To: "uncertain"},
	},
	Deadlines: map[string]fsm.Deadline{"staged": candidateDeadline, "writing": candidateDeadline},
})

var credentialBindingMachine = mustConnectorMachine(fsm.Spec{
	Kind: "credential-binding", SQLite: true, LongLived: []string{"active"}, Final: []string{"revoked"},
	Edges: []fsm.Edge{
		{From: "pending", Event: "activate", To: "active"},
		{From: "pending", Event: "correct", To: "pending"},
		{From: "pending", Event: "revoke", To: "revoked"},
		{From: "pending", Event: "expire", To: "revoked"},
		{From: "active", Event: "revoke", To: "revoked"},
	},
	Deadlines: map[string]fsm.Deadline{"pending": candidateDeadline},
})

func mustConnectorMachine(spec fsm.Spec) *fsm.Machine {
	machine, err := fsm.New(spec)
	if err != nil {
		panic(err)
	}
	return machine
}

type connectorVersion struct {
	id, account, sealContext, active string
	source, item, mode, state        string
	providerAccount, providerLabel   string
	material                         []byte
}

func recordConnectorAccount(ctx context.Context, tx *sql.Tx, f connectorForm, material []byte) error {
	return recordSourcedConnectorAccount(ctx, tx, f, connectorVersion{source: sqlCipher, material: material})
}

func recordSourcedConnectorAccount(ctx context.Context, tx *sql.Tx, f connectorForm, v connectorVersion) error {
	b := f.binding
	v.id, v.account, v.sealContext = "version-"+rand.Text(), "account-"+rand.Text(), b.Request
	if _, err := tx.ExecContext(ctx, `INSERT INTO connector_accounts (id,owner,space,provider,purpose,source)
		VALUES (?1,?2,?3,?4,?5,?6)`, v.account, b.Owner, b.Space, cmp.Or(f.plan.Provider, b.Recipe), cmp.Or(f.plan.Purpose, b.Scope), v.source); err != nil {
		return fmt.Errorf("create connector credential account: %w", err)
	}
	deadline := time.Unix(f.expires, 0)
	if err := recordConnectorVersion(ctx, tx, v, deadline); err != nil {
		return err
	}
	return stageConnectorBinding(ctx, tx, f, v)
}

func stageConnectorBinding(ctx context.Context, tx *sql.Tx, f connectorForm, v connectorVersion) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO connector_bindings(request,account,candidate_version) VALUES (?1,?2,?3)`,
		f.binding.Request, v.account, v.id); err != nil {
		return fmt.Errorf("bind credential account: %w", err)
	}
	req := fsm.CreateReq{ID: f.binding.Request, Initial: "pending", Actor: actorOf(ctx), Deadline: time.Unix(f.expires, 0)}
	if err := credentialBindingMachine.Create(ctx, tx, clock.System(), req); err != nil {
		return fmt.Errorf("record credential binding pending verification: %w", err)
	}
	return nil
}

func recordConnectorVersion(ctx context.Context, tx *sql.Tx, v connectorVersion, deadline time.Time) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO connector_versions(id,account,source_item,seal_context,material,source_mode)
		VALUES (?1,?2,?3,?4,?5,?6)`, v.id, v.account, cmp.Or(v.item, v.id), v.sealContext, v.material, cmp.Or(v.mode, "managed")); err != nil {
		return fmt.Errorf("record connector credential version: %w", err)
	}
	req := fsm.CreateReq{ID: v.id, Initial: cmp.Or(v.state, "staged"), Actor: actorOf(ctx), Deadline: deadline}
	if err := credentialVersionMachine.Create(ctx, tx, clock.System(), req); err != nil {
		return fmt.Errorf("stage credential version: %w", err)
	}
	return nil
}

func activateConnectorBinding(ctx context.Context, tx *sql.Tx, f connectorForm, at time.Time) error {
	if f.version.id == "" || f.version.state == "writing" ||
		f.version.source == sqlCipher && len(f.version.material) == 0 {
		return herrors.New(herrors.CodeConflict, "err.stale")
	}
	if f.version.id != f.version.active {
		if err := publishConnectorVersion(ctx, tx, f.version, "", at); err != nil {
			return err
		}
	}
	req := fsm.Request{ID: f.binding.Request, Event: "activate", Actor: actorOf(ctx), At: at}
	if err := credentialBindingMachine.Transition(ctx, tx, req, nil); err != nil {
		return fmt.Errorf("activate connector credential binding: %w", err)
	}
	return nil
}

func publishConnectorVersion(ctx context.Context, tx *sql.Tx, v connectorVersion, previous string, at time.Time) error {
	req := fsm.Request{ID: v.id, Event: "publish", Actor: actorOf(ctx), At: at}
	if err := credentialVersionMachine.Transition(ctx, tx, req, nil); err != nil {
		return fmt.Errorf("publish connector credential version: %w", err)
	}
	res, err := tx.ExecContext(ctx, `UPDATE connector_accounts SET active_version=?2
		WHERE id=?1 AND coalesce(active_version,'')=?3`, v.account, v.id, previous)
	return connectorFormWrite(res, err)
}

func replaceConnectorVersion(ctx context.Context, tx *sql.Tx, previous string, next connectorVersion, now time.Time) error {
	if err := recordConnectorVersion(ctx, tx, next, now.Add(time.Minute)); err != nil {
		return err
	}
	if err := publishConnectorVersion(ctx, tx, next, previous, now); err != nil {
		return err
	}
	req := fsm.Request{ID: previous, Event: "replace", Actor: actorOf(ctx), At: now}
	if err := credentialVersionMachine.Transition(ctx, tx, req, nil); err != nil {
		return fmt.Errorf("supersede rotated credential: %w", err)
	}
	return nil
}

func holdUncertainConnectorVersion(ctx context.Context, tx *sql.Tx, v connectorVersion, at time.Time) error {
	req := fsm.Request{ID: v.id, Event: "lose-outcome", Actor: actorOf(ctx), At: at}
	if err := credentialVersionMachine.Transition(ctx, tx, req, nil); err != nil {
		return fmt.Errorf("record uncertain provider outcome: %w", err)
	}
	res, err := tx.ExecContext(ctx, `UPDATE connector_accounts SET active_version=NULL WHERE id=?1 AND active_version=?2`, v.account, v.id)
	return connectorFormWrite(res, err)
}

func revokeConnectorBinding(ctx context.Context, tx *sql.Tx, change fsm.Change) error {
	var candidate, bindingState, versionState string
	err := tx.QueryRowContext(ctx, `SELECT b.candidate_version, binding.state, version.state FROM connector_bindings b
		JOIN fsm_machines binding ON binding.kind='credential-binding' AND binding.id=b.request
		JOIN fsm_machines version ON version.kind='credential-version' AND version.id=b.candidate_version
		WHERE b.request=?1`, change.ID).Scan(&candidate, &bindingState, &versionState)
	if errors.Is(err, sql.ErrNoRows) || bindingState == "revoked" {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read credential binding for revocation: %w", err)
	}
	req := fsm.Request{ID: change.ID, Event: "revoke", Actor: change.Actor, At: time.Now()}
	if err := credentialBindingMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, change fsm.Change) error {
		return audit(ctx, tx, auditEvent{actor: change.Actor, event: "connector-binding-revoked", ref: change.ID})
	}); err != nil {
		return fmt.Errorf("revoke connector credential binding: %w", err)
	}
	if versionState != "staged" && versionState != "writing" {
		return nil
	}
	return discardConnectorVersion(ctx, tx, candidate, req)
}

func discardConnectorVersion(ctx context.Context, tx *sql.Tx, id string, req fsm.Request) error {
	req.ID, req.Event = id, "discard"
	if err := credentialVersionMachine.Transition(ctx, tx, req, eraseConnectorDraft); err != nil {
		return fmt.Errorf("discard unverified credential version: %w", err)
	}
	return nil
}

func eraseConnectorDraft(ctx context.Context, tx *sql.Tx, ch fsm.Change) error {
	res, err := tx.ExecContext(ctx, `UPDATE connector_versions SET material=NULL WHERE id=?1`, ch.ID)
	if err := connectorFormWrite(res, err); err != nil {
		return err
	}
	return queueManagedDraftDeletion(ctx, tx, ch.ID)
}

func expireCredentialCandidates(ctx context.Context, s *Server, now time.Time) error {
	_, versionErr := credentialVersionMachine.Sweep(ctx, s.db, now, 16, eraseConnectorDraft)
	_, bindingErr := credentialBindingMachine.Sweep(ctx, s.db, now, 16, nil)
	return errors.Join(versionErr, bindingErr)
}
