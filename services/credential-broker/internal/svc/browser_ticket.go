package svc

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const connectorTicketPurpose = "connector-form-browser-ticket"

func (s connectorFormOps) openedBrowserForm(f connectorForm, now time.Time) (cv1.OpenConnectorFormResp, error) {
	out := cv1.OpenConnectorFormResp{State: f.status(now).State, ExpiresAt: f.expires}
	if out.State != "open" {
		return out, nil
	}
	ticket, err := s.deps.Sealer.Open(connectorTicketPurpose, f.binding.Request, f.ticket)
	if err != nil {
		return out, fmt.Errorf("open form ticket: %w", err)
	}
	out.BrowserTicket = string(ticket)
	return out, nil
}

func (s connectorFormOps) verifyFormProof(r cv1.SubmitConnectorFormReq, f connectorForm) bool {
	if r.BrowserSession != "" && r.BrowserTicket == "" && !r.Loopback && !f.loopback {
		session := formSessionHash(f, r.BrowserSession)
		return subtle.ConstantTimeCompare(f.browserSession, session[:]) == 1
	}
	if len(f.ticket) == 0 || len(f.browserSession) != 0 || r.Loopback != f.loopback || r.BrowserTicket == "" {
		return false
	}
	ticket, err := s.deps.Sealer.Open(connectorTicketPurpose, f.binding.Request, f.ticket)
	return err == nil && subtle.ConstantTimeCompare([]byte(r.BrowserTicket), ticket) == 1
}

func formSessionHash(f connectorForm, token string) [32]byte {
	b := f.binding
	return sha256.Sum256([]byte("connector browser session v1\x00" + b.Owner + "\x00" + b.Space + "\x00" + b.Request + "\x00" + token))
}

func (s connectorFormOps) pairBrowserForm(ctx context.Context, r cv1.SubmitConnectorFormReq) (connectorForm, error) {
	f, err := s.loadConnectorForm(ctx, r.Request)
	if herrors.CodeOf(err) == herrors.CodeNotFound {
		return f, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if err != nil {
		return f, err
	}
	const maxPairAttempts = 12
	if !f.canPairBrowser(r, s.deps.Now()) || f.pairFailures >= maxPairAttempts {
		return f, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	if !s.verifyFormProof(r, f) {
		_, err := s.db.ExecContext(ctx, `UPDATE connector_forms SET pair_failures=pair_failures+1
			WHERE request=?1 AND browser_session IS NULL AND pair_failures<?2`, r.Request, maxPairAttempts)
		if err != nil {
			return f, fmt.Errorf("record refused browser pairing: %w", err)
		}
		return f, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	session := formSessionHash(f, r.BrowserSession)
	result, err := s.db.ExecContext(ctx, `UPDATE connector_forms SET browser_session=?2
		WHERE request=?1 AND browser_session IS NULL AND pair_failures<?3 AND expires_at>?4
		AND EXISTS (SELECT 1 FROM fsm_machines WHERE kind='connector-form' AND id=?1 AND state='open')`,
		r.Request, session[:], maxPairAttempts, s.deps.Now().Unix())
	if err := connectorFormWrite(result, err); err != nil {
		return f, fmt.Errorf("pair credential browser: %w", err)
	}
	f.browserSession = session[:]
	return f, nil
}

func (f connectorForm) canPairBrowser(r cv1.SubmitConnectorFormReq, now time.Time) bool {
	return !f.loopback && !r.Loopback && len(r.BrowserSession) >= 26 && len(r.BrowserSession) <= 64 &&
		len(f.browserSession) == 0 && f.state == "open" && f.expires > now.Unix()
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
	if f.expires <= now.Unix() || !s.verifyFormProof(r, f) {
		return f, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return f, nil
}
