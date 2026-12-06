//go:build hhubdb

package svc

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	credv1 "github.com/letya999/h-hub/contracts/cred/v1"
	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/testkit"
)

type telegramReplyCall struct {
	method, text string
	messageID    int64
	threadID     int64
}

func TestMockDeliversAnOwnerBoundLoopbackForm(t *testing.T) {
	t.Parallel()
	const invariant = "adr.mock-credential-form.private-origin"
	testkit.Req(t, invariant)
	db, key := schemaDB(t)
	bind := credv1.ConnectorBinding{Request: "req-mock-form-proof", Owner: "mock-owner", Space: "mock-space",
		Recipe: "remote:fixture@1", Scope: "fixture-scope", Fields: "api_key"}
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got credv1.OpenConnectorFormReq
		if r.URL.Path != "/v1/OpenConnectorForm" || json.NewDecoder(r.Body).Decode(&got) != nil ||
			!got.Loopback || got.Principal != "" || got.Binding != bind {
			t.Error("mock requested the wrong form or tried to acquire a Telegram token")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		httpapi.WriteJSON(w, credv1.OpenConnectorFormResp{State: "open", BrowserTicket: "fixture-ticket"})
	}))
	t.Cleanup(broker.Close)
	s := New("channel-hub", db, Deps{IdentityURL: idStub(t).URL, BrokerURL: broker.URL, SelfKey: key,
		FormOrigin: "http://127.0.0.1:18719", Now: time.Now})
	request := cv1.DeliverRequestReq{Request: cv1.CredentialFormPrefix + bind.Request, Owner: bind.Owner,
		Channel: "mock", External: "mock-form-owner", Kind: cv1.CredentialFormKind, Prompt: "Enter the credential.",
		Deadline: s.now().Add(time.Minute).Unix(), Form: &bind}
	ops := &requestOps{s}
	wrong := bind
	wrong.Space = "different-space"
	request.Form = &wrong
	_, err := ops.deliverRequest(t.Context(), request)
	testkit.Deny(t, invariant, herrors.CodeOf(err) == herrors.CodeForbidden)
	request.Form = &bind
	delivered, err := ops.deliverRequest(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := s.send(t.Context(), delivered.Delivery); err != nil || !done {
		t.Fatalf("mock form delivery: %v %v", done, err)
	}
	var link string
	if err := db.QueryRowContext(t.Context(), `SELECT body FROM mock_outbox WHERE external_id=$1 AND delivery_id=$2`,
		request.External, delivered.Delivery).Scan(&link); err != nil || !strings.HasSuffix(link, "#fixture-ticket") {
		t.Fatalf("approved link did not arrive at the private mock address: %v", err)
	}
	s.deps.FormOrigin = "https://chat.example.test"
	bind.Request = "req-public-form-proof"
	request.Request = cv1.CredentialFormPrefix + bind.Request
	if _, err := ops.deliverRequest(t.Context(), request); herrors.CodeOf(err) != herrors.CodeForbidden {
		t.Fatalf("mock unexpectedly opened a public form: %v", err)
	}
}

