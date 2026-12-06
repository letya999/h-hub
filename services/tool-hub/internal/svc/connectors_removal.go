package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	chv1 "github.com/letya999/h-hub/contracts/channel/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/store"
)

const removalStatusTopic = "connector-removal-status"
const removalLimit = time.Minute

type removalBatch struct {
	Digest  string   `json:"passport"`
	IDs     []string `json:"ids"`
	Targets []string `json:"targets,omitempty"`
}

type removalProposal struct {
	thv1.ConnectorInfo
	Targets []string `json:"targets"`
}

type removalArgs struct {
	target  string
	Targets []string `json:"targets"`
	All     bool     `json:"all"`
}

func proposeConnectorRemoval(ctx context.Context, s *Server, c toolCall, a removalArgs) (removalProposal, error) {
	var out removalProposal
	targets, valid := removalTargets(a)
	if !valid {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	items, err := connectorList(ctx, s, c.claims.Owner, c.claims.Space, false)
	if err != nil {
		return out, err
	}
	if current, ok := singleRemovalInProgress(items, targets); ok {
		return current, nil
	}
	batch := selectRemoval(items, targets, c.specDigest)
	if batch.IDs == nil {
		if a.All {
			out.State, out.Targets = "empty", []string{}
			return out, nil
		}
		return out, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	return approveRemovalBatch(ctx, s, c, batch)
}

func approveRemovalBatch(ctx context.Context, s *Server, c toolCall, batch removalBatch) (removalProposal, error) {
	lang := locale.FromCode(c.language)
	key, prompt, err := removalOffer(batch, lang)
	if err != nil {
		return removalProposal{}, err
	}
	approval, err := ownerreq.ApproveHumanAction(s.oreq, ctx, c.claims, ownerreq.ActionProposal{
		Group: connectorDeleteAction + "batch/", Key: key, Durable: true, Prompt: prompt,
		Merge: func(previous string) (string, string, error) {
			first, err := decodeRemoval(previous)
			if err != nil {
				return "", "", err
			}
			if first.Digest != batch.Digest {
				return "", "", herrors.ErrStale
			}
			batch.IDs = mergeRemovalSet(first.IDs, batch.IDs)
			batch.Targets = mergeRemovalSet(first.Targets, batch.Targets)
			return removalOffer(batch, lang)
		},
	})
	if err != nil {
		return removalProposal{}, fmt.Errorf("connector removal approval: %w", err)
	}
	out := removalProposal{Targets: batch.Targets, ConnectorInfo: thv1.ConnectorInfo{
		State: approval.State, Request: approval.Request, Deadline: approval.Deadline, Durable: true,
	}}
	if len(batch.IDs) == 1 {
		out.ID, out.Target = batch.IDs[0], batch.Targets[0]
	}
	return out, nil
}

func mergeRemovalSet(first, next []string) []string {
	values := slices.Concat(first, next)
	slices.Sort(values)
	return slices.Compact(values)
}

func removalOffer(batch removalBatch, lang locale.Lang) (string, string, error) {
	key, err := json.Marshal(batch)
	if err != nil {
		return "", "", fmt.Errorf("encode connector removal batch: %w", err)
	}
	promptKey := "tool.connector-delete"
	if len(batch.Targets) > 1 {
		promptKey = "tool.connector-delete-batch"
	}
	prompt := locale.T(lang, promptKey, "target", strings.Join(batch.Targets, ", "))
	if len(prompt) > 3400 {
		return "", "", herrors.New(herrors.CodeInvalid, "err.connector-delete-limit")
	}
	return string(key), prompt, nil
}

func singleRemovalInProgress(items []thv1.ConnectorInfo, targets []string) (removalProposal, bool) {
	if len(targets) == 1 {
		target := thv1.ConnectorTarget(targets[0])
		for _, item := range items {
			if item.Target == target && item.State == "deleting" {
				return removalProposal{ConnectorInfo: item, Targets: []string{target}}, true
			}
		}
	}
	return removalProposal{}, false
}

func removalTargets(a removalArgs) ([]string, bool) {
	switch {
	case a.All:
		return nil, a.target == "" && a.Targets == nil
	case a.target != "":
		return []string{a.target}, a.Targets == nil
	default:
		return a.Targets, len(a.Targets) > 0
	}
}

func selectRemoval(items []thv1.ConnectorInfo, targets []string, digest string) removalBatch {
	want := make(map[string]bool, len(targets))
	for _, name := range targets {
		want[thv1.ConnectorTarget(name)] = true
	}
	batch := removalBatch{Digest: digest}
	for _, item := range items {
		if !slices.Contains([]string{"live", "pending", "review-stale"}, item.State) {
			continue
		}
		if (targets == nil && item.State != "pending") || want[item.Target] {
			batch.IDs = append(batch.IDs, item.ID)
			batch.Targets = append(batch.Targets, item.Target)
		}
	}
	if targets != nil && len(batch.Targets) != len(want) {
		return removalBatch{}
	}
	slices.Sort(batch.IDs)
	return batch
}

func decodeRemoval(key string) (removalBatch, error) {
	key = strings.TrimPrefix(key, "batch/")
	if !strings.HasPrefix(key, "{") {
		id, digest, _ := strings.Cut(key, "/")
		return removalBatch{Digest: digest, IDs: []string{id}}, nil
	}
	var batch removalBatch
	if err := json.Unmarshal([]byte(key), &batch); err != nil {
		return batch, fmt.Errorf("decode approved connector removal: %w", err)
	}
	return batch, nil
}

func applyConnectorDelete(ctx context.Context, s *Server, a ownerreq.ApprovedAction, approved string) (string, error) {
	batch, err := decodeRemoval(approved)
	if err != nil {
		return "", err
	}
	err = store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		return startRemovalTx(ctx, s, tx, a, batch)
	})
	if errors.Is(err, herrors.ErrStale) || errors.Is(err, fsm.ErrBadTransition) || herrors.CodeOf(err) == herrors.CodeForbidden {
		return "channel.connector-removal-refused", nil
	}
	return "channel.connector-deleting", err //nolint:wrapcheck // the transaction preserves typed transition failures
}

