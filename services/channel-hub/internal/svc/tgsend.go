package svc

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	credv1 "github.com/letya999/h-hub/contracts/cred/v1"
	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/locale"
)

// tgMaxPhoto bounds a staged photo; base64 inflates ~4/3 and the
// httpapi body cap is 1 MiB, so the raw ceiling stays under it.
const tgMaxPhoto = 512 << 10

// tgStatusThrottle is the provider edit budget (blueprint: one edit
// per five seconds).
const tgStatusThrottle = 5 * time.Second

type tgPayload struct {
	MessageID int64  `json:"message_id"`
	FileID    string `json:"file_id"`
	FileSize  int64  `json:"file_size"`
	Language  string `json:"language"`
}

func tgPayloadOf(raw string) tgPayload {
	var p tgPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return tgPayload{}
	}
	return p
}

func telegramLanguage(code string) locale.Lang {
	return locale.FromCode(code)
}

func (r inputRow) telegramLanguage() locale.Lang {
	return locale.FromText(r.body, telegramLanguage(tgPayloadOf(r.payload).Language))
}

// tgToken fetches the live bot token for a provider call — same
// lease path the poller uses.
func (ad *tgAdapter) tgToken(ctx context.Context) (string, error) {
	c, err := ad.s.brokerClient(ctx, nil)
	if err != nil {
		return "", err
	}
	res, err := c.Acquire(ctx, credv1.AcquireReq{Ref: telegramTokenRef})
	if err != nil {
		return "", fmt.Errorf("acquire token: %w", err)
	}
	v := res.Fields["value"]
	if v == "" {
		return "", fmt.Errorf("acquire token: empty credential")
	}
	return v, nil
}

func (ad *tgAdapter) chatCredentials(ctx context.Context, id string) (string, int64, error) {
	chat, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return "", 0, fmt.Errorf("tg chat %q: %w", id, err)
	}
	tok, err := ad.tgToken(ctx)
	return tok, chat, err
}

