package svc

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/seal"
	"github.com/letya999/h-hub/shared/store"
)

const connectorTicketPurpose = "connector-form-browser-ticket"

func openedBrowserForm(sealer *seal.Seal, f connectorForm, now time.Time) (cv1.OpenConnectorFormResp, error) {
	out := cv1.OpenConnectorFormResp{State: f.status(now).State, ExpiresAt: f.expires}
	if out.State != "open" || !f.loopback {
		return out, nil
	}
	ticket, err := sealer.Open(connectorTicketPurpose, f.binding.Request, f.ticket)
	if err != nil {
		return out, fmt.Errorf("open form ticket: %w", err)
	}
	out.BrowserTicket = string(ticket)
	clear(ticket)
	return out, nil
}

func (s connectorFormOps) verifyFormProof(r cv1.SubmitConnectorFormReq, f connectorForm) bool {
	if !f.loopback {
		return !r.Loopback && r.BrowserTicket == "" && len(f.ticket) == 0 &&
			confirmedBrowserState(f.state) && f.matchesBrowser(r.BrowserSession)
	}
	if !r.Loopback || r.BrowserTicket == "" || r.BrowserSession != "" {
		return false
	}
	if f.state == "ready" {
		hash := formSessionHash(f, r.BrowserTicket)
		return subtle.ConstantTimeCompare(hash[:], f.receipt) == 1
	}
	ticket, err := s.deps.Sealer.Open(connectorTicketPurpose, f.binding.Request, f.ticket)
	defer clear(ticket)
	return err == nil && subtle.ConstantTimeCompare([]byte(r.BrowserTicket), ticket) == 1
}

func verifiedBrowserReceipt(sealer *seal.Seal, f connectorForm) ([]byte, error) {
	if !f.loopback {
		return f.browserSession, nil
	}
	ticket, err := sealer.Open(connectorTicketPurpose, f.binding.Request, f.ticket)
	if err != nil {
		return nil, fmt.Errorf("read verified form ticket: %w", err)
	}
	defer clear(ticket)
	hash := formSessionHash(f, string(ticket))
	return hash[:], nil
}

func formSessionHash(f connectorForm, token string) [32]byte {
	b := f.binding
	return sha256.Sum256([]byte("connector browser session v1\x00" + b.Owner + "\x00" + b.Space + "\x00" + b.Request + "\x00" + token))
}

func confirmedBrowserState(state string) bool {
	return state == "open" || state == connectorCorrectionState || state == "pending" || state == cv1.FormAwaitingDecision || state == "ready"
}

func (f connectorForm) matchesBrowser(token string) bool {
	hash := formSessionHash(f, token)
	return len(token) >= 26 && len(token) <= 64 && subtle.ConstantTimeCompare(f.publicBrowserProof(), hash[:]) == 1
}

func (f connectorForm) publicBrowserProof() []byte {
	if f.state == "ready" && !f.loopback {
		return f.receipt
	}
	return f.browserSession
}

func (f connectorForm) browserPairing() *cv1.BrowserPairing {
	hash := f.publicBrowserProof()
	if len(hash) != sha256.Size {
		return nil
	}
	return &cv1.BrowserPairing{ID: base64.RawURLEncoding.EncodeToString(hash[:16]), ExpiresAt: f.expires}
}

