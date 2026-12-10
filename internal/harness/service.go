package harness

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"buf.build/go/protovalidate"
	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/gen/go/plan/v1/planv1connect"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/render"
	"github.com/empowill/djinn/internal/store"
)

// Handler returns the Connect handler of TaskService on h, and its path prefix.
func Handler(h *Harness) (string, http.Handler) {
	return planv1connect.NewTaskServiceHandler(&Tasks{h: h}, connect.WithInterceptors(plan.WorkerGuard, plan.Validate))
}

// Tasks implements TaskService.
type Tasks struct {
	planv1connect.UnimplementedTaskServiceHandler
	h *Harness
}

func (s *Tasks) fillTask(ctx context.Context, task *planv1.Task) (*planv1.Task, error) {
	if task == nil {
		return nil, nil
	}
	filled, err := s.fillTasks(ctx, []*planv1.Task{task})
	if err != nil {
		return nil, err
	}
	return filled[0], nil
}

func (s *Tasks) fillTasks(ctx context.Context, tasks []*planv1.Task) ([]*planv1.Task, error) {
	filled, err := s.h.withAzimas(ctx, tasks)
	if err != nil {
		return nil, plan.Status(err)
	}
	if err := plan.FillTilasms(ctx, s.h.store, filled); err != nil {
		return nil, plan.Status(err)
	}
	if err := plan.FillTimes(ctx, s.h.store, filled, s.h.now()); err != nil {
		return nil, plan.Status(err)
	}
	if err := plan.FillPrompts(ctx, s.h.store, filled); err != nil {
		return nil, plan.Status(err)
	}
	s.h.FillModels(ctx, filled)
	return filled, nil
}

