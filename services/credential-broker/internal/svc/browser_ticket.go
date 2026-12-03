package svc

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
)

const connectorTicketPurpose = "connector-form-browser-ticket"

func (s connectorFormOps) newBrowserTicket(r cv1.OpenConnectorFormReq) ([]byte, error) {
	if !r.Loopback {
		return nil, nil
	}
	ticket, err := s.deps.Sealer.Seal(connectorTicketPurpose, r.Binding.Request, []byte(rand.Text()))
	if err != nil {
		return nil, fmt.Errorf("seal form ticket: %w", err)
	}
	return ticket, nil
}

func (s connectorFormOps) openedBrowserForm(r cv1.OpenConnectorFormReq, f connectorForm, now time.Time) (cv1.OpenConnectorFormResp, error) {
	out := cv1.OpenConnectorFormResp{State: f.status(now).State}
	if r.Loopback != (len(f.ticket) != 0) {
		return out, herrors.New(herrors.CodeConflict, "err.stale")
	}
	if !r.Loopback || out.State != "open" {
		return out, nil
	}
	ticket, err := s.deps.Sealer.Open(connectorTicketPurpose, f.binding.Request, f.ticket)
	if err != nil {
		return out, fmt.Errorf("open form ticket: %w", err)
	}
	out.BrowserTicket = string(ticket)
	return out, nil
}

func (s connectorFormOps) verifyFormProof(r cv1.SubmitConnectorFormReq, f connectorForm, now time.Time, key ed25519.PublicKey) bool {
	if len(f.ticket) == 0 {
		return r.BrowserTicket == "" && verifyTelegramForm(r.InitData, f, now, key)
	}
	ticket, err := s.deps.Sealer.Open(connectorTicketPurpose, f.binding.Request, f.ticket)
	return err == nil && r.InitData == "" && subtle.ConstantTimeCompare([]byte(r.BrowserTicket), ticket) == 1
}

func (s connectorFormOps) pairedConnectorForm(ctx context.Context, r cv1.SubmitConnectorFormReq, key ed25519.PublicKey) (connectorForm, error) {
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
	if f.expires <= now.Unix() || !s.verifyFormProof(r, f, now, key) {
		return f, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return f, nil
}
