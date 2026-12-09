package plan

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	djinnv1 "github.com/empowill/djinn/gen/go/djinn/v1"
	"github.com/empowill/djinn/gen/go/machine/v1/machinev1connect"
	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/gen/go/plan/v1/planv1connect"
)

// WorkerCaller identifies a worker making a request through its task and wish.
type WorkerCaller struct {
	TaskID string
	WishID string
}

type callerKey struct{}

// WithCaller returns a context carrying the worker caller identity.
func WithCaller(ctx context.Context, caller *WorkerCaller) context.Context {
	return context.WithValue(ctx, callerKey{}, caller)
}

// CallerFromContext returns the worker caller from ctx, or nil if none.
func CallerFromContext(ctx context.Context) *WorkerCaller {
	if c, ok := ctx.Value(callerKey{}).(*WorkerCaller); ok {
		return c
	}
	return nil
}

// CallerActor returns the actor name for the journal. If ctx has a WorkerCaller,
// its TaskID is returned; otherwise the local user actor is returned.
func CallerActor(ctx context.Context) string {
	if caller := CallerFromContext(ctx); caller != nil && caller.TaskID != "" {
		return caller.TaskID
	}
	return actor
}

// WorkerGuard intercepts Connect RPC calls to enforce permissions for workers.
// A worker cannot make a wish, or execute mutating commands on wishes, tasks, or plans
// other than those permitted for workers (question ask, question revise, block put,
// task update of own task, tilasm put, tilasm publish and tilasm reply in its wish). A method that only reads
// (NO_SIDE_EFFECTS) is open to every worker.
var WorkerGuard = connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		caller := CallerFromContext(ctx)
		if caller == nil {
			return next(ctx, req)
		}
		procedure := req.Spec().Procedure

		// 1. Wish creation is strictly forbidden for workers.
		if procedure == planv1connect.WishServiceMakeProcedure {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New(
				"a worker cannot make a wish; to try a command by hand, start a Djinn of your own with its own data folder",
			))
		}

		// 2. Allowed mutating procedures for workers:
		switch procedure {
		case planv1connect.QuestionServiceAskProcedure:
			if r, ok := req.Any().(*planv1.QuestionServiceAskRequest); ok {
				if r.WishId == "" {
					r.WishId = caller.WishID
				} else if r.WishId != caller.WishID {
					return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf(
						"a worker cannot ask a question in wish %s (its task is in wish %s)", r.WishId, caller.WishID,
					))
				}
				if r.TaskId == "" {
					r.TaskId = caller.TaskID
				} else if r.TaskId != caller.TaskID {
					return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf(
						"a worker cannot ask a question for task %s (its own task is %s)", r.TaskId, caller.TaskID,
					))
				}
			}
			return next(ctx, req)

		case planv1connect.QuestionServiceReviseProcedure:
			if r, ok := req.Any().(*planv1.QuestionServiceReviseRequest); ok {
				if r.WishId == "" {
					r.WishId = caller.WishID
				} else if r.WishId != caller.WishID {
					return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf(
						"a worker cannot revise a question in wish %s (its task is in wish %s)", r.WishId, caller.WishID,
					))
				}
				if r.TaskId == "" {
					r.TaskId = caller.TaskID
				} else if r.TaskId != caller.TaskID {
					return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf(
						"a worker cannot revise a question for task %s (its own task is %s)", r.TaskId, caller.TaskID,
					))
				}
			}
			return next(ctx, req)

		case planv1connect.BlockServicePutProcedure:
			if r, ok := req.Any().(*planv1.BlockServicePutRequest); ok {
				if r.WishId == "" {
					r.WishId = caller.WishID
				} else if r.WishId != caller.WishID {
					return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf(
						"a worker cannot put a block in wish %s (its task is in wish %s)", r.WishId, caller.WishID,
					))
				}
				if r.TaskId == "" {
					r.TaskId = caller.TaskID
				} else if r.TaskId != caller.TaskID {
					return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf(
						"a worker cannot put a block for task %s (its own task is %s)", r.TaskId, caller.TaskID,
					))
				}
			}
			return next(ctx, req)

		case planv1connect.TaskServiceUpdateProcedure:
			if r, ok := req.Any().(*planv1.TaskServiceUpdateRequest); ok {
				if r.TaskId == "" {
					r.TaskId = caller.TaskID
				} else if r.TaskId != caller.TaskID {
					return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf(
						"a worker can only update its own task (%s)", caller.TaskID,
					))
				}
			}
			return next(ctx, req)

		case planv1connect.ServeServiceRunProcedure, planv1connect.ServeServiceStopProcedure,
			planv1connect.ServeServiceListProcedure, planv1connect.ServeServiceLogsProcedure:
			// An ifrit runs its own serves; ServeService refuses a task that is no ifrit.
			if err := ownServes(req.Any(), caller); err != nil {
				return nil, err
			}
			return next(ctx, req)

		case machinev1connect.GateServiceShareProcedure:
			// A gate its own task holds only, and that the calling process runs under: GateService checks both.
			return next(ctx, req)

		case planv1connect.TilasmServicePutProcedure:
			if r, ok := req.Any().(*planv1.TilasmServicePutRequest); ok {
				if r.Wish == "" {
					r.Wish = caller.WishID
				} else if r.Wish != caller.WishID {
					return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf(
						"a worker cannot put a tilasm in wish %s (its task is in wish %s)", r.Wish, caller.WishID,
					))
				}
				if r.Author == "" {
					r.Author = caller.TaskID
				}
			}
			return next(ctx, req)

		case planv1connect.TilasmServiceReplyProcedure:
			// A reply on a tilasm of its wish only, which a mockup's or an investigation's prompt asks for; signed with
			// its task's code (Tilasms.Reply).
			if r, ok := req.Any().(*planv1.TilasmServiceReplyRequest); ok {
				if r.Wish == "" {
					r.Wish = caller.WishID
				} else if r.Wish != caller.WishID {
					return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf(
						"a worker cannot reply on a tilasm of wish %s (its task is in wish %s)", r.Wish, caller.WishID,
					))
				}
			}
			return next(ctx, req)

		case planv1connect.TilasmServicePublishProcedure:
			// A tilasm of its wish only; the first publish of each stays the developer's (Tilasms.Publish).
			if r, ok := req.Any().(*planv1.TilasmServicePublishRequest); ok {
				if r.Wish == "" {
					r.Wish = caller.WishID
				} else if r.Wish != caller.WishID {
					return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf(
						"a worker cannot publish a tilasm of wish %s (its task is in wish %s)", r.Wish, caller.WishID,
					))
				}
			}
			return next(ctx, req)
		}

		// 3. Check if procedure is read-only. A tilasm named by its code is looked for in the worker's wish first: the
		// code its prompt gives (L49) may be in several wishes.
		if isReadOnlyProcedure(procedure) {
			ownTilasmWish(req.Any(), caller)
			return next(ctx, req)
		}

		// 4. Reject all other mutating calls.
		return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf(
			"a worker cannot call %s; to try a command by hand, start a Djinn of your own with its own data folder", procedure,
		))
	}
})

