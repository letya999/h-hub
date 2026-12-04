package svc

// request.go: the delivery half of the owner-request pair (phase 10).
// channel-hub renders a request (buttons or numbered text), routes
// the reply back to tool-hub and closes the pair on retraction. The
// request's meaning and lifecycle belong to tool-hub — the link row
// here is routing data with a deadline, not a second state machine.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	credv1 "github.com/letya999/h-hub/contracts/cred/v1"
	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
)

// requestOps is the request path's method set — delivery, links and
// answer routing live on it so Server stays under the method cap;
// binding resolution rides commandOps' resolveExternal (rule 3).
type requestOps struct{ *Server }

// reqTarget is where one request lands: mock binds on the external
// handle, telegram on the (chat, topic) conversation key.
type reqTarget struct {
	channel, external, chat, topic string
	principal                      credv1.Principal
}

// deliverRequest admits one owner request: resolves its channel
// target, verifies the addressee's binding when an external handle
// is known, and queues the delivery with the link that routes the
// reply.
func (o *requestOps) deliverRequest(ctx context.Context, r cv1.DeliverRequestReq) (cv1.DeliverRequestResp, error) {
	if err := validDeliver(r); err != nil {
		return cv1.DeliverRequestResp{}, err
	}
	t, err := o.requestTarget(ctx, r)
	if err != nil {
		return cv1.DeliverRequestResp{}, err
	}
	t, space, err := credentialTarget(t, r, o.deps.TG != nil)
	if err != nil {
		return cv1.DeliverRequestResp{}, err
	}
	if err := o.verifyAddressee(ctx, t, r.Owner, space); err != nil {
		return cv1.DeliverRequestResp{}, err
	}
	if r.Kind == cv1.CredentialFormKind && t.channel == "telegram" {
		t.principal, err = registerCredentialPrincipal(ctx, o.db, r.Owner, space, t)
		if err != nil {
			return cv1.DeliverRequestResp{}, err
		}
	}
	return o.commitRequestDelivery(ctx, t, r)
}

