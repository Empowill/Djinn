package dictation

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"buf.build/go/protovalidate"
	"connectrpc.com/connect"

	dictationv1 "github.com/empowill/djinn/gen/go/dictation/v1"
	"github.com/empowill/djinn/gen/go/dictation/v1/dictationv1connect"
	"github.com/empowill/djinn/internal/plan"
)

// Handler returns the Connect handler of DictationService on d, and its path prefix.
func Handler(d *Driver) (string, http.Handler) {
	return dictationv1connect.NewDictationServiceHandler(&Service{d: d}, connect.WithInterceptors(plan.Validate))
}

// Service implements DictationService.
type Service struct {
	dictationv1connect.UnimplementedDictationServiceHandler
	d        *Driver
	installs sync.Mutex
}

func (s *Service) Status(
	context.Context, *connect.Request[dictationv1.DictationServiceStatusRequest],
) (*connect.Response[dictationv1.DictationServiceStatusResponse], error) {
	installed, err := s.d.Paths.Installed()
	return connect.NewResponse(&dictationv1.DictationServiceStatusResponse{
		Installed: installed, Supported: !errors.Is(err, ErrUnsupported), Microphone: CaptureProgram(),
		ActiveField: s.d.Active(),
	}), nil
}

func (s *Service) Install(
	ctx context.Context, _ *connect.Request[dictationv1.DictationServiceInstallRequest],
	stream *connect.ServerStream[dictationv1.DictationServiceInstallResponse],
) error {
	// One download at a time: a second waits, then finds the files in place.
	s.installs.Lock()
	defer s.installs.Unlock()
	var sendErr error
	err := s.d.Paths.Install(ctx, &http.Client{}, func(done, total int64) {
		if sendErr == nil {
			sendErr = stream.Send(&dictationv1.DictationServiceInstallResponse{DoneBytes: done, TotalBytes: total})
		}
	})
	if err != nil {
		return code(err)
	}
	return sendErr
}

func (s *Service) Start(
	ctx context.Context, req *connect.Request[dictationv1.DictationServiceStartRequest],
	stream *connect.ServerStream[dictationv1.DictationServiceStartResponse],
) error {
	// plan.Validate checks the unary requests only.
	if err := protovalidate.Validate(req.Msg); err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	dict, err := s.d.Start(ctx, req.Msg.GetField())
	if err != nil {
		return code(err)
	}
	err = stream.Send(&dictationv1.DictationServiceStartResponse{Kind: dictationv1.DictationEventKind_DICTATION_EVENT_KIND_LISTENING})
	for ev := range dict.Events {
		if err != nil {
			continue // The window has gone: the dictation ends with the request's context.
		}
		err = stream.Send(&dictationv1.DictationServiceStartResponse{
			Kind: kinds[ev.Kind], Utterance: int32(ev.Utterance), Text: ev.Text,
			LatencyMs: ev.Latency.Milliseconds(), ComputeMs: ev.Compute.Milliseconds(), Error: ev.Error,
		})
	}
	return err
}

var kinds = map[EventKind]dictationv1.DictationEventKind{
	Partial: dictationv1.DictationEventKind_DICTATION_EVENT_KIND_PARTIAL,
	Final:   dictationv1.DictationEventKind_DICTATION_EVENT_KIND_FINAL,
	Failed:  dictationv1.DictationEventKind_DICTATION_EVENT_KIND_FAILED,
}

func (s *Service) Stop(
	_ context.Context, req *connect.Request[dictationv1.DictationServiceStopRequest],
) (*connect.Response[dictationv1.DictationServiceStopResponse], error) {
	return connect.NewResponse(&dictationv1.DictationServiceStopResponse{Stopped: s.d.Stop(req.Msg.GetField())}), nil
}

// code gives err its Connect code: what the developer can fix by installing is a failed precondition.
func code(err error) error {
	switch {
	case errors.Is(err, ErrUnsupported):
		return connect.NewError(connect.CodeUnimplemented, err)
	case errors.Is(err, ErrNoModel), errors.Is(err, ErrNoMicrophone):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, err)
	}
	return connect.NewError(connect.CodeUnavailable, err)
}
