package svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

func useConnectorPeer(ctx context.Context, s *Server, conn connectorRow, in connectorWorkerCall, use func(string) (json.RawMessage, error)) (json.RawMessage, error) {
	plan := thv1.CredentialPlan(in.recipe, conn.id, conn.target)
	if in.recipe.WorkerProfile().WorkerCredentialPin() == "" {
		return use("")
	}
	if in.worker.Recipient == nil || in.worker.Recipient.Call != in.key {
		return nil, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	broker, err := connectorBroker(ctx, s)
	if err != nil {
		return nil, err
	}
	lease, err := broker.SealWorkerCredential(ctx, cv1.WorkerCredentialReq{Recipient: *in.worker.Recipient, Proof: in.worker.Proof, Fields: workerFields(in.recipe),
		AcquireConnectorReq: cv1.AcquireConnectorReq{Binding: thv1.ConnectorOperationBinding(in.recipe, connectorBinding(conn), in.actual),
			Destination: plan.Destination, Operation: plan.Operation, InspectInventory: in.actual == ""}})
	if err != nil {
		return nil, fmt.Errorf("seal connector credential: %w", err)
	}
	raw, err := use(lease.Envelope)
	return raw, errors.Join(err, reportWorkerCredential(ctx, broker, lease.Decision, workerCredentialResult(raw, err)))
}

func workerFields(recipe thv1.Recipe) []string {
	access := recipe.Access()
	if access == nil || len(access.Application.Environment) < 2 {
		return nil
	}
	fields := make([]string, 0, len(access.Application.Environment))
	for _, name := range slices.Sorted(maps.Keys(access.Application.Environment)) {
		fields = append(fields, access.Application.Environment[name])
	}
	return fields
}

func reportWorkerCredential(ctx context.Context, broker cv1.Client, decision string, result cv1.ConnectorOutcome) error {
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := broker.SettleConnectorUse(settle, cv1.ConnectorOutcomeReq{Decision: decision, Result: result}); err != nil {
		return fmt.Errorf("report connector worker outcome: %w", err)
	}
	return nil
}

func workerCredentialResult(raw json.RawMessage, callErr error) cv1.ConnectorOutcome {
	if callErr != nil {
		return cv1.ConnectorUncertain
	}
	if len(raw) != 0 {
		var result struct {
			ExitCode int  `json:"exit_code"`
			TimedOut bool `json:"timed_out"`
			IsError  bool
		}
		if json.Unmarshal(raw, &result) != nil || result.TimedOut {
			return cv1.ConnectorUncertain
		}
		if result.ExitCode != 0 || result.IsError {
			return cv1.ConnectorRejected
		}
	}
	return cv1.ConnectorSucceeded
}