// sendTelegram records a fresh post before calling Telegram. Only
// edits of a known message can be replayed after losing the response.
func (ad *tgAdapter) sendTelegram(ctx context.Context, id string) (bool, error) {
	tx, err := ad.s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("tg send begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is harmless
	d, err := lockTelegramDelivery(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if ad.s.delivery.Terminal(d.state) || d.state == "posting" {
		return true, nil
	}
	if d.state != "sending" {
		return false, herrors.New(herrors.CodeConflict, "err.machine-state")
	}
	skip, err := d.statusTarget(ctx, tx)
	if err != nil {
		return false, err
	}
	if skip {
		err := ad.commitDelivery(ctx, tx, id, "ack")
		return err == nil, err
	}
	tok, chat, err := ad.chatCredentials(ctx, d.chat)
	if err != nil {
		return false, err
	}
	if d.messageID > 0 {
		return ad.finishTelegram(ctx, tx, tok, d, chat)
	}
	if err := ad.commitDelivery(ctx, tx, id, "post"); err != nil {
		return false, err
	}
	return ad.postTelegram(ctx, id, tok, chat)
}

func (ad *tgAdapter) postTelegram(ctx context.Context, id, tok string, chat int64) (bool, error) {
	tx, err := ad.s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("tg post begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is harmless
	d, err := lockTelegramDelivery(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if ad.s.delivery.Terminal(d.state) {
		return true, nil
	}
	if d.state != "posting" {
		return false, herrors.New(herrors.CodeConflict, "err.machine-state")
	}
	skip, err := d.statusTarget(ctx, tx)
	if err != nil {
		return false, err
	}
	if skip {
		err := ad.commitDelivery(ctx, tx, id, "ack")
		return err == nil, err
	}
	return ad.finishTelegram(ctx, tx, tok, d, chat)
}

func (ad *tgAdapter) finishTelegram(ctx context.Context, tx *sql.Tx, tok string, d deliveryRow, chat int64) (bool, error) {
	if err := ad.tgSendByKind(ctx, tx, tok, d, chat); err != nil {
		return false, err
	}
	err := ad.commitDelivery(ctx, tx, d.id, "ack")
	return err == nil, err
}

func (ad *tgAdapter) commitDelivery(ctx context.Context, tx *sql.Tx, id, event string) error {
	if err := ad.s.delivery.Transition(ctx, tx, fsm.Request{
		ID: id, Event: event, Actor: "telegram", At: ad.s.now()}, nil); err != nil {
		return fmt.Errorf("tg delivery %s: %w", event, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("tg delivery commit: %w", err)
	}
	return nil
}

type deliveryRow struct {
	state, id, kind, body, chat, topic, intake string
	progress                                   bool
	messageID                                  int64
}

func lockTelegramDelivery(ctx context.Context, tx *sql.Tx, id string) (deliveryRow, error) {
	var d deliveryRow
	err := tx.QueryRowContext(ctx, `SELECT m.state, d.id, d.kind, d.body, d.chat_id, d.topic, d.intake_id, d.progress
		FROM fsm.machines m JOIN deliveries d ON d.id=m.id
		WHERE m.kind='delivery' AND m.id=$1 FOR UPDATE OF m`, id).
		Scan(&d.state, &d.id, &d.kind, &d.body, &d.chat, &d.topic, &d.intake, &d.progress)
	if err != nil {
		return d, fmt.Errorf("tg delivery read: %w", err)
	}
	return d, nil
}

// tgSendByKind performs the provider call for one delivery. A status
// delivery edits the already-posted phase message when the intake
// has one; a request delivery posts its prompt under an inline
// keyboard whose buttons carry the answer index.
func (ad *tgAdapter) tgSendByKind(ctx context.Context, tx *sql.Tx, tok string, d deliveryRow, chat int64) error {
	switch d.kind {
	case "status", "answer":
		return ad.tgSendStatus(ctx, tx, tok, d, chat)
	case "request":
		return ad.tgSendRequest(ctx, tx, tok, d, chat)
	}
	_, err := ad.api.sendMessage(ctx, tok, chat, d.topic, d.body)
	return err
}

// tgSendRequest posts one owner request with its option buttons; a
// question has no options and arrives as plain text — the link still
// routes the typed reply.
func (ad *tgAdapter) tgSendRequest(ctx context.Context, tx *sql.Tx, tok string, d deliveryRow, chat int64) error {
	var (
		requestID, credentialRequest string
		opts                         []byte
	)
	err := tx.QueryRowContext(ctx, `SELECT request_id,options,browser_request FROM request_links
		WHERE delivery_id=$1`, d.id).Scan(&requestID, &opts, &credentialRequest)
	if err != nil {
		return fmt.Errorf("tg request link: %w", err)
	}
	var options []string
	if err := json.Unmarshal(opts, &options); err != nil {
		return fmt.Errorf("tg request options: %w", err)
	}
	var formURL string
	if strings.HasPrefix(requestID, cv1.CredentialFormPrefix) && len(options) == 2 {
		options, formURL = options[:1], options[1]
	}
	text := d.body
	if id, ok := strings.CutPrefix(requestID, cv1.BrowserPairingPrefix); ok && credentialRequest != "" {
		text = locale.T(locale.FromText(d.body, locale.EN), "form.pair-code", "code", (credv1.BrowserPairing{ID: id}).Code())
	}
	receipt, err := ad.api.sendRequest(ctx, tok, tgRequestMsg{
		Chat: chat, Topic: d.topic, Text: text,
		RequestID: requestID, Options: options, FormURL: formURL})
	if err != nil {
		return err
	}
	if receipt <= 0 {
		return fmt.Errorf("telegram request receipt is missing")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE deliveries SET telegram_message_id=$2 WHERE id=$1`,
		d.id, receipt); err != nil {
		return fmt.Errorf("telegram request receipt: %w", err)
	}
	return nil
}

// statusTarget serializes progress and the final edit against the intake.
func (d *deliveryRow) statusTarget(ctx context.Context, tx *sql.Tx) (bool, error) {
	if d.kind != "status" && d.kind != "answer" {
		return false, nil
	}
	waiting, err := lockWaitingIntake(ctx, tx, d.intake)
	if err != nil {
		return false, err
	}
	if d.progress && !waiting {
		return true, nil
	}
	err = tx.QueryRowContext(ctx,
		`SELECT message_id FROM tg_status WHERE intake_id=$1`, d.intake).Scan(&d.messageID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("tg status read: %w", err)
	}
	return false, nil
}

func (ad *tgAdapter) tgSendStatus(ctx context.Context, tx *sql.Tx, tok string, d deliveryRow, chat int64) error {
	msg := d.messageID
	var err error
	if msg <= 0 {
		msg, err = ad.api.sendMessage(ctx, tok, chat, d.topic, d.body)
	} else {
		err = ad.api.editMessageText(ctx, tok, chat, msg, d.body)
	}
	if err != nil {
		return err
	}
	if msg <= 0 {
		return fmt.Errorf("telegram status receipt is missing")
	}
	phase := ""
	if d.kind == "status" {
		phase = d.body
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO tg_status(intake_id,message_id,phase,updated_at) VALUES($1,$2,$3,$4)
		 ON CONFLICT(intake_id) DO UPDATE SET message_id=$2, phase=$3, updated_at=$4`,
		d.intake, msg, phase, ad.s.now()); err != nil {
		return fmt.Errorf("tg status write: %w", err)
	}
	return nil
}

func lockWaitingIntake(ctx context.Context, tx *sql.Tx, intake string) (bool, error) {
	var state string
	if err := tx.QueryRowContext(ctx, `SELECT state FROM fsm.machines
		WHERE kind='intake' AND id=$1 FOR UPDATE`, intake).Scan(&state); err != nil {
		return false, fmt.Errorf("tg intake state: %w", err)
	}
	return state == "waiting", nil
}

// Intermediate edits share the intake lock with the final delivery.
func (ad *tgAdapter) tgStatusPass(ctx context.Context, r inputRow, phaseKey string) error {
	tx, err := ad.s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("tg progress begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is harmless
	waiting, err := lockWaitingIntake(ctx, tx, r.id)
	if err != nil || !waiting {
		return err
	}
	text := locale.T(r.telegramLanguage(), phaseKey)
	now := ad.s.now()
	var msg int64
	err = tx.QueryRowContext(ctx, `SELECT message_id FROM tg_status
		WHERE intake_id=$1 AND phase<>$2 AND updated_at<=$3`, r.id, text,
		now.Add(-tgStatusThrottle)).Scan(&msg)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("tg progress read: %w", err)
	}
	tok, chat, err := ad.chatCredentials(ctx, r.chat)
	if err != nil {
		return err
	}
	if err := ad.api.editMessageText(ctx, tok, chat, msg, text); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE tg_status SET phase=$2, updated_at=$3 WHERE intake_id=$1`,
		r.id, text, now); err != nil {
		return fmt.Errorf("tg progress write: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("tg progress commit: %w", err)
	}
	return nil
}

// tgDelete removes the provider-side copy of a secret-looking
// message; the intake row keeps only the fact it was intercepted.
func (ad *tgAdapter) tgDelete(ctx context.Context, intakeID string) (bool, error) {
	r, err := inputOf(ctx, ad.s, intakeID)
	if err != nil {
		return false, err
	}
	tok, chat, err := ad.chatCredentials(ctx, r.chat)
	if err != nil {
		return false, err
	}
	p := tgPayloadOf(r.payload)
	if err := ad.api.deleteMessage(ctx, tok, chat, p.MessageID); err != nil {
		return false, err
	}
	return true, nil
}

// tgPhoto is the slow part of a photo intake: resolve the file, stage
// the bytes and admit the job — all inside the effect, never the
// polling loop.
func (ad *tgAdapter) tgPhoto(ctx context.Context, intakeID string) (bool, error) {
	r, err := inputOf(ctx, ad.s, intakeID)
	if err != nil {
		return false, err
	}
	if r.state != "processing" {
		return true, nil
	}
	p := tgPayloadOf(r.payload)
	if p.FileID == "" {
		return true, ad.s.completeText(ctx, r, locale.T(locale.EN, "channel.photo-no-vision"),
			"channel.phase.refused")
	}
	tok, err := ad.tgToken(ctx)
	if err != nil {
		return false, err
	}
	if p.FileSize > tgMaxPhoto {
		return true, ad.s.completeText(ctx, r, locale.T(locale.EN, "channel.photo-too-big"),
			"channel.phase.refused")
	}
	path, err := ad.api.filePath(ctx, tok, p.FileID)
	if err != nil {
		return false, err
	}
	data, err := ad.api.download(ctx, tok, path, tgMaxPhoto)
	if err != nil {
		return false, err
	}
	client, resolved, err := ad.s.taskClient(ctx, r.channel, r.external)
	if err != nil {
		return false, err
	}
	conv, err := channelConversation(ad.s, ctx, conversationAddress(r))
	if err != nil {
		return false, err
	}
	input := r.body
	if input == "" {
		input = "photo"
	}
	job, err := client.CreateJob(ctx, tv1.CreateJobReq{
		Space: resolved.Space, Conversation: conv.Conversation, Input: input, Idem: r.id,
		Attachments: []tv1.Attachment{
			{Mime: "image/jpeg", Data: base64.StdEncoding.EncodeToString(data)}}})
	if err != nil {
		return false, fmt.Errorf("create job: %w", err)
	}
	return true, ad.s.waitJob(ctx, r, job.ID)
}
