// Package svc is credential-broker's HTTP surface and storage core:
// the SQLCipher database, the envelope seal over credential values,
// the short-lease disclosure path and the operator write path
// (blueprint 2.9).
package svc

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"maps"
	"net/http"
	"time"

	credv1 "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	sv1 "github.com/letya999/h-hub/contracts/spawn/v1"
	"github.com/letya999/h-hub/shared/edges"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/seal"
)

// Deps are the broker's collaborators and key material. The SEAL KEK
// is loaded outside the volume; the database key is applied by
// openDB, not kept here.
type Deps struct {
	Issuer         ed25519.PublicKey // verifies service tokens
	OperatorPub    ed25519.PublicKey // verifies operator tokens
	WorkerAttestor ed25519.PublicKey
	SelfKey        ed25519.PrivateKey
	EdgeTab        edges.Table
	AcquireRefs    map[string]map[string]bool
	Sealer         *seal.Seal
	DBPath         string // for the VACUUM INTO snapshot destination
	Now            func() time.Time
	OAuthClient    func(context.Context) (ev1.Client, error)
	Progress       func(context.Context, credv1.FormProgressReq) (credv1.ConnectorFormState, error)
	CheckGrant     func(context.Context, sv1.CheckGrantReq) (sv1.CheckGrantResp, error)
	Sources        *ConnectorSources
}

// Server owns the operation table.
type Server struct {
	sub    string
	db     *sql.DB
	deps   Deps
	leases *leaseBook
	l      *log.L
	intake fsm.Wake
}

// New builds the server over an already-activated database.
func New(sub string, db *sql.DB, deps Deps, l *log.L) *Server {
	return &Server{sub: sub, db: db, deps: deps,
		leases: newLeaseBook(), l: l}
}

// Mux mounts /v1 ops and /healthz. Acquire and Revoke take a service
// token on a declared edge; the operator ops take an operator token —
// only host-side tooling holds the operator key, which is what makes
// the write path host-only.
func (s *Server) Mux() *http.ServeMux {
	mux := http.NewServeMux()
	ops := credv1.Ops(s.handlers())
	svcVer := httpapi.ServiceVerifier(s.deps.Issuer, s.sub,
		s.deps.EdgeTab, s.deps.Now)
	opVer := httpapi.EdgeVerifier(s.deps.OperatorPub, "operator", s.sub,
		s.deps.EdgeTab, s.deps.Now)
	for _, name := range []string{"Acquire", "Revoke", "AcquireSkill"} {
		mux.Handle("/v1/"+name, httpapi.HandleAuth(svcVer, credentialServiceOp(name, ops[name])))
	}
	forms := connectorFormOps{s}
	formOps := credv1.ConnectorFormOps(forms.connectorForms(), forms.connectorFormView, forms.forgetConnectorCredential,
		func(ctx context.Context, r credv1.WorkerCredentialReq) (credv1.WorkerCredential, error) {
			return sealWorkerCredential(forms, ctx, r)
		})
	formOps["ObserveConnectorUse"] = credv1.ConnectorSettlementOp(s.settleConnectorUse)
	formOps["DecideConnectorBrowser"] = credv1.BrowserPairDecisionOp(forms.decideConnectorBrowser)
	formOps["RejectConnectorAccount"] = credv1.RejectConnectorAccountOp(func(ctx context.Context, r credv1.RejectConnectorAccountReq) (credv1.ConnectorFormState, error) {
		return rejectConnectorAccount(ctx, forms, r)
	})
	oauth := connectorOAuthOps{forms}
	maps.Copy(formOps, credv1.ConnectorOAuthOps(oauth.startConnectorOAuth, oauth.completeConnectorOAuth))
	for name, op := range formOps {
		mux.Handle("POST /v1/"+name, httpapi.HandleAuth(svcVer,
			func(w http.ResponseWriter, r *http.Request, _ httpapi.Principal) error {
				switch name {
				case "ConnectorFormState", "ConnectorFormAccounts", "ConnectorFormView":
				default:
					defer s.intake.Signal()
				}
				return op(w, r)
			}))
	}
	for _, name := range []string{"SetSecret", "ListConnections", "Snapshot", "BindSkill", "SetSkillCredential"} {
		op := ops[name]
		mux.Handle("/v1/"+name, httpapi.HandleAuth(opVer,
			func(w http.ResponseWriter, r *http.Request, _ httpapi.Principal) error {
				return op(w, r)
			}))
	}
	mux.HandleFunc("/healthz", s.healthz)
	return mux
}

func credentialServiceOp(name string, op httpapi.Handler) httpapi.AuthHandler {
	return func(w http.ResponseWriter, r *http.Request, p httpapi.Principal) error {
		if name == "Acquire" && p.Sub == "egress-gateway" && r.TLS == nil {
			return herrors.New(herrors.CodeForbidden, "err.forbidden")
		}
		return op(w, r)
	}
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		httpapi.WriteJSON(w, map[string]string{"status": "down"})
		return
	}
	httpapi.WriteJSON(w, map[string]string{"status": "ok"})
}
