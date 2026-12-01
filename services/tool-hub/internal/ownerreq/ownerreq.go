// Package ownerreq owns human requests and their single-use answers.
package ownerreq

import (
	"context"
	"database/sql"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	"github.com/letya999/h-hub/shared/fsm"
	"github.com/letya999/h-hub/shared/log"
)

const (
	requestMachineKind = "owner_request"
	// ceiling bounds the machine deadline; a request's own TTL arms
	// inside it at create.
	ceiling = 10 * time.Minute
	// maxTTL caps a per-request TTL below the runtime idle deadline
	// so a waiting run never outlives its container.
	maxTTL = 5 * time.Minute
	// defaultTTL is the ask/choose tool deadline.
	defaultTTL = 2 * time.Minute
)

// ModeResolver reads the spec's config.approvals.mode; svc's spec
// resolution satisfies it.
type ModeResolver interface {
	ApprovalsMode(ctx context.Context, space string) (string, error)
}

// Deps are the module's collaborators.
type Deps struct {
	ResolveOwner   func(context.Context, string, string) (string, error)
	ChannelClient  func(context.Context) (*cv1.Client, error)
	Now            func() time.Time
	Mode           ModeResolver
	RequestTurn    func(context.Context, tv1.RequestTurnReq) (tv1.RequestTurnResp, error)
	ApprovedAction func(context.Context, ApprovedAction) (string, error)
}

// Server owns the request machine and delivery effects.
type Server struct {
	db   *sql.DB
	m    *fsm.Machine
	deps Deps
	l    *log.L
}

func New(db *sql.DB, deps Deps, l *log.L) *Server {
	m, err := fsm.New(fsm.Spec{
		Kind:  requestMachineKind,
		Final: []string{"answered", "denied", "expired"},
		Edges: []fsm.Edge{
			{From: "pending", Event: "answer", To: "answered"},
			{From: "pending", Event: "deny", To: "denied"},
			{From: "pending", Event: "expire", To: "expired"},
		},
		Deadlines: map[string]fsm.Deadline{
			"pending": {Event: "expire", Actor: "owner_request", TTL: ceiling},
		},
	})
	if err != nil {
		panic("ownerreq machine: " + err.Error())
	}
	return &Server{db: db, m: m, deps: deps, l: l}
}
