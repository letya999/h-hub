package ownerreq

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
)

func ApproveAction(s *Server, ctx context.Context, claims idv1.RunClaims, action, prompt string) (orv1.CreateResp, error) {
	return s.create(ctx, caller{run: true, claims: claims, action: action},
		orv1.CreateReq{Kind: orv1.KindApproval, Prompt: prompt, TTLSec: int64(defaultTTL.Seconds())})
}

// ApproveHumanAction requires an explicit answer even in automatic approval mode.
func ApproveHumanAction(s *Server, ctx context.Context, claims idv1.RunClaims, p ActionProposal) (orv1.CreateResp, error) {
	action := p.Group + p.Key
	ttl := defaultTTL
	if p.Durable {
		ttl = maxTTL
		action = durablePrefix + action
		if p.Group != "" {
			p.Group = durablePrefix + p.Group
		}
	}
	return s.create(ctx, caller{run: true, claims: claims, action: action, human: true, group: p.Group, durable: p.Durable, merge: p.Merge},
		orv1.CreateReq{Kind: orv1.KindApproval, Prompt: p.Prompt, TTLSec: int64(ttl.Seconds())})
}

type ActionProposal struct {
	Group, Key, Prompt string
	Durable            bool
	Merge              func(previous string) (key, prompt string, err error)
}

func FollowApproval(s *Server, ctx context.Context, parent ApprovedAction, p ActionProposal) error {
	r, err := s.load(ctx, parent.Request)
	if err != nil {
		return err
	}
	_, err = s.create(ctx, caller{claims: idv1.RunClaims{Owner: r.owner, Space: r.space}, action: durablePrefix + p.Group + p.Key, human: true, durable: true},
		orv1.CreateReq{Owner: r.owner, Space: r.space, Conversation: r.conv, Kind: orv1.KindApproval,
			Prompt: p.Prompt, TTLSec: int64(maxTTL.Seconds())})
	return err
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
		WHERE q.owner=$1 AND q.space=$2 AND (m.state='pending' OR
		($6 AND (q.job=$7 OR m.state='applying')) OR (m.state='answered' AND m.updated_at>$5
		AND q.action_used_at IS NULL AND q.answer='yes' AND q.answered_by NOT LIKE 'mode:%'))
		AND (q.action_key=$3 OR ($4 AND starts_with(q.action_key,$3)))
		AND (NOT $8 OR (q.job=$7 AND q.run=$9))
		ORDER BY m.state,q.id LIMIT 1 FOR UPDATE OF m,q`, c.claims.Owner, c.claims.Space, key, c.group != "",
		now.Add(-defaultTTL), c.durable, c.claims.Job, c.merge != nil, c.claims.Run).Scan(&out.Request, &job, &action, &out.State, &out.Deadline)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return out, false, nil
	case err != nil:
		return out, false, fmt.Errorf("find outstanding human approval: %w", err)
	case job != c.claims.Job || action != c.action:
		return out, true, mergeApproval(ctx, tx, out, action, c)
	case c.durable || out.State == "pending":
		return out, true, nil
	default:
		return consumeAction(ctx, tx, c, now)
	}
}

func mergeApproval(ctx context.Context, tx *sql.Tx, existing orv1.CreateResp, action string, c caller) error {
	if c.merge == nil || existing.State != "pending" {
		return orv1.RequestClosed(existing.State) //nolint:wrapcheck // preserve the owner request refusal
	}
	key, prompt, err := c.merge(strings.TrimPrefix(action, c.group))
	if err != nil {
		return err
	}
	// Binding happens after the run releases its claim and seals the shown offer.
	var updated string
	err = tx.QueryRowContext(ctx, `UPDATE owner_requests SET action_key=$2,prompt=$3
		WHERE id=$1 AND conversation='' RETURNING id`, existing.Request, c.group+key, prompt).Scan(&updated)
	if errors.Is(err, sql.ErrNoRows) {
		return orv1.RequestClosed("pending") //nolint:wrapcheck // preserve the sealed request refusal
	}
	if err != nil {
		return fmt.Errorf("merge owner approval: %w", err)
	}
	return nil
}
