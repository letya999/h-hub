package svc

import (
	"context"
	"database/sql"
	"fmt"
)

func enqueueKeyboardRemoval(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO fsm.outbox(kind,machine_id,topic,payload)
		SELECT 'delivery',d.id,'tg-close-request',convert_to(d.id,'UTF8')
		FROM deliveries d JOIN request_links l ON l.delivery_id=d.id
		WHERE d.id=$1 AND d.channel='telegram' AND d.telegram_message_id>0
		AND jsonb_array_length(COALESCE(NULLIF(l.options,'null'::jsonb),'[]'::jsonb))>0
		AND NOT EXISTS (SELECT 1 FROM fsm.outbox
			WHERE kind='delivery' AND machine_id=d.id AND topic='tg-close-request')`, id)
	if err != nil {
		return fmt.Errorf("queue removal of request buttons: %w", err)
	}
	return nil
}

func (ad *tgAdapter) closeRequestKeyboard(ctx context.Context, id string) error {
	var chat string
	var message int64
	if err := ad.s.db.QueryRowContext(ctx, `SELECT chat_id,telegram_message_id FROM deliveries
		WHERE id=$1 AND channel='telegram' AND kind='request'`, id).Scan(&chat, &message); err != nil {
		return fmt.Errorf("read closed request delivery: %w", err)
	}
	token, peer, err := ad.chatCredentials(ctx, chat)
	if err != nil {
		return err
	}
	return ad.api.clearRequestKeyboard(ctx, token, peer, message)
}