func (o *requestOps) commitRequestDelivery(ctx context.Context, t reqTarget, r cv1.DeliverRequestReq) (cv1.DeliverRequestResp, error) {
	id, err := randomID("d-")
	if err != nil {
		return cv1.DeliverRequestResp{}, err
	}
	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return cv1.DeliverRequestResp{}, fmt.Errorf("request begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is harmless
	if existing, err := o.prepareFormDelivery(ctx, tx, t, &r); existing != "" || err != nil {
		return cv1.DeliverRequestResp{Delivery: existing}, err
	}
	if t.channel == "telegram" && r.Kind == orv1.KindApproval && len(r.Options) == 2 {
		lang := locale.FromText(r.Prompt, locale.EN)
		r.Options = []string{locale.T(lang, "channel.request-yes"), locale.T(lang, "channel.request-no")}
	}
	if err := o.insertRequestDelivery(ctx, tx, id, t, requestText(r, t.channel)); err != nil {
		return cv1.DeliverRequestResp{}, err
	}
	if err := insertRequestLink(ctx, tx, id, t, r); err != nil {
		return cv1.DeliverRequestResp{}, err
	}
	if err := tx.Commit(); err != nil {
		return cv1.DeliverRequestResp{}, fmt.Errorf("request commit: %w", err)
	}
	return cv1.DeliverRequestResp{Delivery: id}, nil
}

// validDeliver enforces the contract-level shape a delivery needs.
func validDeliver(r cv1.DeliverRequestReq) error {
	if err := herrors.Require(r.Request != "" && r.Owner != "" && r.Prompt != "" &&
		r.Deadline > 0, "err.invalid-arg"); err != nil {
		return err //nolint:wrapcheck // shared error form
	}
	if !validRequestPayload(r) {
		return herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	return nil
}

func validRequestPayload(r cv1.DeliverRequestReq) bool {
	switch r.Kind {
	case cv1.CredentialFormKind:
		return validCredentialForm(r)
	case cv1.BrowserPairingKind:
		return validPairingPrompt(r)
	case cv1.FirstAccountReviewKind:
		return validFirstAccountPrompt(r)
	case orv1.KindQuestion, orv1.KindChoice, orv1.KindApproval:
		return r.Form == nil && r.OAuth == nil && r.Pairing == nil && r.AccountReview == nil
	default:
		return false
	}
}

// verifyAddressee proves the delivery targets the request's owner:
// where the target names an external handle, its identity binding
// must resolve to the owner. A conversation-resolved telegram
// target names no handle — the answerer is verified on reply.
func (o *requestOps) verifyAddressee(ctx context.Context, t reqTarget, owner, space string) error {
	if t.external == "" {
		return nil
	}
	resolved, err := (&commandOps{o.Server}).resolveExternal(ctx, t.channel, t.external)
	if err != nil {
		return err
	}
	if !auth.CanAct(auth.Scope{Owner: resolved.Owner}, auth.Scope{Owner: owner}) || space != "" && resolved.Space != space {
		return herrors.New(herrors.CodeForbidden, "err.request-addressee")
	}
	return nil
}

// requestTarget resolves where the request is delivered: the
// conversation key first, then the explicit channel address.
func (o *requestOps) requestTarget(ctx context.Context, r cv1.DeliverRequestReq) (reqTarget, error) {
	if r.Conversation != "" {
		if t, ok, err := o.convTarget(ctx, r.Conversation); err != nil || ok {
			return t, err
		}
	}
	if r.Channel == "mock" && r.External != "" {
		return reqTarget{channel: "mock", external: r.External}, nil
	}
	if r.Channel == "telegram" && r.Chat != "" {
		return reqTarget{channel: "telegram", external: r.External,
			chat: r.Chat, topic: r.Topic}, nil
	}
	return reqTarget{}, herrors.New(herrors.CodeNotFound, "err.request-target")
}

// convTarget maps a conversation id to its channel address; not
// found is ok=false so explicit addressing still applies.
func (o *requestOps) convTarget(ctx context.Context, conv string) (reqTarget, bool, error) {
	res, err := channelConversation(o.Server, ctx, tv1.ChannelConversationReq{Conversation: conv})
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return reqTarget{}, false, nil
	}
	if err != nil {
		return reqTarget{}, false, err
	}
	if res.Channel == "mock" {
		return reqTarget{channel: res.Channel, external: res.Peer}, true, nil
	}
	return reqTarget{channel: res.Channel, chat: res.Peer, topic: res.Topic}, true, nil
}

// requestText adds a numbered list only on channels without buttons.
func requestText(r cv1.DeliverRequestReq, channel string) string {
	if channel == "telegram" || r.Kind == orv1.KindQuestion || len(r.Options) == 0 {
		return r.Prompt
	}
	if r.Kind == cv1.CredentialFormKind && len(r.Options) == 2 {
		return r.Prompt + "\n\n" + r.Options[1]
	}
	var b strings.Builder
	b.WriteString(r.Prompt)
	for i, o := range r.Options {
		fmt.Fprintf(&b, "\n%d. %s", i+1, o)
	}
	return b.String()
}

// insertRequestDelivery queues the delivery row and its machine in
// the caller's transaction — the same pair enqueueDelivery writes
// for intake answers.
func (o *requestOps) insertRequestDelivery(ctx context.Context, tx *sql.Tx,
	id string, t reqTarget, body string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO deliveries
		(id,external_id,kind,body,channel,chat_id,topic,intake_id)
		VALUES($1,$2,'request',$3,$4,$5,$6,'')`,
		id, t.external, body, t.channel, t.chat, t.topic); err != nil {
		return fmt.Errorf("request delivery insert: %w", err)
	}
	if err := o.delivery.Create(ctx, tx, clock{o.deps.Now},
		fsm.CreateReq{ID: id, Initial: "queued", Actor: "channel-hub"}); err != nil {
		return fmt.Errorf("request delivery create: %w", err)
	}
	if err := o.delivery.Transition(ctx, tx, fsm.Request{ID: id, Event: "send",
		Actor:   "channel-hub",
		Effects: []fsm.Effect{{Topic: "send", Payload: []byte(id)}}}, nil); err != nil {
		return fmt.Errorf("request delivery send: %w", err)
	}
	return nil
}

// insertRequestLink records the exact delivery that can receive the answer.
func insertRequestLink(ctx context.Context, tx *sql.Tx,
	deliveryID string, t reqTarget, r cv1.DeliverRequestReq) error {
	opts, err := json.Marshal(r.Options)
	if err != nil {
		return fmt.Errorf("link options: %w", err)
	}
	credentialRequest, credentialSpace := "", ""
	if r.Pairing != nil || r.AccountReview != nil {
		credentialRequest, credentialSpace = r.Form.Request, r.Form.Space
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO request_links
		(request_id,delivery_id,channel,external_id,chat_id,topic,owner,options,deadline_at,browser_request,browser_space)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,to_timestamp($9),$10,$11)`,
		r.Request, deliveryID, t.channel, t.external, t.chat, t.topic,
		r.Owner, opts, r.Deadline, credentialRequest, credentialSpace); err != nil {
		return fmt.Errorf("link insert: %w", err)
	}
	return nil
}

