package svc

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	"github.com/letya999/h-hub/shared/clock"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

type connectorLeaseMaterial struct {
	version string
	fields  map[string]string
}

type connectorIssue struct {
	request                      cv1.AcquireConnectorReq
	id, version, passport, actor string
	now                          time.Time
	expires                      int64
}

type connectorLease struct {
	cv1.AcquireResp
	envelope string
}

func issueConnectorLease(s connectorFormOps, ctx context.Context, f connectorForm, req cv1.AcquireConnectorReq, recipient *cv1.WorkerRecipient) (connectorLease, error) {
	var out connectorLease
	passport, err := authorizeConnectorLease(s, ctx, f, req)
	if err != nil {
		return out, err
	}
	material, err := s.readConnectorAccess(ctx, f, req.Verify)
	if err != nil {
		return out, err
	}
	if material.version != f.version.id {
		passport, err = authorizeConnectorLease(s, ctx, f, req)
		if err != nil {
			return out, err
		}
	}
	now, consumer := s.deps.Now(), actorOf(ctx)
	id, exp := "lease-"+randHex(16), now.Add(leaseTTL).Unix()
	if recipient != nil {
		exp = now.Add(20 * time.Second).Unix()
		if len(material.fields) != 1 {
			return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		for _, value := range material.fields {
			out.envelope, err = cv1.SealWorkerValue(s.deps.SelfKey, *recipient, value, exp)
		}
		if err != nil {
			return connectorLease{}, fmt.Errorf("encrypt connector lease: %w", err)
		}
		material.fields = nil
	}
	issue := connectorIssue{request: req, id: id, version: material.version, passport: passport, actor: consumer, now: now, expires: exp}
	if err := store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { return recordConnectorIssue(ctx, tx, issue) }); err != nil {
		return connectorLease{}, fmt.Errorf("commit connector lease decision: %w", err)
	}
	out.AcquireResp = cv1.AcquireResp{Lease: id, ExpiresAt: exp, Fields: material.fields, Decision: id}
	return out, nil
}

func recordConnectorIssue(ctx context.Context, tx *sql.Tx, issue connectorIssue) error {
	r := issue.request
	f, err := readBoundConnectorForm(ctx, tx, r.Binding)
	if err != nil {
		return err
	}
	mode, want := "call", "ready"
	if r.Verify {
		mode, want = "verify", "pending"
	}
	if f.status(issue.now).State != want || f.version.id != issue.version || f.version.id == "" {
		return herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO issue_decisions (id,binding,version,consumer,recipient,operation,route,passport,capability,mode,authorized_at,expires_at)
		VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12)`, issue.id, f.binding.Request, issue.version, issue.actor,
		r.Destination, r.Operation, r.Route, issue.passport, r.Binding.Capability, mode, issue.now.Unix(), issue.expires); err != nil {
		return fmt.Errorf("record authorized issuance: %w", err)
	}
	if err := connectorIssueMachine.Create(ctx, tx, clock.NewFake(issue.now), fsm.CreateReq{
		ID: issue.id, Initial: "awaiting-outcome", Actor: issue.actor, Deadline: time.Unix(issue.expires, 0),
	}); err != nil {
		return fmt.Errorf("await connector use outcome: %w", err)
	}
	return nil
}
