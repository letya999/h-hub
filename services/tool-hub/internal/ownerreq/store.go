package ownerreq

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	"time"

	tv1 "github.com/letya999/h-hub/contracts/task/v1"
)

type request struct {
	id, owner, space, channel, external string
	chat, topic, conv, job, run         string
	kind, prompt, answer                string
	options                             []string
	state                               string
	deadline                            time.Time
	turn                                tv1.RequestTurnResp
	action                              string
	actionResult                        string
	usedAt                              sql.NullTime
}

func insert(ctx context.Context, tx *sql.Tx, r request) error {
	opts, err := json.Marshal(r.options)
	if err != nil {
		return fmt.Errorf("options marshal: %w", err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO owner_requests
		(id,owner,space,channel,external_id,chat_id,topic,conversation,
		 job,run,kind,prompt,options,action_key) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		r.id, r.owner, r.space, r.channel, r.external, r.chat, r.topic,
		r.conv, r.job, r.run, r.kind, r.prompt, opts, r.action)
	if err != nil {
		return fmt.Errorf("request insert: %w", err)
	}
	return nil
}

func (s *Server) load(ctx context.Context, id string) (request, error) {
	var r request
	var opts []byte
	var deadline sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT q.id,q.owner,q.space,q.channel,
		q.external_id,q.chat_id,q.topic,q.conversation,q.job,q.run,q.kind,
		q.prompt,q.options,q.answer,m.state,m.deadline_at,q.action_key,q.action_result,q.action_used_at FROM owner_requests q
		JOIN fsm.machines m ON m.kind='owner_request' AND m.id=q.id
		WHERE q.id=$1`, id).Scan(&r.id, &r.owner, &r.space, &r.channel,
		&r.external, &r.chat, &r.topic, &r.conv, &r.job, &r.run, &r.kind,
		&r.prompt, &opts, &r.answer, &r.state, &deadline, &r.action, &r.actionResult, &r.usedAt)
	if err == sql.ErrNoRows {
		return r, orv1.RequestNotFound() //nolint:wrapcheck // preserve the owner request refusal
	}
	if err != nil {
		return r, fmt.Errorf("request read: %w", err)
	}
	if err := json.Unmarshal(opts, &r.options); err != nil {
		return r, fmt.Errorf("request options: %w", err)
	}
	r.deadline = deadline.Time
	return r, nil
}

func recordAnswer(ctx context.Context, tx *sql.Tx, id, answer, by string) error {
	_, err := tx.ExecContext(ctx, `UPDATE owner_requests
		SET answer=$2, answered_by=$3, action_used_at=CASE
		WHEN $2='yes' AND starts_with(action_key,$4) THEN now() ELSE action_used_at END
		WHERE id=$1`, id, answer, by, durablePrefix)
	if err != nil {
		return fmt.Errorf("request answer: %w", err)
	}
	return nil
}

func (s *Server) setDelivery(ctx context.Context, id, delivery string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE owner_requests SET delivery_id=$2 WHERE id=$1`, id, delivery)
	if err != nil {
		return fmt.Errorf("request delivery: %w", err)
	}
	return nil
}
