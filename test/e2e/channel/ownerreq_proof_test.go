//go:build hhube2e

package channel

import (
	"context"
	"fmt"
	"testing"
	"time"

	cv1 "github.com/letya999/h-hub/contracts/channel/v1"
	idv1 "github.com/letya999/h-hub/contracts/identity/v1"
	orv1 "github.com/letya999/h-hub/contracts/ownerreq/v1"
	tv1 "github.com/letya999/h-hub/contracts/task/v1"
	"github.com/letya999/h-hub/shared/auth"
	herrors "github.com/letya999/h-hub/shared/errors"
	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/locale"
	"github.com/letya999/h-hub/shared/testkit"
	. "github.com/letya999/h-hub/test/e2e/harness"
)

// svcToolClient mints the service -> tool-hub edge token the same way
// the stack does and builds the owner-request client carrying it.
func svcToolClient(t *testing.T, service, mark string) *orv1.Client {
	t.Helper()
	key, err := auth.LoadPrivateKey("/etc/hhub/services/" + service + "/service.key")
	if err != nil {
		t.Fatalf("%s key: %v", service, err)
	}
	id := &idv1.Client{T: idv1.HTTP{C: httpapi.NewClient(IdentityURL, "")}}
	tok, err := id.IssueServiceToken(context.Background(), service, "tool-hub",
		Idem("svc-tool", service, mark), key)
	if err != nil {
		t.Fatalf("service token: %v", err)
	}
	return &orv1.Client{T: orv1.HTTP{C: httpapi.NewClient(ToolURL, tok.Token)}}
}

// runReqClient mints a run token — the agent's identity — and builds
// the owner-request client with it.
func runReqClient(t *testing.T, scope OwnerSpace, job, run string) *orv1.Client {
	t.Helper()
	token := mintOwnerRequestRun(t, scope, job, run, "digest")
	return &orv1.Client{T: orv1.HTTP{C: httpapi.NewClient(ToolURL, token)}}
}

func mintOwnerRequestRun(t *testing.T, scope OwnerSpace, job, run, digest string) string {
	t.Helper()
	return MintRunToken(t, scope, job, run, digest)
}

// linkedOwner registers one mock owner and returns its handle.
func linkedOwner(t *testing.T, mark string) (string, string) {
	t.Helper()
	owner := "mock_orp_" + mark + Nonce
	space, code := AddUser(t, owner)
	if _, err := MockClient(t, owner, "Inject").Inject(context.Background(),
		cv1.InjectReq{External: owner, UpdateID: Idem("link", mark), Text: "/start " + code}); err != nil {
		t.Fatalf("link inject: %v", err)
	}
	WaitMock(t, owner, 0, "Account linked", 10*time.Second)
	return owner, space
}

func openRunQuestion(t *testing.T, owner, space, mark string, ttl int64) (string, string) {
	t.Helper()
	ctx := t.Context()
	scope := OwnerSpace{Owner: owner, Space: space}
	job, err := TaskClient(t, scope).CreateJob(ctx, tv1.CreateJobReq{Space: space,
		Conversation: Idem("questions", mark), Input: "slow:30000 finished", Idem: Idem("questions", mark)})
	if err != nil {
		t.Fatal(err)
	}
	WaitJob(t, scope, job.ID, "running", 2*time.Minute)
	var run string
	if err := AdminDB(t, "task_engine").QueryRowContext(ctx,
		"SELECT id FROM runs WHERE job=$1", job.ID).Scan(&run); err != nil {
		t.Fatal(err)
	}
	res, err := runReqClient(t, scope, job.ID, run).CreateRequest(ctx, orv1.CreateReq{
		Kind: orv1.KindQuestion, Prompt: "pick?", TTLSec: ttl})
	if err != nil || res.State != orv1.StatePending {
		t.Fatalf("open run question: %+v %v", res, err)
	}
	return res.Request, job.ID
}

func openConnectorApproval(f *workspaceProof, target, recipe string) string {
	f.t.Helper()
	call := workspaceCall{"connectors_begin",
		fmt.Sprintf(`{"recipe":%q,"target":%q}`, recipe, target)}
	steps := []workspaceStep{
		{Calls: []workspaceCall{call}},
		{ToolResult: `"state":"pending"`, Respond: "waiting for approval"},
	}
	input := f.load(target, steps)
	f.chat(target, input, "Connect local target "+target)
	var id string
	var seconds int
	err := AdminDB(f.t, "tool_hub").QueryRowContext(f.t.Context(), `SELECT q.id,extract(epoch FROM m.deadline_at-q.created_at)::int
		FROM owner_requests q JOIN fsm.machines m ON m.kind='owner_request' AND m.id=q.id
		WHERE q.owner=$1 AND q.space=$2 AND q.kind='approval' AND starts_with(q.action_key,$3)`,
		f.scope.Owner, f.scope.Space, "durable/external-connector/"+target+"/").Scan(&id, &seconds)
	if err != nil || seconds < 295 || seconds > 300 {
		f.t.Fatalf("expected a five-minute connector approval: %ds, %v", seconds, err)
	}
	return id
}

