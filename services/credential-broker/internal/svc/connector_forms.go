package svc

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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

const connectorSealPurpose = "connector-user-credential"

type connectorForm struct {
	binding                  cv1.ConnectorBinding
	plan                     cv1.ConnectorBindingPlan
	principal                cv1.Principal
	expires                  int64
	state                    string
	version                  connectorVersion
	oauthProfile, oauthLogin []byte
	definition               cv1.FormDefinition
	formKey                  []byte
	recovery                 string
	intakeBrowser
	deviceLogin              []byte
	revision                 int64
	attempt                  intakeAttempt
	needed, received, reason string
}

type intakeBrowser struct {
	ticket, browserSession, receipt []byte
	pairFailures                    int
	loopback                        bool
}

type connectorFormOps struct{ *Server }

func (s connectorFormOps) connectorForms() cv1.ConnectorFormHandlers {
	return cv1.ConnectorFormHandlers{Open: s.openConnectorForm, Accounts: s.connectorFormAccounts, Submit: s.submitConnectorForm,
		State: s.connectorFormState, Settle: s.settleConnectorForm, Forget: s.forgetConnectorCredential,
		Acquire: func(ctx context.Context, r cv1.AcquireConnectorReq) (cv1.AcquireResp, error) {
			return egressConnectorLease(s, ctx, r)
		}}
}

type connectorFormReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s connectorFormOps) loadConnectorForm(ctx context.Context, request string) (connectorForm, error) {
	return readConnectorForm(ctx, s.db, request)
}

func readConnectorForm(ctx context.Context, db connectorFormReader, request string) (connectorForm, error) {
	f := connectorForm{binding: cv1.ConnectorBinding{Request: request}}
	var plan, definition string
	err := db.QueryRowContext(ctx, `SELECT f.owner,f.space,f.recipe,f.credential_scope,f.fields,f.principal,coalesce(i.expires_at,f.expires_at),
		m.state,i.browser_ticket,f.oauth_profile,co.login,f.binding_plan,f.form_definition,i.form_key,f.form_loopback,f.recovery_disposition,
		i.browser_session,f.browser_receipt,coalesce(i.pair_failures,0),d.login,f.attempt_revision,f.needed_field,f.received_fields,f.verification_reason,
		coalesce(i.method,''),coalesce(p.id,co.id,d.id,''),
		coalesce(v.id,''),coalesce(v.account,''),coalesce(v.seal_context,''),v.material,coalesce(a.active_version,''),
		coalesce(a.source,''),coalesce(v.source_item,''),coalesce(v.source_mode,''),coalesce(version.state,''),coalesce(a.provider_account,''),coalesce(a.provider_label,'')
		FROM connector_forms f JOIN fsm_machines m ON m.kind='connector-form' AND m.id=f.request
		LEFT JOIN connector_intake i ON i.request=f.request
		LEFT JOIN connector_paste_attempts p ON p.request=i.request
		LEFT JOIN connector_code_attempts co ON co.request=i.request
		LEFT JOIN connector_device_attempts d ON d.request=i.request
		LEFT JOIN connector_bindings b ON b.request=f.request
		LEFT JOIN connector_accounts a ON a.id=b.account AND a.owner=f.owner AND a.space=f.space
		LEFT JOIN fsm_machines binding ON binding.kind='credential-binding' AND binding.id=b.request
		LEFT JOIN fsm_machines version ON version.kind='credential-version' AND version.id=
			CASE WHEN m.state IN ('pending','awaiting-decision','correction') AND binding.state='pending' THEN b.candidate_version
			     WHEN m.state='ready' AND binding.state='active' THEN a.active_version END
		LEFT JOIN connector_versions v ON v.account=a.id AND v.id=version.id
			AND (version.state IN ('writing','staged') AND m.state IN ('correction','pending','awaiting-decision') OR version.state='published' AND v.id=a.active_version)
		WHERE f.request=$1`,
		request).Scan(&f.binding.Owner, &f.binding.Space, &f.binding.Recipe,
		&f.binding.Scope, &f.binding.Fields, &f.principal, &f.expires, &f.state, &f.ticket, &f.oauthProfile, &f.oauthLogin,
		&plan, &definition, &f.formKey, &f.loopback, &f.recovery, &f.browserSession, &f.receipt, &f.pairFailures, &f.deviceLogin,
		&f.revision, &f.needed, &f.received, &f.reason, &f.attempt.method, &f.attempt.id,
		&f.version.id, &f.version.account, &f.version.sealContext, &f.version.material, &f.version.active,
		&f.version.source, &f.version.item, &f.version.mode, &f.version.state, &f.version.providerAccount, &f.version.providerLabel)
	if errors.Is(err, sql.ErrNoRows) {
		return f, herrors.New(herrors.CodeNotFound, "err.not-found")
	}
	if err != nil {
		return f, fmt.Errorf("load credential form: %w", err)
	}
	if err := decodeBindingPlan(plan, &f.plan); err != nil {
		return f, err
	}
	if definition != "" && json.Unmarshal([]byte(definition), &f.definition) != nil {
		return f, herrors.New(herrors.CodeConflict, "err.stale")
	}
	return f, nil
}