// retractRequest closes the pair's channel side: the link expires
// at once and a delivery still in flight retires on its timeout
// edge — never left hanging (sys.seam-onesided).
func (o *requestOps) retractRequest(ctx context.Context, r cv1.RetractRequestReq) (cv1.RetractRequestResp, error) {
	if err := herrors.Require(r.Request != "", "err.invalid-arg"); err != nil {
		return cv1.RetractRequestResp{}, err //nolint:wrapcheck // shared error form
	}
	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return cv1.RetractRequestResp{}, fmt.Errorf("retract begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is harmless
	var delivery string
	err = tx.QueryRowContext(ctx, `UPDATE request_links SET deadline_at=LEAST(deadline_at,now())
		WHERE request_id=$1
		RETURNING delivery_id`, r.Request).Scan(&delivery)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return cv1.RetractRequestResp{}, fmt.Errorf("retract link: %w", err)
	}
	if err := o.retireDelivery(ctx, tx, delivery); err != nil {
		return cv1.RetractRequestResp{}, err
	}
	if err := enqueueKeyboardRemoval(ctx, tx, delivery); err != nil {
		return cv1.RetractRequestResp{}, err
	}
	if err := tx.Commit(); err != nil {
		return cv1.RetractRequestResp{}, fmt.Errorf("retract commit: %w", err)
	}
	return cv1.RetractRequestResp{OK: true}, nil
}

// retireDelivery lands a non-final request delivery on its timeout
// edge inside the retract transaction — never left hanging.
func (o *requestOps) retireDelivery(ctx context.Context, tx *sql.Tx, id string) error {
	if id == "" {
		return nil
	}
	var state string
	if err := tx.QueryRowContext(ctx, `SELECT state FROM fsm.machines
		WHERE kind='delivery' AND id=$1 FOR UPDATE`, id).Scan(&state); err != nil {
		return fmt.Errorf("retract delivery: %w", err)
	}
	if o.delivery.Terminal(state) {
		return nil
	}
	if err := o.delivery.Transition(ctx, tx, fsm.Request{
		ID: id, Event: "timeout", Actor: "channel-hub"}, nil); err != nil {
		return fmt.Errorf("retract retire: %w", err)
	}
	return nil
}

type linkRow struct {
	request, owner                     string
	open                               bool
	prompt                             string
	credentialRequest, credentialSpace string
	deadline                           int64
}

type replyReceipt struct {
	Request string `json:"request"`
	Choice  int    `json:"choice"`
	ReplyTo int64  `json:"reply_to"`
}

// tryAnswer looks up the original delivery, even if its request is closed.
func (o *requestOps) tryAnswer(ctx context.Context, r inputRow) (bool, error) {
	var receipt replyReceipt
	if r.payload != "" {
		if err := json.Unmarshal([]byte(r.payload), &receipt); err != nil {
			return false, fmt.Errorf("reply receipt: %w", err)
		}
	}
	if receipt.ReplyTo <= 0 {
		return o.unmatchedAnswer(ctx, r)
	}
	l, err := o.replyLink(ctx, r, receipt.ReplyTo)
	if errors.Is(err, sql.ErrNoRows) {
		return o.unmatchedAnswer(ctx, r)
	}
	if err != nil {
		return false, fmt.Errorf("reply link: %w", err)
	}
	return true, o.answerReceipt(ctx, r, l, receipt)
}

func (o *requestOps) unmatchedAnswer(ctx context.Context, r inputRow) (bool, error) {
	if r.kind == "answer" || (r.channel == "mock" && r.payload != "") {
		return true, o.refuseClosed(ctx, r, linkRow{}.language(r))
	}
	return false, nil
}

func (o *requestOps) answerReceipt(ctx context.Context, r inputRow, l linkRow, receipt replyReceipt) error {
	if r.kind == "answer" && receipt.Request != l.request {
		return o.refuseClosed(ctx, r, l.language(r))
	}
	resolved, err := (&commandOps{o.Server}).resolveExternal(ctx, r.channel, r.external)
	if err != nil {
		return err
	}
	if !auth.CanAct(auth.Scope{Owner: resolved.Owner}, auth.Scope{Owner: l.owner}) {
		return o.refuseClosed(ctx, r, r.telegramLanguage())
	}
	if l.credentialRequest != "" {
		return o.answerCredentialPrompt(ctx, r, l, resolved.Space, receipt.Choice)
	}
	raw := r.body
	if r.kind == "answer" {
		raw = strconv.Itoa(receipt.Choice)
	}
	return o.answerLink(ctx, r, l, raw)
}

