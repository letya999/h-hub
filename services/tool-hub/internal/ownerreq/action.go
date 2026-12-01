package ownerreq

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
)

// ApproveAction is used by trusted tool implementations after admission.
// A human approval authorizes one identical action when its job resumes.
func ApproveAction(s *Server, ctx context.Context, claims idv1.RunClaims, action, prompt string) (orv1.CreateResp, error) {
	return approveAction(s, ctx, caller{run: true, claims: claims, action: action}, prompt)
}

// ApproveHumanAction requires an explicit answer even in automatic approval mode.
func ApproveHumanAction(s *Server, ctx context.Context, claims idv1.RunClaims, p ActionProposal) (orv1.CreateResp, error) {
	if p.Durable {
		p.Key = durablePrefix + p.Key
	}
	return approveAction(s, ctx, caller{run: true, claims: claims, action: p.Group + p.Key, human: true, group: p.Group, durable: p.Durable}, p.Prompt)
}

type ActionProposal struct {
	Group, Key, Prompt string
	Durable            bool
}

func approveAction(s *Server, ctx context.Context, c caller, prompt string) (orv1.CreateResp, error) {
	return s.create(ctx, c, orv1.CreateReq{
		Kind: orv1.KindApproval, Prompt: prompt, TTLSec: int64(defaultTTL.Seconds()),
	})
}

func consumeAction(ctx context.Context, tx *sql.Tx, c caller, now time.Time) (orv1.CreateResp, bool, error) {
	var out orv1.CreateResp
	var id string
	err := tx.QueryRowContext(ctx, `UPDATE owner_requests q SET action_used_at=$1
		FROM fsm.machines m WHERE m.kind='owner_request' AND m.id=q.id AND m.state='answered'
		AND q.owner=$2 AND q.space=$3 AND q.job=$4 AND q.action_key=$5
		AND q.action_used_at IS NULL AND q.answer='yes' AND q.answered_by NOT LIKE 'mode:%'
		AND (NOT $6 OR m.updated_at>$7)
		RETURNING q.id`, now, c.claims.Owner, c.claims.Space, c.claims.Job, c.action, c.human, now.Add(-defaultTTL)).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, false, fmt.Errorf("consume tool approval: %w", err)
	}
	return out, err == nil, nil
}

func resolveApproval(ctx context.Context, tx *sql.Tx, c caller, now time.Time) (orv1.CreateResp, bool, error) {
	if c.action == "" {
		return orv1.CreateResp{}, false, nil
	}
	if !c.human {
		return consumeAction(ctx, tx, c, now)
	}
	var out orv1.CreateResp
	key := cmp.Or(c.group, c.action)
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(
		jsonb_build_array($1::text,$2::text,$3::text)::text,0))`,
		c.claims.Owner, c.claims.Space, key); err != nil {
		return out, false, fmt.Errorf("lock human approval: %w", err)
	}
	var job, action string
	err := tx.QueryRowContext(ctx, `SELECT q.id,q.job,q.action_key,m.state,
		COALESCE(floor(extract(epoch FROM m.deadline_at)),0)::bigint FROM owner_requests q
		JOIN fsm.machines m ON m.id=q.id AND m.kind='owner_request'
		WHERE q.owner=$1 AND q.space=$2 AND (($6 AND q.job=$7) OR m.state='pending' OR (m.state='answered' AND m.updated_at>$5
		AND q.action_used_at IS NULL AND q.answer='yes' AND q.answered_by NOT LIKE 'mode:%'))
		AND (q.action_key=$3 OR ($4 AND starts_with(q.action_key,$3)))
		ORDER BY m.state,q.id LIMIT 1 FOR UPDATE OF m`, c.claims.Owner, c.claims.Space, key, c.group != "",
		now.Add(-defaultTTL), c.durable, c.claims.Job).Scan(&out.Request, &job, &action, &out.State, &out.Deadline)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, false, fmt.Errorf("find outstanding human approval: %w", err)
	}
	if err == nil && (job != c.claims.Job || action != c.action) {
		return orv1.CreateResp{}, false, errClosed(out.State)
	}
	if c.durable && err == nil {
		return out, true, nil
	}
	if out.State != "pending" {
		return consumeAction(ctx, tx, c, now)
	}
	return out, true, nil
}
