package svc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/store"
)

type connectorDeviceOps struct{ connectorOAuthOps }

const deviceSealPurpose = "connector-oauth-device"
const deviceCallTimeout = 8 * time.Second

type deviceLogin struct {
	Binding   cv1.ConnectorBinding
	Profile   cv1.OAuthProfile
	Grant     ev1.DeviceGrant
	ExpiresAt int64
	Revision  int64
}

func (d deviceLogin) prompt() *cv1.DevicePrompt {
	issuer, err := url.Parse(d.Profile.Issuer)
	if err != nil || !d.Grant.Valid() || !d.Grant.AllowsPrompt(issuer) {
		return nil
	}
	return &cv1.DevicePrompt{UserCode: d.Grant.UserCode, VerificationURI: d.Grant.VerificationURI,
		VerificationURIComplete: d.Grant.VerificationURIComplete, VerificationHost: issuer.Host, ExpiresAt: d.ExpiresAt}
}

func (s connectorDeviceOps) oauthFormSnapshot(ctx context.Context, f connectorForm, out cv1.ConnectorFormView) (cv1.ConnectorFormView, error) {
	out.Snapshot.Step = "provider"
	var config oauthForm
	if err := json.Unmarshal(f.oauthProfile, &config); err != nil {
		return out, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	out.DeviceAvailable = config.Profile.DeviceAuthorization != ""
	out.Rights = append(out.Rights, config.Profile.Scopes...)
	state, err := oauthReturnStatus(ctx, s.db, f)
	if err != nil {
		return out, err
	}
	out.Snapshot.Reason = state
	if len(f.deviceLogin) != 0 {
		login, err := s.openDeviceLogin(f)
		if err != nil {
			return out, err
		}
		if login.ExpiresAt > s.deps.Now().Unix() {
			out.Snapshot.Step = "code"
			out.Snapshot.Device = login.prompt()
		} else {
			out.Snapshot.Reason = "device-expired"
		}
	}
	return out, nil
}

func (s connectorDeviceOps) startDeviceAuthorization(ctx context.Context, req cv1.StartConnectorOAuthReq) (cv1.StartConnectorOAuthResp, error) {
	var out cv1.StartConnectorOAuthResp
	f, err := s.claimOAuthStart(ctx, req)
	if err != nil {
		return out, err
	}
	f, existing, err := s.reuseDeviceAuthorization(ctx, f, req)
	if err != nil || existing != nil {
		return cv1.StartConnectorOAuthResp{Device: existing}, err
	}
	login, err := s.requestDeviceGrant(ctx, f)
	if err != nil {
		return out, errors.Join(err, s.failOAuth(ctx, f))
	}
	if err := s.saveDeviceLogin(ctx, f, login); err != nil {
		return out, err
	}
	return cv1.StartConnectorOAuthResp{Device: login.prompt()}, nil
}

func (s connectorDeviceOps) reuseDeviceAuthorization(ctx context.Context, f connectorForm, req cv1.StartConnectorOAuthReq) (connectorForm, *cv1.DevicePrompt, error) {
	if len(f.deviceLogin) == 0 {
		return f, nil, nil
	}
	login, err := s.openDeviceLogin(f)
	if err != nil {
		return f, nil, err
	}
	if login.ExpiresAt > s.deps.Now().Unix() {
		return f, login.prompt(), nil
	}
	if err := s.renewDevice(ctx, f); err != nil {
		return f, nil, err
	}
	req.Revision++
	next, err := s.claimOAuthStart(ctx, req)
	return next, nil, err
}

func (s connectorDeviceOps) requestDeviceGrant(ctx context.Context, f connectorForm) (deviceLogin, error) {
	var config oauthForm
	if err := json.Unmarshal(f.oauthProfile, &config); err != nil || config.Profile.DeviceAuthorization == "" {
		return deviceLogin{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	login := deviceLogin{Binding: f.binding, Profile: config.Profile, Revision: f.revision}
	resp, err := s.callDeviceProvider(ctx, login, "device-start")
	if err != nil {
		return deviceLogin{}, err
	}
	if resp.Device == nil || resp.Device.Interval < 1 {
		return deviceLogin{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	login.Grant = *resp.Device
	if login.prompt() == nil {
		return deviceLogin{}, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	login.ExpiresAt = min(f.expires, s.deps.Now().Unix()+resp.Device.ExpiresIn)
	return login, nil
}

func (s connectorDeviceOps) callDeviceProvider(ctx context.Context, login deviceLogin, action string) (ev1.OAuthProviderResp, error) {
	client, err := s.oauthProvider(ctx)
	if err != nil {
		return ev1.OAuthProviderResp{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, deviceCallTimeout)
	defer cancel()
	req := ev1.OAuthProviderReq{Profile: login.Profile, ClientID: login.Profile.ClientID, Action: action, DeviceCode: login.Grant.DeviceCode}
	out, err := client.OAuthProvider(ctx, req, fmt.Sprintf("%s-%s-%d", login.Binding.Request, action, login.Revision))
	if err != nil {
		return out, fmt.Errorf("authorize connector device: %w", err)
	}
	return out, nil
}

func (s connectorDeviceOps) saveDeviceLogin(ctx context.Context, f connectorForm, login deviceLogin) error {
	blob, err := s.sealOAuth(deviceSealPurpose, f.binding.Request, login)
	if err != nil {
		return err
	}
	now := s.deps.Now()
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // preserve the checked transition
		return oauthMachine.Transition(ctx, tx, oauthRequest(f, "registered", "broker", now), func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			return connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_forms SET device_login=?2, device_next_poll=?3
				WHERE request=?1 AND expires_at>?4 AND attempt_revision=?5 AND EXISTS (
					SELECT 1 FROM fsm_machines WHERE kind='connector-form' AND id=?1 AND state='open')`,
				f.binding.Request, blob, now.Unix()+login.Grant.Interval, now.Unix(), f.revision))
		})
	})
}

func (s connectorDeviceOps) openDeviceLogin(f connectorForm) (deviceLogin, error) {
	var login deviceLogin
	raw, err := s.deps.Sealer.Open(deviceSealPurpose, f.binding.Request, f.deviceLogin)
	if err != nil {
		return login, fmt.Errorf("open connector device authorization: %w", err)
	}
	defer clear(raw)
	if json.Unmarshal(raw, &login) != nil || login.Binding != f.binding || login.prompt() == nil {
		return login, herrors.New(herrors.CodeForbidden, "err.forbidden")
	}
	return login, nil
}

func (s connectorDeviceOps) renewDevice(ctx context.Context, f connectorForm) error {
	return store.ExecTransaction(ctx, s.db, func(tx *sql.Tx) error { //nolint:wrapcheck // preserve the checked transition
		now := s.deps.Now()
		return oauthMachine.Transition(ctx, tx, oauthRequest(f, "renew-device", "broker", now), func(ctx context.Context, tx *sql.Tx, _ fsm.Change) error {
			return connectorFormWrite(tx.ExecContext(ctx, `UPDATE connector_forms SET device_login=NULL, device_next_poll=NULL, attempt_revision=attempt_revision+1
				WHERE request=?1 AND expires_at>?2 AND attempt_revision=?3 AND EXISTS (
					SELECT 1 FROM fsm_machines WHERE kind='connector-form' AND id=?1 AND state='open')`, f.binding.Request, now.Unix(), f.revision))
		})
	})
}
