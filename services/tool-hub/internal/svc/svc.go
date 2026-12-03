// Package svc is tool-hub's HTTP surface and admission core: the
// run-token-verified AdmitCall, Projection and Invoke ops, and the
// receipt ledger behind every decision. Grants and tool selection
// live in the caller's effective spec resolved from spawn-controller
// per request — the hub keeps no policy copy of its own (rules 3-4).
package svc

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	keyring "github.com/letya999/h-hub/contracts/cred/v1"
	ev1 "github.com/letya999/h-hub/contracts/egress/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	mv1 "github.com/letya999/h-hub/contracts/memory/v1"
	modv1 "github.com/letya999/h-hub/contracts/model/v1"
	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	thv1 "github.com/letya999/h-hub/contracts/toolhub/v1"
	wv1 "github.com/letya999/h-hub/contracts/worker/v1"
	"github.com/letya999/h-hub/services/tool-hub/internal/ownerreq"
	"github.com/letya999/h-hub/shared/edges"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/log"
	"github.com/letya999/h-hub/shared/peertls"
)

//go:embed migrations
var migrations embed.FS

// Migrations returns the domain migration set.
func Migrations() fs.FS { return migrations }

// Deps are the hub's collaborators and key material.
type Deps struct {
	WorkerProfiles      map[string]wv1.Profile
	IdentityURL         string
	SpawnURL            string
	ChannelURL          string
	TaskURL             string
	MemoryURL           string
	ModelURL            string
	EgressURL           string
	ReviewedAccess      []ev1.DeclaredAccess
	BrokerURL           string
	WorkspaceDir        string
	SkillProjectionsDir string
	Issuer              ed25519.PublicKey
	OperatorPub         ed25519.PublicKey
	SelfKey             ed25519.PrivateKey
	Edges               edges.Table
	Now                 func() time.Time
	Peer                *peertls.Identity
}

// Server owns the operation table.
type Server struct {
	sub       string
	db        *sql.DB
	deps      Deps
	toks      *idv1.ServiceTokens
	oreq      *ownerreq.Server
	l         *log.L
	workspace workspaceStorage
}

// New builds the server and its owner-request module.
func New(sub string, db *sql.DB, deps Deps, l *log.L) *Server {
	s := &Server{sub: sub, db: db, deps: deps, l: l, workspace: workspaceStorage{dir: deps.WorkspaceDir},
		toks: idv1.NewServiceTokens(deps.IdentityURL, sub, deps.SelfKey, deps.Now)}
	s.oreq = ownerreq.New(db, ownerreq.Deps{
		Now: deps.Now, Mode: specMode{s}, RequestTurn: s.requestTurn,
		ResolveOwner: func(ctx context.Context, channel, external string) (string, error) {
			return resolveRequestOwner(s, ctx, channel, external)
		},
		ChannelClient: func(ctx context.Context) (*cv1.Client, error) { return requestChannel(s, ctx) },
		ApprovedAction: func(ctx context.Context, a ownerreq.ApprovedAction) (string, error) {
			return applyApprovedToolAction(ctx, s, a)
		}}, l)
	return s
}

func (s *Server) requestTurn(ctx context.Context, r tv1.RequestTurnReq) (tv1.RequestTurnResp, error) {
	cl, err := taskClient(s, ctx)
	if err != nil {
		return tv1.RequestTurnResp{}, err
	}
	return cl.GetRequestTurn(ctx, r) //nolint:wrapcheck // preserve the task contract error
}

func taskClient(s *Server, ctx context.Context) (*tv1.Client, error) {
	tok, err := s.toks.Token(ctx, "task-engine")
	if err != nil {
		return nil, fmt.Errorf("task service token: %w", err)
	}
	return &tv1.Client{T: tv1.HTTP{C: httpapi.NewClient(s.deps.TaskURL, tok)}}, nil
}

// specMode resolves config.approvals.mode through the same spec the
// admission path resolves — one policy source.
type specMode struct{ s *Server }

// ApprovalsMode returns the space's configured mode; a spec without
// the leaf behaves as ask.
func (m specMode) ApprovalsMode(ctx context.Context, space string) (string, error) {
	spec, _, err := m.s.spec(ctx, space)
	if err != nil {
		return "", err
	}
	if spec.Config.Approvals.Mode == "" {
		return "ask", nil
	}
	return spec.Config.Approvals.Mode, nil
}

