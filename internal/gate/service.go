package gate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"buf.build/go/protovalidate"
	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	machinev1 "github.com/empowill/djinn/gen/go/machine/v1"
	"github.com/empowill/djinn/gen/go/machine/v1/machinev1connect"
	"github.com/empowill/djinn/internal/machine"
	"github.com/empowill/djinn/internal/plan"
	djinnserver "github.com/empowill/djinn/internal/server"
)

// Handler returns the Connect handler of GateService on g, and its path prefix.
func Handler(g *Gates, opts ...HandlerOption) (string, http.Handler) {
	s := &service{g: g}
	for _, o := range opts {
		o(s)
	}
	return machinev1connect.NewGateServiceHandler(s, connect.WithInterceptors(plan.WorkerGuard, plan.Validate))
}

type service struct {
	machinev1connect.UnimplementedGateServiceHandler
	g    *Gates
	past Past
}

// Hold takes the gate, says why it waits, then that it holds it, and gives it back when the call ends: the
// client is done, interrupted or gone, or djinn up stops. When Djinn takes it back first (its holder's process
// ended, or its timeout passed), the stream says so and ends.
func (s *service) Hold(
	ctx context.Context, req *connect.Request[machinev1.GateServiceHoldRequest],
	stream *connect.ServerStream[machinev1.GateServiceHoldResponse],
) error {
	// The validating interceptor only sees unary calls.
	if err := protovalidate.Validate(req.Msg); err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	if caller := plan.CallerFromContext(ctx); caller != nil {
		if req.Msg.TaskId == "" {
			req.Msg.TaskId = caller.TaskID
		} else if req.Msg.TaskId != caller.TaskID {
			return connect.NewError(connect.CodePermissionDenied, fmt.Errorf("a worker can only hold a gate for its own task (%s)", caller.TaskID))
		}
	}
	name := Name(req.Msg.GetName())
	hold, err := s.g.Take(ctx, Request{
		Name: name, TaskID: req.Msg.GetTaskId(), What: req.Msg.GetWhat(), Dir: req.Msg.GetDirectory(),
		PID: int(req.Msg.GetPid()), Timeout: time.Duration(req.Msg.GetTimeoutSeconds()) * time.Second,
		Beside: req.Msg.GetBeside(),
	}, func(why string) {
		_ = stream.Send(&machinev1.GateServiceHoldResponse{State: machinev1.GateState_GATE_STATE_WAITING, Reason: why})
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return status(err)
	}
	defer hold.Give()
	if plan.CallerFromContext(ctx) != nil {
		// A worker's command: it runs as long as the gate is held, and must not outlive djinn up.
		defer s.g.tracked(int(req.Msg.GetPid()), req.Msg.GetTaskId())()
	}
	if err := stream.Send(&machinev1.GateServiceHoldResponse{State: machinev1.GateState_GATE_STATE_HELD, Reason: "gate " + name + " held"}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return nil
	case <-hold.Done():
		return stream.Send(&machinev1.GateServiceHoldResponse{
			State: machinev1.GateState_GATE_STATE_TAKEN_BACK, Reason: "gate " + name + " taken back: " + hold.TakenBack(),
		})
	}
}

// Admit admits a command of a worker's Bash before it runs: it says why it waits, then that it is admitted, and ends;
// the admission is held until the shell that runs the command, found among the agent's processes, ends.
func (s *service) Admit(
	ctx context.Context, req *connect.Request[machinev1.GateServiceAdmitRequest],
	stream *connect.ServerStream[machinev1.GateServiceAdmitResponse],
) error {
	if err := protovalidate.Validate(req.Msg); err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	taskID, err := ownTask(ctx, req.Msg.GetTaskId())
	if err != nil {
		return err
	}
	agent, match := int(req.Msg.GetAgentPid()), req.Msg.GetMatch()
	hold, err := s.g.Take(ctx, Request{
		Shared: true, TaskID: taskID, What: req.Msg.GetWhat(), Dir: req.Msg.GetDirectory(), Caller: agent,
		Find: func(skip func(int) bool) int { return machine.FindCommand(agent, match, skip) },
	}, func(why string) {
		_ = stream.Send(&machinev1.GateServiceAdmitResponse{State: machinev1.GateState_GATE_STATE_WAITING, Reason: why})
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil //nolint:nilerr // The hook left while it waited: nothing to answer.
		}
		return status(err)
	}
	// Held until the command's shell ends (keep), not until this call does: the hook ends now, and the command runs.
	// What it waited for, each reason with its own time: the last reason told, named as it began, would be stale (W174).
	return stream.Send(&machinev1.GateServiceAdmitResponse{
		State: machinev1.GateState_GATE_STATE_HELD, Reason: cmp.Or(hold.Waited(), "admitted"),
	})
}

// Share makes the hold of a gate alone that the caller runs under shared, keeping its place (Gates.Share): a worker's
// own task's only. One that the caller does not run under is refused, a failed precondition saying why.
//
// The caller is the process at the other end of the socket when the system tells it (a Unix socket on Linux and
// macOS), whatever pid the request claims: a worker that does not run under the hold cannot share it by naming the
// holder's process. Over TCP (Windows, djinn up --browser, a build without the window) the system does not tell it: the
// pid the request names is taken on its word, and the hold is shared all the same, marked unverified in the list of
// the gates and logged (Q857 A). Neither is a security boundary: a worker runs as the same user as the holder, and can
// end it, which gives the gate back. The check stops a worker from naming a process that is not its own by mistake or
// on the cheap, and the mark says where nothing checked it.
func (s *service) Share(
	ctx context.Context, req *connect.Request[machinev1.GateServiceShareRequest],
) (*connect.Response[machinev1.GateServiceShareResponse], error) {
	taskID, err := ownTask(ctx, req.Msg.GetTaskId())
	if err != nil {
		return nil, err
	}
	pid := djinnserver.PeerPIDFromContext(ctx)
	unverified := pid == 0
	if unverified {
		pid = int(req.Msg.GetPid())
	}
	name, holder, already, err := s.g.Share(ctx, taskID, req.Msg.GetName(), pid, unverified)
	if err != nil {
		return nil, status(err)
	}
	return connect.NewResponse(&machinev1.GateServiceShareResponse{
		Name: name, Holder: holder, Already: already, Unverified: unverified,
	}), nil
}

// status is the Connect error of a request the gates did not grant: a request refused rather than wait for its own
// task is a failed precondition, its reason the message the caller prints (djinn gate run) or denies the command with
// (djinn gate hook).
func status(err error) error {
	if refused, ok := errors.AsType[*RefusedError](err); ok {
		return connect.NewError(connect.CodeFailedPrecondition, refused)
	}
	return plan.Status(err)
}

// ownTask is the task a call names, a worker's own when it names none; a worker naming another's is refused.
func ownTask(ctx context.Context, taskID string) (string, error) {
	caller := plan.CallerFromContext(ctx)
	switch {
	case caller == nil:
		return taskID, nil
	case taskID == "":
		return caller.TaskID, nil
	case taskID != caller.TaskID:
		return "", connect.NewError(connect.CodePermissionDenied, fmt.Errorf("a worker's command is admitted for its own task only (%s)", caller.TaskID))
	}
	return taskID, nil
}

func (s *service) List(
	context.Context, *connect.Request[machinev1.GateServiceListRequest],
) (*connect.Response[machinev1.GateServiceListResponse], error) {
	res := &machinev1.GateServiceListResponse{}
	for _, st := range s.g.List() {
		gate := &machinev1.Gate{
			Name: st.Name, Holder: st.Holder, HolderTaskId: st.HolderTaskID, TakesSlot: st.TakesSlot, Resources: st.Use,
			Ifrit: st.Ifrit, Project: st.Project,
		}
		for _, w := range st.Waiters {
			gate.Waiters = append(gate.Waiters, &machinev1.GateWaiter{Who: w.Who, TaskId: w.TaskID, Project: w.Project})
		}
		for _, sh := range st.Sharers {
			gate.Sharers = append(gate.Sharers, &machinev1.GateSharer{
				Who: sh.Who, TaskId: sh.TaskID, Project: sh.Project, Unverified: sh.Unverified,
			})
		}
		if !st.Since.IsZero() {
			gate.Since = timestamppb.New(st.Since)
		}
		if !st.Since.IsZero() && !st.Until.IsZero() {
			gate.ExpireTime = timestamppb.New(st.Until)
		}
		res.Gates = append(res.Gates, gate)
	}
	return connect.NewResponse(res), nil
}