func (o *requestOps) replyLink(ctx context.Context, r inputRow, receipt int64) (linkRow, error) {
	var l linkRow
	query := `SELECT request_id,owner,(answered_at IS NULL AND deadline_at > $1),m.body,
		browser_request,browser_space,extract(epoch FROM deadline_at)::bigint
		FROM request_links l JOIN mock_outbox m ON m.delivery_id=l.delivery_id
		WHERE l.channel='mock' AND l.external_id=$2 AND m.external_id=$2 AND m.seq=$3
		AND l.request_id NOT LIKE 'form-%'`
	args := []any{o.now(), r.external, receipt}
	if r.channel == "telegram" {
		query = `SELECT request_id,owner,(answered_at IS NULL AND deadline_at > $1),d.body,
			browser_request,browser_space,extract(epoch FROM deadline_at)::bigint
			FROM request_links l JOIN deliveries d ON d.id=l.delivery_id
			WHERE l.channel='telegram' AND l.chat_id=$2 AND l.topic=$4 AND d.telegram_message_id=$3
			AND l.request_id NOT LIKE 'form-%'`
		args = []any{o.now(), r.chat, receipt, r.topic}
	}
	err := o.db.QueryRowContext(ctx, query, args...).Scan(&l.request, &l.owner, &l.open, &l.prompt,
		&l.credentialRequest, &l.credentialSpace, &l.deadline)
	if err != nil {
		return l, fmt.Errorf("delivery receipt: %w", err)
	}
	return l, nil
}

// refuseClosed completes the intake with the closed-request notice.
func (o *requestOps) refuseClosed(ctx context.Context, r inputRow, lang locale.Lang) error {
	return o.completeText(ctx, r, locale.T(lang, "channel.request-closed"),
		"channel.phase.refused")
}

// answerLink forwards one answer to tool-hub and completes the
// intake with the outcome's localized notice. The link is marked
// only on an accepted answer — a refused one keeps the request open
// or closes it with the request itself.
func (o *requestOps) answerLink(ctx context.Context, r inputRow, l linkRow, raw string) error {
	lang := l.language(r)
	if !l.open {
		return o.refuseClosed(ctx, r, lang)
	}
	client, err := o.ownerreqClient(ctx)
	if err != nil {
		return err
	}
	res, err := client.AnswerRequest(ctx, orv1.AnswerReq{
		Request: l.request, Channel: r.channel, External: r.external, Answer: raw})
	if err == nil {
		if r.channel == "telegram" && res.State == "denied" {
			return o.completeAnswer(ctx, r, l, "channel.request-denied")
		}
		return o.completeAnswer(ctx, r, l, "channel.request-accepted")
	}
	switch herrors.CodeOf(err) {
	case herrors.CodeInvalid:
		return o.completeText(ctx, r, locale.T(lang, "channel.request-invalid"),
			"channel.phase.refused")
	case herrors.CodeConflict, herrors.CodeForbidden:
		return o.completeText(ctx, r, locale.T(lang, "channel.request-closed"),
			"channel.phase.refused")
	default:
		return fmt.Errorf("answer request: %w", err)
	}
}

// completeAnswer marks the link answered and completes the intake
// with the accepted notice in one transaction.
func (o *requestOps) completeAnswer(ctx context.Context, r inputRow, l linkRow, key string) error {
	parts := renderAnswer(r.channel, locale.T(l.language(r), key))
	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("answer begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // rollback after commit is harmless
	hook := func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		if _, err := tx.ExecContext(ctx, `UPDATE request_links SET answered_at=now()
			WHERE request_id=$1`, l.request); err != nil {
			return fmt.Errorf("link answer: %w", err)
		}
		return enqueueDeliveries(ctx, o.Server, tx, r, parts)
	}
	if err := o.intake.Transition(ctx, tx, fsm.Request{ID: r.id, Event: "complete",
		Actor: "channel-hub"}, hook); err != nil {
		return fmt.Errorf("answer intake: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("answer commit: %w", err)
	}
	return nil
}

func (l linkRow) language(r inputRow) locale.Lang {
	if r.channel == "telegram" {
		return locale.FromText(l.prompt, r.telegramLanguage())
	}
	return locale.EN
}

// ownerreqClient builds a tool-hub client with a service token.
func (o *requestOps) ownerreqClient(ctx context.Context) (*orv1.Client, error) {
	token, err := serviceToken(ctx, o.Server, "tool-hub")
	if err != nil {
		return nil, err
	}
	return &orv1.Client{T: orv1.HTTP{C: httpapi.NewClient(o.deps.ToolURL, token)}}, nil
}