// Mux mounts /v1 ops and /healthz. Admission ops verify run tokens;
// owner-request ops take run or service tokens per op (the answer op
// is service-only — an agent never answers).
func (s *Server) Mux() *http.ServeMux {
	mux := http.NewServeMux()
	ops := thv1.Ops(thv1.Handlers{
		Connectors: connectorHandlers(s),
		AdmitCall:  s.admitCall, Projection: s.projection, Invoke: s.invoke,
		MemoryContext: func(ctx context.Context, r thv1.MemoryContextReq) (mv1.RecallResp, error) {
			return memoryContext(s, ctx, r)
		},
		SkillPrompt: func(ctx context.Context, r thv1.SkillPromptReq) (thv1.SkillPromptResp, error) {
			return skillPrompt(s, ctx, r)
		},
		NotifyProjection: s.notifyProjection})
	runVer := httpapi.RunVerifier(s.deps.Issuer, s.deps.Now)
	svcVer := httpapi.ServiceVerifier(s.deps.Issuer, s.sub, s.deps.Edges, s.deps.Now)
	ownerVer := httpapi.EdgeVerifier(s.deps.Issuer, "owner", s.sub, s.deps.Edges, s.deps.Now)
	opVer := httpapi.EdgeVerifier(s.deps.OperatorPub, "operator", s.sub, s.deps.Edges, s.deps.Now)
	ops[thv1.FormProgressOp] = thv1.ConnectorFormProgressHandler(func(ctx context.Context, req keyring.FormProgressReq) (keyring.ConnectorFormState, error) {
		return connectorProgress(ctx, s, req)
	})
	dual := func(r *http.Request) (httpapi.Principal, error) {
		if p, err := runVer(r); err == nil {
			return p, nil
		}
		return svcVer(r)
	}
	for name, op := range ops {
		v := runVer
		switch name {
		case "Projection":
			v = dual
		case "NotifyProjection", thv1.FormProgressOp:
			v = svcVer
		case "RecipeImport":
			v = opVer
		case "ListConnectors", "DeleteConnector":
			v = ownerVer
		}
		mux.Handle("/v1/"+name, httpapi.HandleAuth(v,
			func(w http.ResponseWriter, r *http.Request, _ httpapi.Principal) error {
				return s.opErr(w, r, name, op)
			}))
	}
	verOf := map[string]httpapi.Verifier{"AnswerRequest": svcVer, "BindRequest": svcVer}
	for name, op := range orv1.Ops(s.oreq.Handlers()) {
		op := op
		v := verOf[name]
		if v == nil {
			v = dual
		}
		mux.Handle("/v1/"+name, httpapi.HandleAuth(v,
			func(w http.ResponseWriter, r *http.Request, _ httpapi.Principal) error {
				return s.opErr(w, r, name, op)
			}))
	}
	mux.HandleFunc("/healthz", s.healthz)
	mountWorkspace(s, mux, svcVer)
	mountRegistry(s, mux)
	return mux
}

// Loops runs tool-hub's effect executors and sweepers.
func (s *Server) Loops(ctx context.Context, l *log.L) {
	go sweepTerminals(s, ctx, l)
	go connectorFinalizerLoop(s, ctx, l)
	s.oreq.Loops(ctx, l)
}

func (s *Server) opErr(w http.ResponseWriter, r *http.Request,
	name string, op httpapi.Handler) error {
	if name == "Invoke" {
		r = modv1.ForwardRun(r, s.deps.ModelURL)
	}
	if err := op(w, r); err != nil {
		if s.l != nil {
			s.l.Error(r.Context(), "op "+name, err)
		}
		return err
	}
	return nil
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		httpapi.WriteJSON(w, map[string]string{"status": "down"})
		return
	}
	httpapi.WriteJSON(w, map[string]string{"status": "ok"})
}

// resolveOwner maps a channel binding to its verified owner via
// identity — the only proof an answer may lean on.
func resolveRequestOwner(s *Server, ctx context.Context, channel, external string) (string, error) {
	tok, err := s.toks.Token(ctx, "identity-hub")
	if err != nil {
		return "", fmt.Errorf("identity token: %w", err)
	}
	cl := &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(s.deps.IdentityURL, tok)}}
	res, err := cl.Resolve(ctx, idv1.ResolveReq{Channel: channel, External: external})
	if err != nil {
		return "", fmt.Errorf("binding resolve: %w", err)
	}
	return res.Owner, nil
}

// channelClient builds a channel-hub client with a service token.
func requestChannel(s *Server, ctx context.Context) (*cv1.Client, error) {
	tok, err := s.toks.Token(ctx, "channel-hub")
	if err != nil {
		return nil, fmt.Errorf("channel token: %w", err)
	}
	return &cv1.Client{T: cv1.HTTP{
		C: httpapi.NewClient(s.deps.ChannelURL, tok)}}, nil
}