func (s *Tasks) Spawn(
	ctx context.Context, req *connect.Request[planv1.TaskServiceSpawnRequest],
) (*connect.Response[planv1.TaskServiceSpawnResponse], error) {
	task, err := s.h.Spawn(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	task, err = s.fillTask(ctx, task)
	if err != nil {
		return nil, err
	}
	note := joinNotes(s.h.spawnRepairNote(ctx, task), s.h.spawnNote(ctx, task), s.h.spawnOverlapNote(ctx, task))
	return connect.NewResponse(&planv1.TaskServiceSpawnResponse{Task: task, Note: note}), nil
}

func joinNotes(notes ...string) string {
	var out []string
	for _, n := range notes {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return strings.Join(out, " ")
}

func (s *Tasks) List(
	ctx context.Context, req *connect.Request[planv1.TaskServiceListRequest],
) (*connect.Response[planv1.TaskServiceListResponse], error) {
	where := store.Where{}
	if id := req.Msg.GetWishId(); id != "" {
		where["wish_id"] = id
	}
	if id := req.Msg.GetProjectId(); id != "" {
		where["project_id"] = id
	}
	tasks, err := store.List[*planv1.Task](ctx, s.h.store, where)
	if err != nil {
		return nil, plan.Status(err)
	}
	if req.Msg.GetFailed() {
		// A question has no project: the wish's questions, or all of them.
		asked := store.Where{}
		if id := req.Msg.GetWishId(); id != "" {
			asked["wish_id"] = id
		}
		questions, err := store.List[*planv1.Question](ctx, s.h.store, asked)
		if err != nil {
			return nil, plan.Status(err)
		}
		var filtered []*planv1.Task
		for _, t := range tasks {
			if t.GetStatus() == planv1.TaskStatus_TASK_STATUS_FAILED &&
				!render.TaskDealtWith(t, tasks) && !outrun(t, questions) &&
				!(t.GetEnvCause() != "" && t.GetEnvReplays() < 2) {
				filtered = append(filtered, t)
			}
		}
		tasks = filtered
	}
	if req.Msg.GetLive() {
		tasks = slices.DeleteFunc(tasks, func(t *planv1.Task) bool { return !liveTask(t) })
	}
	if req.Msg.GetOpen() {
		tasks = slices.DeleteFunc(tasks, func(t *planv1.Task) bool { return !openTask(t) })
	}
	if statuses := req.Msg.GetStatus(); len(statuses) > 0 {
		tasks = slices.DeleteFunc(tasks, func(t *planv1.Task) bool { return !slices.Contains(statuses, t.GetStatus()) })
	}
	page, nextToken, total, err := plan.Paginate(tasks, req.Msg.GetPageSize(), req.Msg.GetPageToken())
	if err != nil {
		return nil, err
	}
	page, err = s.fillTasks(ctx, page)
	if err != nil {
		return nil, err
	}
	if req.Msg.GetShort() {
		for i, t := range page {
			page[i] = shortTask(t)
		}
	}
	return connect.NewResponse(&planv1.TaskServiceListResponse{
		Tasks:         page,
		NextPageToken: nextToken,
		Total:         total,
	}), nil
}

// liveTask tells a task the lists of what runs read (TaskServiceListRequest.live): one not done nor cancelled, an
// azima, done work still on its way into its branch, or a done task whose unclosed refused calls hold back the wish's
// grant (L49).
func liveTask(t *planv1.Task) bool {
	if t.GetKind() == planv1.TaskKind_TASK_KIND_AZIMA {
		return true
	}
	switch t.GetStatus() {
	case planv1.TaskStatus_TASK_STATUS_CANCELLED:
		return false
	case planv1.TaskStatus_TASK_STATUS_DONE:
		return doneNotMerged(t) || plan.DoneWithProblems(t)
	}
	return true
}

// doneNotMerged tells done work still on its way into its branch: merging, waiting to merge, its merge failed or its
// work left not committed.
func doneNotMerged(t *planv1.Task) bool {
	if t.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		return false
	}
	switch t.GetIntegration().GetState() {
	case planv1.IntegrationState_INTEGRATION_STATE_PENDING, planv1.IntegrationState_INTEGRATION_STATE_INTEGRATING,
		planv1.IntegrationState_INTEGRATION_STATE_RED, planv1.IntegrationState_INTEGRATION_STATE_CONFLICT,
		planv1.IntegrationState_INTEGRATION_STATE_UNCOMMITTED:
		return true
	}
	return false
}

// openTask tells a task of the open work (TaskServiceListRequest.open): one that runs or will, not one of the past.
func openTask(t *planv1.Task) bool {
	switch t.GetStatus() {
	case planv1.TaskStatus_TASK_STATUS_PENDING, planv1.TaskStatus_TASK_STATUS_RUNNING,
		planv1.TaskStatus_TASK_STATUS_PAUSED, planv1.TaskStatus_TASK_STATUS_RESUMING,
		planv1.TaskStatus_TASK_STATUS_WAITING, planv1.TaskStatus_TASK_STATUS_INTERRUPTED:
		return true
	}
	return false
}

// shortTask is t in the few fields that say where it stands, for djinn task list --short: a lead reads them without
// piping a list of whole tasks, prompts and runs included, through head or grep.
func shortTask(t *planv1.Task) *planv1.Task {
	return &planv1.Task{
		Id: t.GetId(), Code: t.GetCode(), Title: t.GetTitle(), Status: t.GetStatus(), Kind: t.GetKind(),
		Provider: t.GetProvider(), PartOf: t.GetPartOf(), DependsOn: t.GetDependsOn(), WaitReason: t.GetWaitReason(),
		CreateTime: t.GetCreateTime(), StartTime: t.GetStartTime(), EndTime: t.GetEndTime(), Urgent: t.GetUrgent(),
		Feedback: t.GetFeedback(),
	}
}

func (s *Tasks) Overlaps(
	ctx context.Context, req *connect.Request[planv1.TaskServiceOverlapsRequest],
) (*connect.Response[planv1.TaskServiceOverlapsResponse], error) {
	res, err := s.h.Overlaps(ctx, req.Msg.GetWishId())
	if err != nil {
		return nil, plan.Status(err)
	}
	return connect.NewResponse(res), nil
}

func (s *Tasks) Get(
	ctx context.Context, req *connect.Request[planv1.TaskServiceGetRequest],
) (*connect.Response[planv1.TaskServiceGetResponse], error) {
	task, err := s.h.resolveTaskID(ctx, req.Msg.GetTaskId(), req.Msg.GetWishId())
	if err != nil {
		return nil, err
	}
	_, _ = s.h.checkCommentsResolution(ctx, task)
	filled, err := s.fillTasks(ctx, []*planv1.Task{task})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceGetResponse{Task: filled[0]}), nil
}

