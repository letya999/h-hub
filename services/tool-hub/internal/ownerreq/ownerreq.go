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
	approvedEffect     = "apply-approved-action"
	ceiling            = 10 * time.Minute
	maxTTL             = 5 * time.Minute
	defaultTTL         = 2 * time.Minute
)

// ModeResolver reads the effective approvals.mode.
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

type Server struct {
	db   *sql.DB
	m    *fsm.Machine
	deps Deps
	l    *log.L
	wake fsm.Wake
}

func New(db *sql.DB, deps Deps, l *log.L) *Server {
	m, err := fsm.New(fsm.Spec{
		Kind:  requestMachineKind,
		Final: []string{"answered", "denied", "expired", "failed"},
		Edges: []fsm.Edge{
			{From: "pending", Event: "answer", To: "answered"},
			{From: "pending", Event: "deny", To: "denied"},
			{From: "pending", Event: "expire", To: "expired"},
			{From: "pending", Event: "approve", To: "applying"},
			{From: "applying", Event: "finish", To: "answered"},
			{From: "applying", Event: "fail", To: "failed"},
		},
		Deadlines: map[string]fsm.Deadline{
			"pending":  {Event: "expire", Actor: requestMachineKind, TTL: ceiling},
			"applying": {Event: "fail", Actor: requestMachineKind, TTL: ceiling},
		},
	})
	if err != nil {
		panic("ownerreq machine: " + err.Error())
	}
	return &Server{db: db, m: m, deps: deps, l: l}
}