func startRemovalTx(ctx context.Context, s *Server, tx *sql.Tx, a ownerreq.ApprovedAction, batch removalBatch) error {
	if _, err := tx.ExecContext(ctx, `SELECT id FROM owner_requests WHERE id=$1 FOR UPDATE`, a.Request); err != nil {
		return fmt.Errorf("lock removal approval: %w", err)
	}
	var seq int64
	err := tx.QueryRowContext(ctx, `INSERT INTO fsm.outbox(kind,machine_id,topic)
		SELECT 'connector',$1,$2 WHERE NOT EXISTS (SELECT 1 FROM fsm.outbox WHERE kind='connector'
		AND machine_id=$1 AND topic=$2) RETURNING seq`, a.Request, removalStatusTopic).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("queue removal status: %w", err)
	}
	if _, err := connectorRights(ctx, s, a.Owner, a.Space, batch.Digest); err != nil {
		return err
	}
	for _, id := range batch.IDs {
		conn, err := scanConnector(tx.QueryRowContext(ctx, connectorSelect+`
			WHERE c.id=$1 AND c.owner=$2 AND c.space=$3 FOR UPDATE OF m`, id, a.Owner, a.Space))
		switch {
		case herrors.CodeOf(err) == herrors.CodeNotFound:
			return herrors.ErrStale
		case err != nil:
			return err
		case slices.Contains([]string{"gone", "deleting"}, conn.state):
			continue
		}
		if err := queueConnectorDeleteTx(ctx, tx, conn, batch.Digest); err != nil {
			return err
		}
	}
	return nil
}