func (s connectorFormOps) pairedConnectorForm(ctx context.Context, r cv1.SubmitConnectorFormReq) (connectorForm, error) {
	if !cv1.ValidConnectorRequest(r.Request) {
		return connectorForm{}, herrors.New(herrors.CodeInvalid, "err.invalid-arg")
	}
	f, err := s.loadConnectorForm(ctx, r.Request)
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return f, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if err != nil {
		return f, err
	}
	now := s.deps.Now()
	if r.BeginBrowser || f.expires <= now.Unix() || !s.verifyFormProof(r, f) {
		return f, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return f, nil
}

func browserPairingView(ctx context.Context, s connectorFormOps, r cv1.SubmitConnectorFormReq) (cv1.ConnectorFormView, bool, error) {
	var out cv1.ConnectorFormView
	if r.Loopback || r.BrowserTicket != "" || !cv1.ValidConnectorRequest(r.Request) || len(r.BrowserSession) < 26 || len(r.BrowserSession) > 64 {
		return out, false, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	f, err := readBrowserCandidate(ctx, s, r)
	if err != nil {
		return out, false, err
	}
	if f.expires <= s.deps.Now().Unix() || f.loopback || !f.matchesBrowser(r.BrowserSession) {
		return out, false, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if f.state != "pairing" {
		return out, false, nil
	}
	out.PairingCode = f.browserPairing().Code()
	out.Snapshot = cv1.FormSnapshot{Step: "check", State: "pairing", ExpiresAt: f.expires, PollAfterMS: 1500}
	return out, true, nil
}

func readBrowserCandidate(ctx context.Context, s connectorFormOps, r cv1.SubmitConnectorFormReq) (connectorForm, error) {
	f, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (connectorForm, error) {
		f, err := readConnectorForm(ctx, tx, r.Request)
		if herrors.CodeOf(err) == herrors.CodeNotFound {
			return f, nil
		}
		if err != nil || !r.BeginBrowser || f.loopback || f.expires <= s.deps.Now().Unix() {
			return f, err
		}
		return beginBrowserComparison(ctx, tx, f, r.BrowserSession, s.deps.Now())
	})
	if err != nil {
		return f, fmt.Errorf("read browser comparison: %w", err)
	}
	return f, nil
}

func beginBrowserComparison(ctx context.Context, tx *sql.Tx, f connectorForm, token string, now time.Time) (connectorForm, error) {
	switch f.state {
	case "unpaired":
		hash := formSessionHash(f, token)
		if err := transitionBrowser(ctx, tx, f.browserTransition(ctx, "compare", now), hash[:]); err != nil {
			return f, err
		}
		f.state, f.browserSession = "pairing", hash[:]
	case "pairing":
		if f.matchesBrowser(token) {
			return f, nil
		}
		if err := connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_intake SET pair_failures=pair_failures+1 WHERE request=?1`, f.binding.Request)); err != nil {
			return f, err
		}
		if f.pairFailures+1 >= 12 {
			return f, transitionBrowser(ctx, tx, f.browserTransition(ctx, "block", now), nil)
		}
	}
	return f, nil
}

func (f connectorForm) browserTransition(ctx context.Context, event string, now time.Time) fsm.Request {
	return fsm.Request{ID: f.binding.Request, Event: event, Actor: actorOf(ctx), At: now, DeadlineLimit: time.Unix(f.expires, 0)}
}

func transitionBrowser(ctx context.Context, tx *sql.Tx, req fsm.Request, hash []byte) error {
	if err := connectorFormMachine.Transition(ctx, tx, req, func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
		if req.Event == "confirm" {
			return nil
		}
		return connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_intake SET browser_session=?2 WHERE request=?1`, req.ID, hash))
	}); err != nil {
		return fmt.Errorf("transition browser confirmation: %w", err)
	}
	return nil
}

func (s connectorFormOps) decideConnectorBrowser(ctx context.Context, r cv1.BrowserPairDecision) (cv1.ConnectorFormState, error) {
	out, err := store.Transaction(ctx, s.db, func(tx *sql.Tx) (cv1.ConnectorFormState, error) {
		f, err := readConnectorForm(ctx, tx, r.Request)
		now := s.deps.Now()
		if err != nil && herrors.CodeOf(err) != herrors.CodeNotFound {
			return cv1.ConnectorFormState{}, err
		}
		if !f.matchesBrowserDecision(r, now) {
			return cv1.ConnectorFormState{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		if r.Confirm && confirmedBrowserState(f.state) {
			return f.status(now), nil
		}
		if f.state != "pairing" {
			return cv1.ConnectorFormState{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		if !r.Confirm {
			return cv1.ConnectorFormState{State: "pair-blocked"}, transitionBrowser(ctx, tx, f.browserTransition(ctx, "block", now), nil)
		}
		return cv1.ConnectorFormState{State: "open"}, transitionBrowser(ctx, tx, f.browserTransition(ctx, "confirm", now), nil)
	})
	if err != nil {
		return out, fmt.Errorf("decide credential browser: %w", err)
	}
	return out, nil
}

func (f connectorForm) matchesBrowserDecision(r cv1.BrowserPairDecision, now time.Time) bool {
	pair := f.browserPairing()
	return r.Pairing.Valid() && pair != nil && *pair == r.Pairing && !f.loopback && f.expires > now.Unix() &&
		f.principal == r.Principal && r.Principal.Valid() && f.binding.Owner == r.Owner && f.binding.Space == r.Space
}