func (s *Tasks) Stop(
	ctx context.Context, req *connect.Request[planv1.TaskServiceStopRequest],
) (*connect.Response[planv1.TaskServiceStopResponse], error) {
	task, err := s.h.Stop(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	task, err = s.fillTask(ctx, task)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceStopResponse{Task: task}), nil
}

func (s *Tasks) Pause(
	ctx context.Context, req *connect.Request[planv1.TaskServicePauseRequest],
) (*connect.Response[planv1.TaskServicePauseResponse], error) {
	task, err := s.h.Pause(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	task, err = s.fillTask(ctx, task)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServicePauseResponse{Task: task}), nil
}

func (s *Tasks) Resume(
	ctx context.Context, req *connect.Request[planv1.TaskServiceResumeRequest],
) (*connect.Response[planv1.TaskServiceResumeResponse], error) {
	task, err := s.h.Resume(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	task, err = s.fillTask(ctx, task)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceResumeResponse{Task: task}), nil
}

func (s *Tasks) Start(
	ctx context.Context, req *connect.Request[planv1.TaskServiceStartRequest],
) (*connect.Response[planv1.TaskServiceStartResponse], error) {
	task, err := s.h.Start(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceStartResponse{Task: task}), nil
}

func (s *Tasks) Watch(
	ctx context.Context, req *connect.Request[planv1.TaskServiceWatchRequest],
	stream *connect.ServerStream[planv1.TaskServiceWatchResponse],
) error {
	// The validating interceptor only sees unary calls.
	if err := protovalidate.Validate(req.Msg); err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	task, err := s.h.resolveTaskID(ctx, req.Msg.GetTaskId(), req.Msg.GetWishId())
	if err != nil {
		return err
	}
	taskID := task.GetId()
	send := func(ev *planv1.TaskEvent) error {
		if !req.Msg.GetRaw() && ev.GetRaw() != "" {
			ev = proto.CloneOf(ev)
			ev.Raw = ""
		}
		return stream.Send(&planv1.TaskServiceWatchResponse{Event: ev})
	}
	after := req.Msg.GetAfterSeq()
	if n := int(req.Msg.GetLast()); n > 0 {
		from, err := s.h.lastEventsFrom(ctx, taskID, n)
		if err != nil {
			return err
		}
		after = max(after, from)
		if !req.Msg.GetFollow() {
			// A look at its last events, a final note among them: a running worker or a watcher that runs for days
			// would hold the reader until it ends.
			return s.h.Stored(ctx, taskID, after, send)
		}
	}
	return s.h.Watch(ctx, taskID, after, send)
}

func (s *Tasks) Clean(
	ctx context.Context, req *connect.Request[planv1.TaskServiceCleanRequest],
) (*connect.Response[planv1.TaskServiceCleanResponse], error) {
	task, err := s.h.Clean(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceCleanResponse{Task: task}), nil
}

func (s *Tasks) Depend(
	ctx context.Context, req *connect.Request[planv1.TaskServiceDependRequest],
) (*connect.Response[planv1.TaskServiceDependResponse], error) {
	tasks, err := s.h.Depend(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceDependResponse{Task: tasks[0], Also: tasks[1:]}), nil
}

func (s *Tasks) Group(
	ctx context.Context, req *connect.Request[planv1.TaskServiceGroupRequest],
) (*connect.Response[planv1.TaskServiceGroupResponse], error) {
	task, err := s.h.Group(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceGroupResponse{Task: task}), nil
}