func openDeliveredQuestion(f *workspaceProof, mark string) string {
	f.t.Helper()
	const question = "pick a proof color?"
	input := f.load(mark, []workspaceStep{
		{Calls: []workspaceCall{{"ask", `{"question":"pick a proof color?"}`}}},
		{ToolResult: `"state":"pending"`, Respond: "waiting for a color"},
		{Expect: "\n\n[owner request answered: blue]", Respond: "color recorded"},
	})
	f.chat(mark, input, question)
	var id string
	if err := AdminDB(f.t, "tool_hub").QueryRowContext(f.t.Context(), `SELECT id FROM owner_requests
		WHERE owner=$1 AND space=$2 AND kind='question' AND prompt=$3`,
		f.scope.Owner, f.scope.Space, question).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func TestOwnerApprovalOutcomes(t *testing.T) {
	t.Parallel()
	mark := "appr"
	f := newWorkspaceProof(t, "mock_orp_"+mark+Nonce)
	f.activate("user", `{"grants":{"allow":["tools.use"]}}`)
	f.activate("platform", `{"tools":{"core":["probe","ownerreq","connectors"]},"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]}}`)
	f.activate("user", `{"grants":{"allow":["tools.use","connectors.manage","connectors.use","connectors.review"]},"config":{"approvals":{"mode":"ask"}},"tools":{"connectors":["approval-yes","approval-no"]}}`)
	recipe := importReferenceRecipe(t, "reference-time").Ref()
	owner := f.scope.Owner
	cl := svcToolClient(t, "task-engine", mark)
	yesID := openConnectorApproval(f, "approval-yes", recipe)
	cursor := f.cursor
	f.chat("second-thread", "/new", "New conversation started.")
	noID := openConnectorApproval(f, "approval-no", recipe)
	next := f.cursor
	if _, err := MockClient(t, owner, "Inject").Inject(context.Background(),
		cv1.InjectReq{External: owner, UpdateID: Idem("yes"), Text: "1", ReplyTo: cursor}); err != nil {
		t.Fatal(err)
	}
	testkit.Poll(t, 30*time.Second, 250*time.Millisecond, func() bool {
		res, err := cl.GetRequest(context.Background(), orv1.GetReq{Request: yesID})
		return err == nil && res.State == "answered" && res.Answer == "yes"
	})
	accepted := WaitMock(t, owner, next, locale.T(locale.EN, "channel.request-accepted"), 30*time.Second)
	if _, err := MockClient(t, owner, "Inject").Inject(context.Background(),
		cv1.InjectReq{External: owner, UpdateID: Idem("repeated-yes"), Text: "1", ReplyTo: cursor}); err != nil {
		t.Fatal(err)
	}
	WaitMock(t, owner, accepted, locale.T(locale.EN, "channel.request-closed"), 30*time.Second)
	pending, err := cl.GetRequest(context.Background(), orv1.GetReq{Request: noID})
	if err != nil || pending.State != "pending" {
		t.Fatalf("repeated answer touched the next request: %+v %v", pending, err)
	}
	if _, err := MockClient(t, owner, "Inject").Inject(context.Background(),
		cv1.InjectReq{External: owner, UpdateID: Idem("no"), Text: "2", ReplyTo: next}); err != nil {
		t.Fatal(err)
	}
	testkit.Poll(t, 30*time.Second, 250*time.Millisecond, func() bool {
		res, err := cl.GetRequest(context.Background(), orv1.GetReq{Request: noID})
		return err == nil && res.State == "denied"
	})
}

func TestOwnerRequestSelfAnswer(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.owner-request-self-answer")
	mark := "self"
	f := newWorkspaceProof(t, "mock_orp_"+mark+Nonce)
	owner := f.scope.Owner
	id := openDeliveredQuestion(f, mark)
	var job, run string
	if err := AdminDB(t, "tool_hub").QueryRowContext(t.Context(),
		"SELECT job,run FROM owner_requests WHERE id=$1", id).Scan(&job, &run); err != nil {
		t.Fatal(err)
	}
	agent := runReqClient(t, f.scope, job, run)
	_, err := agent.AnswerRequest(context.Background(), orv1.AnswerReq{
		Request: id, Channel: "mock", External: owner, Answer: "blue"})
	testkit.Deny(t, "sys.owner-request-self-answer",
		herrors.CodeOf(err) == herrors.CodeForbidden || herrors.CodeOf(err) == herrors.CodeUnauthorized)
}

// The run creates requests but never reports their IDs to task-engine.
func TestFinishedJobRetractsUnreportedRequests(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.seam-onesided")
	ctx := context.Background()
	owner, space := linkedOwner(t, "orphan")
	scope := OwnerSpace{Owner: owner, Space: space}
	job, err := TaskClient(t, scope).CreateJob(ctx, tv1.CreateJobReq{Space: space,
		Conversation: Idem("orphan"), Input: "slow:12000 finished", Idem: Idem("orphan")})
	if err != nil {
		t.Fatal(err)
	}
	WaitJob(t, scope, job.ID, "running", 2*time.Minute)
	var run string
	if err := AdminDB(t, "task_engine").QueryRowContext(ctx,
		"SELECT id FROM runs WHERE job=$1", job.ID).Scan(&run); err != nil {
		t.Fatal(err)
	}
	agent := runReqClient(t, scope, job.ID, run)
	for range 2 {
		r, err := agent.CreateRequest(ctx, orv1.CreateReq{Kind: "question", Prompt: "still needed?", TTLSec: 300})
		if err != nil || r.State != "pending" {
			t.Fatalf("create request: %+v %v", r, err)
		}
	}
	if j := WaitJob(t, scope, job.ID, "succeeded", time.Minute); j.Result != "answer: finished" {
		t.Fatalf("unexpected job result: %+v", j)
	}
	db := AdminDB(t, "tool_hub")
	var id string
	testkit.Poll(t, 15*time.Second, 250*time.Millisecond, func() bool {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(DISTINCT q.id), COALESCE(min(q.id),'')
			FROM owner_requests q JOIN fsm.machines m ON m.kind='owner_request' AND m.id=q.id
			JOIN fsm.outbox f ON f.machine_id=q.id AND f.topic='retract-request' AND f.done_at IS NOT NULL
			WHERE q.job=$1 AND m.state='expired'`, job.ID).Scan(&n, &id); err != nil {
			t.Fatal(err)
		}
		return n == 2
	})
	_, err = svcToolClient(t, "channel-hub", "orphan").AnswerRequest(ctx,
		orv1.AnswerReq{Request: id, Channel: "mock", External: owner, Answer: "too late"})
	testkit.Deny(t, "sys.seam-onesided", herrors.CodeOf(err) == herrors.CodeConflict)
}

func TestOwnerAnswerSingleUse(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.owner-request-single-use")
	mark := "once"
	f := newWorkspaceProof(t, "mock_orp_"+mark+Nonce)
	owner := f.scope.Owner
	id := openDeliveredQuestion(f, mark)
	ch := svcToolClient(t, "channel-hub", mark)
	if _, err := ch.AnswerRequest(context.Background(), orv1.AnswerReq{
		Request: id, Channel: "mock", External: owner, Answer: "blue"}); err != nil {
		t.Fatalf("first answer must be accepted: %v", err)
	}
	_, err := ch.AnswerRequest(context.Background(), orv1.AnswerReq{
		Request: id, Channel: "mock", External: owner, Answer: "red"})
	testkit.Deny(t, "sys.owner-request-single-use",
		herrors.CodeOf(err) == herrors.CodeConflict || herrors.CodeOf(err) == herrors.CodeForbidden)
}

func TestOwnerRequestExpiry(t *testing.T) {
	t.Parallel()
	testkit.Req(t, "sys.owner-request-timeout")
	mark := "ttl"
	owner, space := linkedOwner(t, mark)
	cl := svcToolClient(t, "task-engine", mark)
	id, job := openRunQuestion(t, owner, space, mark, 5)
	testkit.Poll(t, 30*time.Second, 500*time.Millisecond, func() bool {
		res, err := cl.GetRequest(context.Background(), orv1.GetReq{Request: id})
		return err == nil && res.State == "expired"
	})
	running, err := TaskClient(t, OwnerSpace{Owner: owner, Space: space}).GetJob(t.Context(), tv1.GetJobReq{ID: job})
	if err != nil || running.Job.State != "running" {
		t.Fatalf("question must expire before its originating job ends: %+v %v", running, err)
	}
	ch := svcToolClient(t, "channel-hub", mark)
	_, err = ch.AnswerRequest(context.Background(), orv1.AnswerReq{
		Request: id, Channel: "mock", External: owner, Answer: "late"})
	testkit.Deny(t, "sys.owner-request-timeout",
		herrors.CodeOf(err) == herrors.CodeConflict || herrors.CodeOf(err) == herrors.CodeForbidden)
}
