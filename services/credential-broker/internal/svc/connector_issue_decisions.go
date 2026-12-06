package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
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

func issueConnectorLease(s connectorFormOps, ctx context.Context, f connectorForm, req cv1.AcquireConnectorReq, worker *cv1.WorkerCredentialReq) (connectorLease, error) {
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
	if worker != nil {
		exp = now.Add(20 * time.Second).Unix()
		value, err := reviewedWorkerValue(*worker, material.fields, f.definition.Fields)
		if err != nil {
			return out, err
		}
		out.envelope, err = cv1.SealWorkerValue(s.deps.SelfKey, worker.Recipient, value, exp)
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

func reviewedWorkerValue(worker cv1.WorkerCredentialReq, fields map[string]string, reviewed []cv1.FormField) (string, error) {
	if value := fields[worker.Binding.Fields]; len(worker.Fields) == 0 && len(fields) == 1 && value != "" {
		return value, nil
	}
	if len(worker.Fields) < 2 || len(worker.Fields) > 8 ||
		strings.Join(slices.Compact(slices.Sorted(slices.Values(worker.Fields))), ",") != worker.Binding.Fields {
		return "", herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	values := make([]string, len(worker.Fields))
	for i, field := range worker.Fields {
		values[i] = fields[field]
		if values[i] == "" && !workerFieldOptional(reviewed, field) {
			return "", herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return "", fmt.Errorf("encode worker fields: %w", err)
	}
	return string(raw), nil
}

func workerFieldOptional(reviewed []cv1.FormField, name string) bool {
	return slices.ContainsFunc(reviewed, func(f cv1.FormField) bool {
		return f.ID == name && (!f.Required || f.Mode == "probe")
	})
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