func (s *Tasks) Delete(
	ctx context.Context, req *connect.Request[planv1.TaskServiceDeleteRequest],
) (*connect.Response[planv1.TaskServiceDeleteResponse], error) {
	task, err := s.h.Delete(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceDeleteResponse{Task: task}), nil
}

func (s *Tasks) Done(
	ctx context.Context, req *connect.Request[planv1.TaskServiceDoneRequest],
) (*connect.Response[planv1.TaskServiceDoneResponse], error) {
	task, err := s.h.Done(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceDoneResponse{Task: task}), nil
}

func (s *Tasks) Cancel(
	ctx context.Context, req *connect.Request[planv1.TaskServiceCancelRequest],
) (*connect.Response[planv1.TaskServiceCancelResponse], error) {
	task, err := s.h.Cancel(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceCancelResponse{Task: task}), nil
}

func (s *Tasks) Continue(
	ctx context.Context, req *connect.Request[planv1.TaskServiceContinueRequest],
) (*connect.Response[planv1.TaskServiceContinueResponse], error) {
	task, err := s.h.Continue(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceContinueResponse{Task: task}), nil
}

func (s *Tasks) Send(
	ctx context.Context, req *connect.Request[planv1.TaskServiceSendRequest],
) (*connect.Response[planv1.TaskServiceSendResponse], error) {
	ev, err := s.h.Send(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceSendResponse{Event: ev}), nil
}

func (s *Tasks) Update(
	ctx context.Context, req *connect.Request[planv1.TaskServiceUpdateRequest],
) (*connect.Response[planv1.TaskServiceUpdateResponse], error) {
	task, err := s.h.Update(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceUpdateResponse{Task: task}), nil
}