func (s connectorFormOps) openConnectorForm(ctx context.Context, r cv1.OpenConnectorFormReq) (cv1.OpenConnectorFormResp, error) {
	var out cv1.OpenConnectorFormResp
	now := s.deps.Now()
	if !validConnectorFormOpening(r, now) {
		return out, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if r.OAuth == nil && !r.Definition.CollectOrigin {
		if err := checkConnectorSource(ctx, s.deps.Sources, s.deps.Sources.managedName()); err != nil {
			return out, err
		}
	}
	r.Definition = normalizedFormDefinition(r)
	profile, err := encodeOAuthForm(r)
	if err != nil {
		return out, err
	}
	b := r.Binding
	if err := s.recordConnectorForm(ctx, r, profile); err != nil {
		return out, err
	}
	f, err := s.loadConnectorForm(ctx, b.Request)
	if err != nil {
		return out, err
	}
	if !f.matchesOpen(r, profile) {
		return out, herrors.New(herrors.CodeConflict, "err.stale")
	}
	return openedBrowserForm(s.deps.Sealer, f, now)
}

func validConnectorFormOpening(r cv1.OpenConnectorFormReq, now time.Time) bool {
	publicBrowser := r.Principal.Valid()
	privateBrowser := r.Loopback && r.Principal == ""
	return r.Binding.Valid() && (publicBrowser || privateBrowser) &&
		normalizedFormDefinition(r).Valid(r.Binding, r.OAuth != nil) &&
		validConnectorFormSetup(r) &&
		r.Definition.Recipient.Valid(r.Plan.Destination) &&
		(r.Plan == (cv1.ConnectorBindingPlan{}) || r.Plan.Valid()) &&
		r.ExpiresAt > now.Unix() && r.ExpiresAt <= now.Add(10*time.Minute).Unix()
}

func validConnectorFormSetup(r cv1.OpenConnectorFormReq) bool {
	return r.Definition.SetupOrigin == "" && (!r.Definition.CollectOrigin || r.Plan == (cv1.ConnectorBindingPlan{}))
}

func (f connectorForm) matchesOpen(r cv1.OpenConnectorFormReq, profile []byte) bool {
	return f.binding.EqualIntake(r.Binding) && f.plan == r.Plan && f.principal == r.Principal && f.loopback == r.Loopback &&
		bytes.Equal(f.oauthProfile, profile) && slices.Equal(f.definition.Fields, r.Definition.Fields) &&
		f.definition.AccountProof == r.Definition.AccountProof && f.definition.PriorAccount == r.Definition.PriorAccount &&
		f.definition.Recipient == r.Definition.Recipient && f.definition.CollectOrigin == r.Definition.CollectOrigin &&
		f.definition.OriginSuffix == r.Definition.OriginSuffix
}

func (f connectorForm) status(now time.Time) cv1.ConnectorFormState {
	if f.state != "ready" && f.state != "rejected" && f.expires <= now.Unix() {
		return cv1.ConnectorFormState{State: "expired"}
	}
	state := f.state
	if state == connectorCorrectionState {
		state = "open"
	}
	return cv1.ConnectorFormState{State: state, Revision: f.revision}
}

func (f connectorForm) acceptsFields() bool {
	return f.state == "open" || f.state == connectorCorrectionState
}

func (s connectorFormOps) boundConnectorForm(ctx context.Context, b cv1.ConnectorBinding) (connectorForm, error) {
	return readBoundConnectorForm(ctx, s.db, b)
}

func readBoundConnectorForm(ctx context.Context, db connectorFormReader, b cv1.ConnectorBinding) (connectorForm, error) {
	f, err := readConnectorForm(ctx, db, b.Request)
	if err != nil {
		return f, err
	}
	if !f.binding.EqualIntake(b) {
		return f, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return f, nil
}

func (s connectorFormOps) connectorFormState(ctx context.Context, b cv1.ConnectorBinding) (cv1.ConnectorFormState, error) {
	f, err := s.boundConnectorForm(ctx, b)
	out := f.status(s.deps.Now())
	if err == nil && f.definition.CollectOrigin && out.State == "pending" {
		out.SetupOrigin = f.definition.SetupOrigin
	}
	if err == nil && out.State == "pairing" {
		out.Pairing = f.browserPairing()
	}
	out.AccountReview = firstAccountReview(f, s.deps.Now())
	return out, err
}

func (s connectorFormOps) submitConnectorForm(ctx context.Context, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormState, error) {
	switch {
	case r.RetryIntake:
		return retryBrowserIntake(s, ctx, r)
	case r.RetryLaunch:
		return retryBrowserConnector(s, ctx, r)
	case r.Cancel:
		return cancelBrowserIntake(s, ctx, r)
	default:
		return submitBrowserCredential(s, ctx, r)
	}
}

func submitBrowserCredential(s connectorFormOps, ctx context.Context, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormState, error) {
	var out cv1.ConnectorFormState
	f, err := s.pairedConnectorForm(ctx, r)
	if err != nil {
		return out, err
	}
	if len(f.oauthProfile) != 0 || !f.definition.Recipient.AllowsSubmission(r.ConfirmRecipient) {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if r.Revision != f.revision || f.state == connectorCorrectionState && r.ExternalRef+r.AccountRef != "" {
		return out, herrors.New(herrors.CodeConflict, "err.stale")
	}
	if !f.acceptsFields() {
		return f.status(s.deps.Now()), nil
	}
	if f.definition.CollectOrigin {
		return submitSetupOrigin(s, ctx, f, r)
	}
	if r.AccountRef != "" {
		return s.submitLinkedConnectorAccount(ctx, f, r)
	}
	values, err := formSubmissionValues(s, ctx, f, r)
	if err != nil {
		return out, err
	}
	return submitSourcedConnectorCredential(s, ctx, f, r.ExternalRef, values)
}

func formSubmissionValues(s connectorFormOps, ctx context.Context, f connectorForm, r cv1.SubmitConnectorFormReq) (map[string]string, error) {
	if r.ExternalRef != "" {
		if len(r.Ciphertext) != 0 {
			return nil, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
		}
		return nil, nil
	}
	values, err := s.openFormFields(f, r.Ciphertext)
	if err != nil || f.state != connectorCorrectionState {
		return values, err
	}
	return (connectorCorrectionOps{s}).mergeFormCorrection(ctx, f, values)
}

func cancelBrowserIntake(s connectorFormOps, ctx context.Context, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormState, error) {
	return store.Transaction(ctx, s.db, func(tx *sql.Tx) (cv1.ConnectorFormState, error) { //nolint:wrapcheck // keep the cancellation refusal
		f, err := readConnectorForm(ctx, tx, r.Request)
		if err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
			return cv1.ConnectorFormState{}, err
		}
		if len(r.Ciphertext) != 0 || r.AccountRef != "" || r.ExternalRef != "" ||
			f.expires <= s.deps.Now().Unix() || f.revision != r.Revision || !s.verifyFormProof(r, f) ||
			!f.acceptsFields() && f.state != "pending" && f.state != cv1.FormAwaitingDecision {
			return cv1.ConnectorFormState{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		return cv1.ConnectorFormState{State: "rejected"}, closeConnectorForm(ctx, tx, f, s.deps.Now())
	})
}

func retryBrowserConnector(s connectorFormOps, ctx context.Context, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormState, error) {
	f, err := s.pairedConnectorForm(ctx, r)
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	if f.state != "ready" || f.revision != r.Revision || r.Cancel || len(r.Ciphertext) != 0 || r.AccountRef+r.ExternalRef != "" || s.deps.Progress == nil {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return s.deps.Progress(ctx, cv1.FormProgressReq{Binding: f.bindingWithPlan(), Retry: true, Revision: r.ActivationRevision})
}

func (f connectorForm) bindingWithPlan() cv1.ConnectorBinding {
	binding := f.binding
	binding.Pin = f.plan.Pin()
	return binding
}

func validConnectorValue(value string) bool {
	return len(value) > 0 && len(value) <= 2048 && !strings.ContainsAny(value, "\r\n\x00")
}

func (s connectorFormOps) settleConnectorForm(ctx context.Context, r cv1.SettleConnectorFormReq) (cv1.ConnectorFormState, error) {
	if !r.Outcome.IsVerification() {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	if r.Outcome == cv1.ConnectorNeedsField {
		return (connectorCorrectionOps{s}).correctConnectorForm(ctx, r)
	}
	out, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (cv1.ConnectorFormState, error) {
		f, err := readBoundConnectorForm(ctx, tx, r.Binding)
		if err != nil {
			return cv1.ConnectorFormState{}, err
		}
		if r.Revision != f.revision {
			return f.status(s.deps.Now()), nil
		}
		now := s.deps.Now()
		if r.Outcome != cv1.ConnectorConfirmed || f.status(now).State != "pending" {
			return settleVerificationOutcome(ctx, tx, f, r, now)
		}
		return s.settleAccountConfirmation(ctx, tx, f, r, now)
	})
	if err != nil {
		return out, fmt.Errorf("record credential verification: %w", err)
	}
	if out.State == "ready" {
		return s.connectorFormState(ctx, r.Binding)
	}
	return out, nil
}

func (s connectorFormOps) settleAccountConfirmation(ctx context.Context, tx *sql.Tx, f connectorForm, r cv1.SettleConnectorFormReq, now time.Time) (cv1.ConnectorFormState, error) {
	match, err := checkProviderAccount(s, ctx, tx, f, r)
	if err != nil {
		return cv1.ConnectorFormState{}, err
	}
	reason := string(cv1.ConnectorConfirmed)
	if match {
		f.receipt, err = verifiedBrowserReceipt(s.deps.Sealer, f)
		if err != nil {
			return cv1.ConnectorFormState{}, err
		}
	} else {
		reason = "account-mismatch"
	}
	if err := recordVerificationReason(ctx, tx, f.binding.Request, reason); err != nil {
		return cv1.ConnectorFormState{}, err
	}
	return settleConnectorIntake(ctx, tx, f, match, now)
}

func settleVerificationOutcome(ctx context.Context, tx *sql.Tx, f connectorForm, r cv1.SettleConnectorFormReq, now time.Time) (cv1.ConnectorFormState, error) {
	if f.state == "ready" && r.Outcome == cv1.ConnectorRejected {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeConflict, "err.stale")
	}
	if f.state != "pending" {
		return f.status(now), nil
	}
	if err := recordVerificationReason(ctx, tx, r.Binding.Request, string(r.Outcome)); err != nil {
		return cv1.ConnectorFormState{}, err
	}
	switch r.Outcome {
	case cv1.ConnectorUnavailable:
		return f.status(now), nil
	case cv1.ConnectorUncertain:
		if f.attempt.method == "paste" {
			req := fsm.Request{Event: "unknown", Actor: actorOf(ctx), At: now, DeadlineLimit: time.Unix(f.expires, 0)}
			if err := f.attempt.transition(ctx, tx, req, nil); err != nil {
				return cv1.ConnectorFormState{}, err
			}
		}
		req := fsm.Request{ID: f.binding.Request, Event: "unknown", Actor: actorOf(ctx), At: now, DeadlineLimit: time.Unix(f.expires, 0)}
		return cv1.ConnectorFormState{State: cv1.FormAwaitingDecision, Revision: f.revision}, connectorFormMachine.Transition(ctx, tx, req, nil) //nolint:wrapcheck // the settlement transaction wraps the error
	default:
		verified := r.Outcome == cv1.ConnectorConfirmed || r.Outcome == cv1.ConnectorAuthenticated && !f.definition.AccountProof
		return settleConnectorIntake(ctx, tx, f, verified, now)
	}
}

func recordVerificationReason(ctx context.Context, tx *sql.Tx, request, reason string) error {
	return connectorFormWrite(tx.ExecContext(ctx, "UPDATE connector_forms SET verification_reason=?2 WHERE request=?1", request, reason))
}

func settleConnectorIntake(ctx context.Context, tx *sql.Tx, f connectorForm, verified bool, now time.Time) (cv1.ConnectorFormState, error) {
	if f.state == "ready" && !verified {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeConflict, "err.stale")
	}
	if f.acceptsFields() && verified {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeConflict, "err.stale")
	}
	if !verified || (f.state != "ready" && f.expires <= now.Unix()) {
		return cv1.ConnectorFormState{State: "rejected"}, closeConnectorForm(ctx, tx, f, now)
	}
	if f.state != "pending" {
		return f.status(now), nil
	}
	req := fsm.Request{ID: f.binding.Request, Event: "verify", Actor: actorOf(ctx), At: now}
	if err := connectorFormMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		return publishVerifiedIntake(ctx, tx, f, now)
	}); err != nil {
		return cv1.ConnectorFormState{}, fmt.Errorf("settle credential intake: %w", err)
	}
	return cv1.ConnectorFormState{State: "ready"}, nil
}