func TestTelegramClosesOneLocalizedApprovalKeyboard(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	calls := make(chan telegramReplyCall, 3)
	s := telegramReplyServer(t, calls)
	o := &requestOps{s}
	prompt := locale.T(locale.RU, "tool.connector-approval", "target", "clock", "recipe", "operator:time@1")
	req := cv1.DeliverRequestReq{Request: "req-time", Owner: "owner", Kind: orv1.KindApproval, Prompt: prompt,
		Options: []string{"yes", "no"}, Deadline: s.now().Add(time.Minute).Unix(), Channel: "telegram", Chat: "81"}
	delivery, err := o.deliverRequest(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := s.send(ctx, delivery.Delivery); !done || err != nil {
		t.Fatalf("approval delivery finished=%v, err=%v", done, err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE request_links SET answered_at=now() WHERE request_id=$1`, req.Request); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := o.retractRequest(ctx, cv1.RetractRequestReq{Request: req.Request}); err != nil {
			t.Fatal(err)
		}
	}
	assertOneKeyboardRemoval(t, s, delivery.Delivery)
	assertTelegramCalls(t, calls, []telegramReplyCall{
		{method: "sendMessage", text: prompt},
		{method: "editMessageReplyMarkup", messageID: 71},
	})
	var labels string
	if err := s.db.QueryRowContext(ctx, `SELECT options::text FROM request_links WHERE request_id=$1`, req.Request).Scan(&labels); err != nil ||
		labels != `["Да", "Нет"]` {
		t.Fatalf("approval labels = %q, err=%v", labels, err)
	}
}

func TestPublicCredentialOfferSendsOnlyTheLinkToLinkedTelegramUser(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.ingress-ownership.paired-form")
	const code = "one-time-fixture-code"
	principals := make(chan credv1.Principal, 1)
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var opened credv1.OpenConnectorFormReq
		if r.URL.Path != "/v1/OpenConnectorForm" || json.NewDecoder(r.Body).Decode(&opened) != nil ||
			opened.Loopback || !opened.Principal.Valid() || opened.Binding.Space != "space-t1" {
			t.Error("public pairing was issued to the wrong audience")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		principals <- opened.Principal
		httpapi.WriteJSON(w, credv1.OpenConnectorFormResp{State: "unpaired", BrowserTicket: code})
	}))
	t.Cleanup(broker.Close)
	s := telegramReplyServer(t, make(chan telegramReplyCall, 1))
	s.deps.BrokerURL, s.deps.FormOrigin = broker.URL, "https://forms.example"
	b := credv1.ConnectorBinding{Request: "req-public-telegram", Owner: "tguser1", Space: "space-t1",
		Recipe: "remote:fixture@1", Scope: "fixture-scope", Fields: "api_key"}
	req := cv1.DeliverRequestReq{Request: "form-" + b.Request, Owner: b.Owner, Form: &b,
		Kind: cv1.CredentialFormKind, Prompt: "Enter credentials.", Deadline: s.now().Add(time.Minute).Unix(),
		Channel: "telegram", Chat: "480637186", Topic: "17"}
	ops := &requestOps{s}
	_, err := ops.deliverRequest(t.Context(), req)
	testkit.Deny(t, "adr.ingress-ownership.paired-form", herrors.CodeOf(err) == herrors.CodeForbidden)
	req.Topic = ""
	out, err := ops.deliverRequest(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	var got credv1.Principal
	select {
	case got = <-principals:
	default:
		t.Fatal("broker did not receive the channel principal")
	}
	target := reqTarget{channel: req.Channel, external: req.Chat}
	if again, err := registerCredentialPrincipal(ctx, s.db, b.Owner, b.Space, target); err != nil || again != got {
		t.Fatalf("replayed channel address changed its principal: %v", err)
	}
	answer := inputRow{channel: req.Channel, external: req.Chat}
	link := linkRow{owner: b.Owner, credentialSpace: b.Space}
	if principal, err := credentialPrincipal(ctx, s.db, answer, link); err != nil || principal != got {
		t.Fatalf("channel could not recover its issued principal: %v", err)
	}
	link.credentialSpace = "space-foreign"
	if principal, err := credentialPrincipal(ctx, s.db, answer, link); err != nil || principal != "" {
		t.Fatalf("foreign space resolved the private chat principal: %v", err)
	}
	var body, options string
	err = s.db.QueryRowContext(t.Context(), `SELECT d.body,l.options::text FROM deliveries d
		JOIN request_links l ON l.delivery_id=d.id WHERE d.id=$1`, out.Delivery).Scan(&body, &options)
	if err != nil || strings.Contains(body, code) || strings.Contains(options, code) ||
		!strings.Contains(options, "https://forms.example/connector-form/"+b.Request) {
		t.Fatalf("public form URL and private pairing were not delivered separately: %v", err)
	}
}

func TestBrowserComparisonCodeOnlyRenderedAtSend(t *testing.T) {
	t.Parallel()
	calls := make(chan telegramReplyCall, 1)
	s := telegramReplyServer(t, calls)
	pair := credv1.BrowserPairing{ID: "YWJjZGVmZ2hpamtsbW5vcA", ExpiresAt: s.now().Add(time.Minute).Unix()}
	b := credv1.ConnectorBinding{Request: "req-browser-fixture", Owner: "tguser1", Space: "space-t1",
		Recipe: "remote:fixture@1", Fields: "api_key"}
	req := cv1.DeliverRequestReq{Request: cv1.BrowserPairingPrefix + pair.ID, Owner: b.Owner, Form: &b,
		Kind: cv1.BrowserPairingKind, Prompt: "Confirm the browser.", Deadline: pair.ExpiresAt,
		Options: []string{"Confirm", "This isn't me"}, Pairing: &pair, Channel: "telegram", Chat: "480637186"}
	o := &requestOps{s}
	first, err := o.deliverRequest(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if next, err := o.deliverRequest(t.Context(), req); err != nil || next != first {
		t.Fatalf("repeated publication created another Telegram prompt: %v", err)
	}
	if done, err := s.send(t.Context(), first.Delivery); !done || err != nil {
		t.Fatalf("send comparison prompt: %t %v", done, err)
	}
	text := locale.T(locale.EN, "form.pair-code", "code", pair.Code())
	assertTelegramCalls(t, calls, []telegramReplyCall{{method: "sendMessage", text: text}})
	var body string
	if err := s.db.QueryRowContext(t.Context(), `SELECT body FROM deliveries WHERE id=$1`, first.Delivery).Scan(&body); err != nil || strings.Contains(body, pair.Code()) {
		t.Fatalf("comparison code persisted outside the Telegram call: %v", err)
	}
}

func assertOneKeyboardRemoval(t *testing.T, s *Server, delivery string) {
	t.Helper()
	const topic = "tg-close-request"
	var n int
	if err := s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM fsm.outbox WHERE machine_id=$1 AND topic=$2`,
		delivery, topic).Scan(&n); err != nil || n != 1 {
		t.Fatalf("keyboard removal effects = %d, err=%v", n, err)
	}
	done, err := s.execEffect(t.Context(), fsm.OutEffect{Topic: topic, MachineID: delivery})
	if !done || err != nil {
		t.Fatalf("keyboard removal finished=%v, err=%v", done, err)
	}
}

func TestTelegramSuccessLeavesOnePlainAnswer(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "adr.channel-delivery.terminal-progress")
	scenarios := []struct {
		name, language, progress string
		progressFirst            bool
	}{
		{name: "progress first in English", language: "en", progress: "Working…", progressFirst: true},
		{name: "answer first in English", language: "en"},
		{name: "progress first in Russian", language: "ru", progress: "Выполняю…", progressFirst: true},
		{name: "answer first in Russian", language: "ru"},
	}
	lateProgressDenied := make([]bool, len(scenarios))
	t.Cleanup(func() {
		testkit.Deny(t, "adr.channel-delivery.terminal-progress", !slices.Contains(lateProgressDenied, false))
	})
	for index, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			const answer = "I'm here: <name> & literal &lt;"
			calls := make(chan telegramReplyCall, 10)
			s := telegramReplyServer(t, calls)
			r := waitingTelegramIntake(t, s, scenario.language)
			if scenario.progressFirst {
				sendReplyDeliveries(t, s, r.id)
			}
			s = New(s.sub, s.db, s.deps)
			if err := s.completeText(t.Context(), r, answer); err != nil {
				t.Fatal(err)
			}
			var postedDone bool
			if err := s.db.QueryRowContext(t.Context(), `SELECT EXISTS(SELECT 1 FROM deliveries
				WHERE intake_id=$1 AND kind='status' AND body='Done.')`, r.id).Scan(&postedDone); err != nil || postedDone {
				t.Fatalf("standalone completion status queued=%v err=%v", postedDone, err)
			}
			sendReplyDeliveries(t, s, r.id)
			sendReplyDeliveries(t, s, r.id)
			callsBeforeLateProgress := len(calls)
			later := s.now().Add(tgStatusThrottle)
			s.deps.Now = func() time.Time { return later }
			if err := s.tg.tgStatusPass(t.Context(), r, phaseKey("running")); err != nil {
				t.Fatal(err)
			}
			lateProgressDenied[index] = len(calls) == callsBeforeLateProgress
			want := []telegramReplyCall{{method: "sendMessage", text: answer, threadID: 12}}
			if scenario.progressFirst {
				want = []telegramReplyCall{{method: "sendMessage", text: scenario.progress, threadID: 12},
					{method: "editMessageText", text: answer, messageID: 71}}
			}
			assertTelegramCalls(t, calls, want)
		})
	}
}