// ownServes points a worker's ServeService request at its own task, and refuses one at another task.
func ownServes(msg any, caller *WorkerCaller) error {
	var taskID *string
	switch r := msg.(type) {
	case *planv1.ServeServiceRunRequest:
		taskID = &r.TaskId
	case *planv1.ServeServiceStopRequest:
		taskID = &r.TaskId
	case *planv1.ServeServiceListRequest:
		taskID = &r.TaskId
	case *planv1.ServeServiceLogsRequest:
		taskID = &r.TaskId
	default:
		return nil
	}
	switch *taskID {
	case "":
		*taskID = caller.TaskID
	case caller.TaskID:
	default:
		return connect.NewError(connect.CodePermissionDenied, fmt.Errorf(
			"a worker can only reach its own serves (task %s)", caller.TaskID,
		))
	}
	return nil
}

// ownTilasmWish points a worker's TilasmService request that names no wish at the worker's own.
func ownTilasmWish(msg any, caller *WorkerCaller) {
	m, ok := msg.(proto.Message)
	if !ok {
		return
	}
	r := m.ProtoReflect()
	if !strings.HasPrefix(string(r.Descriptor().Name()), "TilasmService") {
		return
	}
	fd := r.Descriptor().Fields().ByName("wish")
	if fd == nil || fd.Kind() != protoreflect.StringKind || fd.IsList() || r.Get(fd).String() != "" {
		return
	}
	r.Set(fd, protoreflect.ValueOfString(caller.WishID))
}

// isReadOnlyProcedure tells whether procedure only reads: a public method (a command) that says idempotency_level =
// NO_SIDE_EFFECTS, as djinn mcp reads it, or a method whose name starts like a read's.
func isReadOnlyProcedure(procedure string) bool {
	name := protoreflect.FullName(strings.ReplaceAll(strings.Trim(procedure, "/"), "/", "."))
	if d, err := protoregistry.GlobalFiles.FindDescriptorByName(name); err == nil {
		if md, ok := d.(protoreflect.MethodDescriptor); ok {
			opts, _ := md.Options().(*descriptorpb.MethodOptions)
			if opts.GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS &&
				proto.GetExtension(opts, djinnv1.E_Visibility) == djinnv1.Visibility_VISIBILITY_PUBLIC {
				return true
			}
		}
	}
	idx := strings.LastIndexByte(procedure, '/')
	if idx < 0 {
		return false
	}
	method := procedure[idx+1:]
	for _, prefix := range []string{
		"List", "Get", "Watch", "Diff", "Brief", "Snapshot", "Files", "History", "Show", "Sessions", "Sources", "Check", "Render",
	} {
		if strings.HasPrefix(method, prefix) {
			return true
		}
	}
	return false
}