func (s *Tasks) CleanFinished(
	ctx context.Context, req *connect.Request[planv1.TaskServiceCleanFinishedRequest],
) (*connect.Response[planv1.TaskServiceCleanFinishedResponse], error) {
	resp, err := s.h.CleanFinished(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

func (s *Tasks) UpdateModels(
	ctx context.Context, req *connect.Request[planv1.TaskServiceUpdateModelsRequest],
) (*connect.Response[planv1.TaskServiceUpdateModelsResponse], error) {
	resp, err := s.h.UpdateModels(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	resp.Tasks, err = s.fillTasks(ctx, resp.Tasks)
	if err != nil {
		return nil, err
	}
	resp.Skipped, err = s.fillTasks(ctx, resp.Skipped)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

func (s *Tasks) Describe(
	ctx context.Context, req *connect.Request[planv1.TaskServiceDescribeRequest],
) (*connect.Response[planv1.TaskServiceDescribeResponse], error) {
	task, err := s.h.DescribeTask(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceDescribeResponse{Task: task}), nil
}

func (s *Tasks) Open(
	ctx context.Context, req *connect.Request[planv1.TaskServiceOpenRequest],
) (*connect.Response[planv1.TaskServiceOpenResponse], error) {
	task, err := s.h.Open(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceOpenResponse{Task: task}), nil
}

func (s *Tasks) Move(
	ctx context.Context, req *connect.Request[planv1.TaskServiceMoveRequest],
) (*connect.Response[planv1.TaskServiceMoveResponse], error) {
	task, err := s.h.Move(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceMoveResponse{Task: task}), nil
}

func (s *Tasks) Rank(
	ctx context.Context, req *connect.Request[planv1.TaskServiceRankRequest],
) (*connect.Response[planv1.TaskServiceRankResponse], error) {
	azimas, err := s.h.Rank(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&planv1.TaskServiceRankResponse{Azimas: azimas}), nil
}
func (s *Tasks) Diff(
	ctx context.Context, req *connect.Request[planv1.TaskServiceDiffRequest],
) (*connect.Response[planv1.TaskServiceDiffResponse], error) {
	resp, err := s.h.Diff(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

// Now returns the harness's current time.
func (h *Harness) Now() time.Time {
	return h.now()
}

func (s *Tasks) Comment(
	ctx context.Context, req *connect.Request[planv1.TaskServiceCommentRequest],
) (*connect.Response[planv1.TaskServiceCommentResponse], error) {
	resp, err := s.h.Comment(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

func (s *Tasks) TurnComments(
	ctx context.Context, req *connect.Request[planv1.TaskServiceTurnCommentsRequest],
) (*connect.Response[planv1.TaskServiceTurnCommentsResponse], error) {
	resp, err := s.h.TurnComments(ctx, req.Spec().Procedure, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(resp), nil
}

// FillModels fills the forecast model on planned or waiting tasks whose model is empty,
// and ensures watchers and azimas have no model.
func (h *Harness) FillModels(ctx context.Context, tasks []*planv1.Task) {
	h.mu.Lock()
	for _, t := range tasks {
		if t.GetStatus() == planv1.TaskStatus_TASK_STATUS_RUNNING {
			if r := h.runs[t.GetId()]; r != nil && !r.lastActivity.IsZero() {
				t.LastActivityTime = timestamppb.New(r.lastActivity)
			} else if t.LastActivityTime == nil {
				t.LastActivityTime = t.StartTime
			}
		}
	}
	h.mu.Unlock()
	for _, t := range tasks {
		if watching(t) || t.GetProvider() == planv1.Provider_PROVIDER_WATCH || t.GetKind() == planv1.TaskKind_TASK_KIND_AZIMA || t.GetAzima() != nil {
			t.Model = ""
			t.Models = nil
			continue
		}
		status := t.GetStatus()
		if status != planv1.TaskStatus_TASK_STATUS_PENDING &&
			status != planv1.TaskStatus_TASK_STATUS_WAITING &&
			status != planv1.TaskStatus_TASK_STATUS_UNSPECIFIED {
			continue
		}
		if t.GetModel() == "" {
			var model string
			if cp, cm, ok := plan.ResolveWorkerSeat(h.home, workerKindOf(nil, t)); ok && cm != "" && (cp == t.GetProvider() || t.GetProvider() == planv1.Provider_PROVIDER_UNSPECIFIED) {
				model = cm
			} else if t.GetProjectId() != "" {
				if project, err := store.Get[*planv1.Project](ctx, h.store, t.GetProjectId()); err == nil {
					if settings, err := plan.LoadSettings(h.home, project); err == nil {
						if settings.Model != "" && (settings.Provider == t.GetProvider() || settings.Provider == planv1.Provider_PROVIDER_UNSPECIFIED || t.GetProvider() == planv1.Provider_PROVIDER_UNSPECIFIED) {
							model = settings.Model
						}
					}
				}
			} else if t.GetWishId() != "" {
				if wish, err := store.Get[*planv1.Wish](ctx, h.store, t.GetWishId()); err == nil && len(wish.GetProjectIds()) > 0 {
					if project, err := store.Get[*planv1.Project](ctx, h.store, wish.GetProjectIds()[0]); err == nil {
						if settings, err := plan.LoadSettings(h.home, project); err == nil {
							if settings.Model != "" && (settings.Provider == t.GetProvider() || settings.Provider == planv1.Provider_PROVIDER_UNSPECIFIED || t.GetProvider() == planv1.Provider_PROVIDER_UNSPECIFIED) {
								model = settings.Model
							}
						}
					}
				}
			}
			if model == "" {
				model = DefaultModel(t.GetProvider())
			}
			t.Model = model
		}
	}
	h.mu.Lock()
	for _, t := range tasks {
		if t.GetStatus() == planv1.TaskStatus_TASK_STATUS_RUNNING {
			if r := h.runs[t.GetId()]; r != nil && !r.lastActivity.IsZero() {
				t.LastActivityTime = timestamppb.New(r.lastActivity)
			} else if t.LastActivityTime == nil {
				t.LastActivityTime = t.StartTime
			}
		}
	}
	h.mu.Unlock()
}