func TestTelegramProgressThrottleSurvivesRestart(t *testing.T) {
	t.Parallel()
	calls := make(chan telegramReplyCall, 10)
	s := telegramReplyServer(t, calls)
	now := time.Now()
	s.deps.Now = func() time.Time { return now }
	r := waitingTelegramIntake(t, s, "en")
	sendReplyDeliveries(t, s, r.id)
	s = New(s.sub, s.db, s.deps)

	now = now.Add(tgStatusThrottle - time.Second)
	const uncertain = "channel.phase.uncertain"
	if err := s.tg.tgStatusPass(t.Context(), r, uncertain); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("edit during throttle: %d calls, want one post", len(calls))
	}
	now = now.Add(time.Second)
	if err := s.tg.tgStatusPass(t.Context(), r, uncertain); err != nil {
		t.Fatal(err)
	}
	now = now.Add(tgStatusThrottle)
	if err := s.tg.tgStatusPass(t.Context(), r, uncertain); err != nil {
		t.Fatal(err)
	}
	assertTelegramCalls(t, calls, []telegramReplyCall{
		{method: "sendMessage", text: "Working…", threadID: 12},
		{method: "editMessageText", text: "Outcome uncertain; the answer may arrive later.", messageID: 71},
	})
}

func TestTelegramProgressBackfillUsesWaitTransition(t *testing.T) {
	t.Parallel()
	s := telegramReplyServer(t, make(chan telegramReplyCall, 1))
	r := waitingTelegramIntake(t, s, "ru")
	if err := s.completeText(t.Context(), r, "failure", phaseKey("failed")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(t.Context(), `UPDATE deliveries SET progress=false WHERE intake_id=$1`, r.id); err != nil {
		t.Fatal(err)
	}
	migration, err := fs.ReadFile(Migrations(), "migrations/0006_telegram_progress.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, backfill, ok := strings.Cut(string(migration), ";")
	if !ok {
		t.Fatal("progress backfill statement missing")
	}
	if _, err := s.db.ExecContext(t.Context(), backfill); err != nil {
		t.Fatal(err)
	}
	var progressText string
	if err := s.db.QueryRowContext(t.Context(), `SELECT string_agg(body, ' | ') FROM deliveries
		WHERE intake_id=$1 AND progress`, r.id).Scan(&progressText); err != nil {
		t.Fatal(err)
	}
	if progressText != "Выполняю…" {
		t.Fatalf("backfilled progress deliveries: %q", progressText)
	}
}

func TestTelegramLostPostReceiptDoesNotResend(t *testing.T) {
	t.Parallel()
	const answer = "answer sent once"
	calls := make(chan telegramReplyCall, 10)
	s := telegramReplyServer(t, calls)
	r := waitingTelegramIntake(t, s, "en")
	id := completeTelegramReply(t, s, r, answer)
	failStatusReceipt(t, s, "INSERT")
	assertFailedTelegramReceipt(t, s, id)
	clearStatusReceiptFailure(t, s)

	s = New(s.sub, s.db, s.deps)
	sendReplyDeliveries(t, s, r.id)
	if len(calls) != 1 {
		t.Fatalf("fresh post executed %d times after restart, want one", len(calls))
	}
	if expired, err := s.delivery.SweepRow(t.Context(), s.db, id, s.now().Add(2*time.Minute), nil); err != nil || !expired {
		t.Fatalf("expire unconfirmed Telegram post: expired=%v, %v", expired, err)
	}
	state, err := s.delivery.State(t.Context(), s.db, id)
	if err != nil || state != "ambiguous" {
		t.Fatalf("delivery after lost receipt: got %q, %v", state, err)
	}
	sendReplyDeliveries(t, s, r.id)
	assertTelegramCalls(t, calls, []telegramReplyCall{{method: "sendMessage", text: answer, threadID: 12}})
}

func TestTelegramLostEditReceiptRestoresKnownMessage(t *testing.T) {
	t.Parallel()
	const answer = "answer after restart"
	calls := make(chan telegramReplyCall, 10)
	s := telegramReplyServer(t, calls)
	r := waitingTelegramIntake(t, s, "en")
	sendReplyDeliveries(t, s, r.id)
	id := completeTelegramReply(t, s, r, answer)
	failStatusReceipt(t, s, "UPDATE")
	assertFailedTelegramReceipt(t, s, id)
	clearStatusReceiptFailure(t, s)

	s = New(s.sub, s.db, s.deps)
	sendReplyDeliveries(t, s, r.id)
	sendReplyDeliveries(t, s, r.id)
	state, err := s.delivery.State(t.Context(), s.db, id)
	if err != nil || state != "sent" {
		t.Fatalf("delivery after edit replay: got %q, %v", state, err)
	}
	edit := telegramReplyCall{method: "editMessageText", text: answer, messageID: 71}
	assertTelegramCalls(t, calls, []telegramReplyCall{
		{method: "sendMessage", text: "Working…", threadID: 12}, edit, edit,
	})
}

func TestTelegramOperationStatusWithoutIntake(t *testing.T) {
	t.Parallel()
	calls := make(chan telegramReplyCall, 3)
	s := telegramReplyServer(t, calls)
	st := installStatus(nil)
	st.Kind, st.Title = "connector-removal", "Connector removal"
	st.Steps = []cv1.OperationStep{{ID: "cleanup", Label: "Cleanup verified for 0 of 2", State: cv1.StepRunning}}
	target := reqTarget{channel: "telegram", chat: "81", topic: "thr:12"}
	o := &statusOps{s}
	if err := o.commitStatus(t.Context(), target, st); err != nil {
		t.Fatal(err)
	}
	st.Revision++
	st.Steps[0] = cv1.OperationStep{ID: "cleanup", Label: "Cleanup verified for 2 of 2", State: cv1.StepDone, Detail: "\nRemoved: clock, metrics"}
	st.Outcome, st.Notify = &cv1.OperationResult{State: "done"}, true
	for range 2 {
		if err := o.commitStatus(t.Context(), target, st); err != nil {
			t.Fatal(err)
		}
	}
	sendReplyDeliveries(t, s, "")
	assertTelegramCalls(t, calls, []telegramReplyCall{
		{method: "sendMessage", text: "Connector removal\n● Cleanup verified for 0 of 2", threadID: 12},
		{method: "sendMessage", text: "Connector removal — completed\n✓ Cleanup verified for 2 of 2\nRemoved: clock, metrics", threadID: 12},
	})
}

func assertTelegramCalls(t *testing.T, calls chan telegramReplyCall, want []telegramReplyCall) {
	t.Helper()
	close(calls)
	var got []telegramReplyCall
	for call := range calls {
		got = append(got, call)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Bot API deliveries: got %+v, want %+v", got, want)
	}
}

func completeTelegramReply(t *testing.T, s *Server, r inputRow, answer string) string {
	t.Helper()
	if err := s.completeText(t.Context(), r, answer); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := s.db.QueryRowContext(t.Context(), `SELECT id FROM deliveries
		WHERE intake_id=$1 AND kind='answer'`, r.id).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func failStatusReceipt(t *testing.T, s *Server, operation string) {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), `CREATE FUNCTION fail_status_receipt() RETURNS trigger
		LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test receipt write interrupted'; END $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(t.Context(), `CREATE TRIGGER interrupted_receipt BEFORE `+operation+
		` ON tg_status FOR EACH ROW EXECUTE FUNCTION fail_status_receipt()`); err != nil {
		t.Fatal(err)
	}
}

func clearStatusReceiptFailure(t *testing.T, s *Server) {
	t.Helper()
	if _, err := s.db.ExecContext(t.Context(), `DROP TRIGGER interrupted_receipt ON tg_status`); err != nil {
		t.Fatal(err)
	}
}

func assertFailedTelegramReceipt(t *testing.T, s *Server, id string) {
	t.Helper()
	done, err := s.send(t.Context(), id)
	if done || err == nil || !strings.Contains(err.Error(), "test receipt write interrupted") {
		t.Fatalf("interrupted receipt: got done=%v, %v", done, err)
	}
}

func telegramReplyServer(t *testing.T, calls chan<- telegramReplyCall) *Server {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			Text      string
			MessageID int64  `json:"message_id"`
			ThreadID  int64  `json:"message_thread_id"`
			ParseMode string `json:"parse_mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil || msg.ParseMode != "" {
			t.Errorf("plain Telegram message: parse mode %q, error %v", msg.ParseMode, err)
		}
		calls <- telegramReplyCall{path.Base(r.URL.Path), msg.Text, msg.MessageID, msg.ThreadID}
		httpapi.WriteJSON(w, map[string]any{"ok": true, "result": map[string]int{"message_id": 71}})
	}))
	t.Cleanup(api.Close)
	db, key := schemaDB(t)
	return New("channel-hub", db, Deps{IdentityURL: idStub(t).URL, BrokerURL: credStub(t).URL,
		TG: NewTGAPI(api.URL), SelfKey: key, Now: time.Now})
}

func waitingTelegramIntake(t *testing.T, s *Server, language string) inputRow {
	t.Helper()
	ctx := t.Context()
	update := rawText(9301, 81, 81, "hello")
	update.Message.From.LanguageCode = language
	update.Message.Chat.IsForum = true
	threadID := int64(12)
	update.Message.MessageThreadID = &threadID
	if err := s.tg.admitUpdate(ctx, normalizeUpdate(update)); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := s.db.QueryRowContext(ctx, "SELECT id FROM inbound_updates WHERE update_id='9301'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	r, err := inputOf(ctx, s, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.waitJob(ctx, r, "job"); err != nil {
		t.Fatal(err)
	}
	r, err = inputOf(ctx, s, id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func sendReplyDeliveries(t *testing.T, s *Server, intake string) {
	t.Helper()
	ctx := t.Context()
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM deliveries WHERE intake_id=$1
		ORDER BY (kind='status'), created_at`, intake)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if done, err := s.send(ctx, id); err != nil || !done {
			t.Fatalf("deliver reply: done=%v err=%v", done, err)
		}
	}
}