func publishVerifiedIntake(ctx context.Context, tx *sql.Tx, f connectorForm, now time.Time) error {
	if f.attempt.method == "paste" {
		if err := f.attempt.transition(ctx, tx, fsm.Request{Event: "finish", Actor: actorOf(ctx), At: now}, nil); err != nil {
			return err
		}
	}
	if err := activateConnectorBinding(ctx, tx, f, now); err != nil {
		return err
	}
	if len(f.oauthProfile) != 0 {
		if err := oauthMachine.Create(ctx, tx, clock.System(), fsm.CreateReq{ID: f.binding.Request, Initial: "complete", Actor: actorOf(ctx)}); err != nil {
			return fmt.Errorf("start verified OAuth rotation: %w", err)
		}
	}
	return finishIntakeBrowser(ctx, tx, f.binding.Request, f.receipt)
}

func (s connectorFormOps) acquireConnector(ctx context.Context, r cv1.AcquireConnectorReq) (cv1.AcquireResp, error) {
	lease, err := acquireConnectorLease(s, ctx, r, nil)
	return lease.AcquireResp, err
}

func acquireConnectorLease(s connectorFormOps, ctx context.Context, r cv1.AcquireConnectorReq, worker *cv1.WorkerCredentialReq) (connectorLease, error) {
	f, err := s.boundConnectorForm(ctx, r.Binding)
	if err != nil {
		return connectorLease{}, err
	}
	if worker != nil && f.plan.WorkerPin != worker.Recipient.Launch {
		return connectorLease{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	state := f.status(s.deps.Now()).State
	switch {
	case r.Verify && state == "pending", !r.Verify && state == "ready":
		return issueConnectorLease(s, ctx, f, r, worker)
	case f.recovery == "relink":
		return connectorLease{}, herrors.New(herrors.CodeForbidden, "err.credential-recovery-relink")
	case f.recovery == "reauthorize", !r.Verify && state == "rejected" && len(f.oauthProfile) != 0:
		return connectorLease{}, oauthSignInAgain()
	default:
		return connectorLease{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
}

func (s connectorFormOps) readConnectorAccess(ctx context.Context, f connectorForm, verify bool) (connectorLeaseMaterial, error) {
	if f.version.id == "" || f.definition.CollectOrigin {
		return connectorLeaseMaterial{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if len(f.oauthProfile) != 0 {
		access, err := (connectorOAuthOps{s}).oauthLeaseToken(ctx, f, verify)
		return connectorLeaseMaterial{version: access.version, fields: map[string]string{"value": access.value}}, err
	}
	return readSourcedConnectorAccess(s, ctx, f)
}

func (s connectorFormOps) forgetConnectorCredential(ctx context.Context, binding cv1.ConnectorBinding) (cv1.ConnectorFormState, error) {
	if !binding.Valid() {
		return cv1.ConnectorFormState{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	err := store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error {
		f, err := readConnectorForm(ctx, tx, binding.Request)
		if herrors.CodeOf(err) == herrors.CodeNotFound {
			return recordClosedConnectorIntake(ctx, tx, binding)
		}
		if err != nil {
			return err
		}
		if !f.binding.EqualIntake(binding) {
			return herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		return closeConnectorForm(ctx, tx, f, s.deps.Now())
	})
	if err != nil {
		return cv1.ConnectorFormState{}, fmt.Errorf("forget connector credential: %w", err)
	}
	return cv1.ConnectorFormState{State: "rejected"}, nil
}

func recordClosedConnectorIntake(ctx context.Context, tx *sql.Tx, b cv1.ConnectorBinding) error {
	// A deletion can precede form delivery, so reserve the identifier as closed.
	if _, err := tx.ExecContext(ctx, `INSERT INTO connector_forms
		(request,owner,space,recipe,credential_scope,expires_at,fields)
		VALUES(?1,?2,?3,?4,?5,0,?6)`, b.Request, b.Owner, b.Space, b.Recipe, b.Scope, b.Fields); err != nil {
		return fmt.Errorf("write closed credential intake: %w", err)
	}
	if err := connectorFormMachine.Create(ctx, tx, clock.System(), fsm.CreateReq{
		ID: b.Request, Initial: "rejected", Actor: actorOf(ctx)}); err != nil {
		return fmt.Errorf("record closed credential intake: %w", err)
	}
	return nil
}