func publishRemoval(ctx context.Context, s *Server, effect fsm.OutEffect) (bool, error) {
	var a ownerreq.ApprovedAction
	var action, prompt string
	a.Request = effect.MachineID
	err := s.db.QueryRowContext(ctx, `SELECT owner,space,conversation,action_key,prompt,action_used_at
		FROM owner_requests WHERE id=$1`, a.Request).Scan(&a.Owner, &a.Space, &a.Conversation, &action, &prompt, &a.AcceptedAt)
	if err != nil {
		return false, fmt.Errorf("read removal approval: %w", err)
	}
	a.Language = string(locale.FromText(prompt, locale.EN))
	key, _ := ownerreq.DurableActionKey(action)
	batch, err := decodeRemoval(strings.TrimPrefix(key, connectorDeleteAction))
	if err != nil {
		return false, err
	}
	a.Deadline = a.AcceptedAt.Add(removalLimit)
	rows, err := s.db.QueryContext(ctx, `SELECT c.target,z.connector IS NOT NULL
		FROM connectors c JOIN fsm.machines m ON m.kind='connector' AND m.id=c.id
		LEFT JOIN connector_zero_receipts z ON z.connector=c.id AND m.state='gone' AND z.created_at <= $4
		WHERE c.owner=$1 AND c.space=$2 AND c.id=ANY(string_to_array($3, ','))
		ORDER BY c.target`, a.Owner, a.Space, strings.Join(batch.IDs, ","), a.Deadline)
	if err != nil {
		return false, fmt.Errorf("read removal results: %w", err)
	}
	items, err := store.CollectRows(rows, []thv1.ConnectorInfo{}, func(row store.RowScanner) (thv1.ConnectorInfo, error) {
		var item thv1.ConnectorInfo
		err := row.Scan(&item.Target, &item.Receipt)
		return item, err //nolint:wrapcheck // CollectRows wraps the scan error.
	})
	if err != nil {
		return false, fmt.Errorf("read removal items: %w", err)
	}
	status := projectRemoval(a, items, len(batch.IDs), s.deps.Now())
	return status.Outcome != nil, publishConnectorOperation(ctx, s, status)
}

func projectRemoval(a ownerreq.ApprovedAction, items []thv1.ConnectorInfo, total int, now time.Time) chv1.OperationStatus {
	lang := locale.FromCode(a.Language)
	var done, pending []string
	for _, item := range items {
		if item.Receipt {
			done = append(done, item.Target)
		} else {
			pending = append(pending, item.Target)
		}
	}
	step := chv1.OperationStep{ID: "cleanup", Label: locale.T(lang, "status.removal-count", "done", len(done), "total", total), State: chv1.StepRunning}
	if len(done)*2 >= total {
		step.ID = "cleanup-half"
	}
	status := chv1.OperationStatus{Operation: "connector-removal-" + a.Request, Owner: a.Owner, Conversation: a.Conversation,
		Kind: "connector-removal", Title: locale.T(lang, "status.operation-removal"), Language: a.Language,
		StartedAt: a.AcceptedAt.Unix(), Revision: int64(len(done) + 1)}
	remaining := "status.removal-pending"
	if len(done) == total {
		step.State, status.Outcome = chv1.StepDone, &chv1.OperationResult{State: "done"}
	} else if !now.Before(a.Deadline) {
		step.State, status.Outcome = chv1.StepFailed, &chv1.OperationResult{State: "failed"}
		remaining = "status.removal-unverified"
	}
	if len(done) > 0 {
		step.Detail = "\n" + locale.T(lang, "status.removal-confirmed", "targets", strings.Join(done, ", "))
	}
	if len(pending) > 0 {
		step.Detail += "\n" + locale.T(lang, remaining, "targets", strings.Join(pending, ", "))
	}
	if status.Outcome != nil {
		status.Notify, status.Revision = true, int64(total+2)
	}
	status.Steps = []chv1.OperationStep{step}
	return status
}
