package dictation

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	dictationv1 "github.com/empowill/djinn/gen/go/dictation/v1"
	"github.com/empowill/djinn/gen/go/dictation/v1/dictationv1connect"
	"github.com/empowill/djinn/internal/plan"
)

// serve serves d through Connect, as djinn up does; with a caller, every request comes from that worker.
func serve(t *testing.T, d *Driver, caller ...*plan.WorkerCaller) dictationv1connect.DictationServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(Handler(d))
	var h http.Handler = mux
	if len(caller) > 0 {
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mux.ServeHTTP(w, r.WithContext(plan.WithCaller(r.Context(), caller[0])))
		})
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return dictationv1connect.NewDictationServiceClient(srv.Client(), srv.URL)
}

// TestServiceDictates drives a dictation through Connect, as the window does: listening, partials, finals, then the
// end of the stream once stopped.
func TestServiceDictates(t *testing.T) {
	t.Parallel()
	c := serve(t, fakeDriver(recording(speech(30, [2]float64{0.3, 1.5}, [2]float64{2.5, 30}), 5)))
	ctx := t.Context()
	stream, err := c.Start(ctx, connect.NewRequest(&dictationv1.DictationServiceStartRequest{Field: "wish-note"}))
	if err != nil {
		t.Fatal(err)
	}
	var kinds []dictationv1.DictationEventKind
	stopped, heard := false, false
	for stream.Receive() {
		msg := stream.Msg()
		// The levels come beside the text, about ten a second: the window's meter.
		if msg.GetKind() == dictationv1.DictationEventKind_DICTATION_EVENT_KIND_LEVEL {
			heard = heard || msg.GetLevel() > 0.1 && msg.GetSpeech()
			continue
		}
		kinds = append(kinds, msg.GetKind())
		if msg.GetKind() == dictationv1.DictationEventKind_DICTATION_EVENT_KIND_FINAL && !stopped {
			status, err := c.Status(ctx, connect.NewRequest(&dictationv1.DictationServiceStatusRequest{}))
			if err != nil || status.Msg.GetActiveField() != "wish-note" {
				t.Errorf("status during dictation: %v %v", status, err)
			}
			stop, err := c.Stop(ctx, connect.NewRequest(&dictationv1.DictationServiceStopRequest{Field: "wish-note"}))
			if err != nil || !stop.Msg.GetStopped() {
				t.Fatalf("stop: %v %v", stop, err)
			}
			stopped = true
		}
	}
	if err := stream.Err(); err != nil {
		t.Fatal(err)
	}
	if len(kinds) < 4 || kinds[0] != dictationv1.DictationEventKind_DICTATION_EVENT_KIND_LISTENING ||
		kinds[len(kinds)-1] != dictationv1.DictationEventKind_DICTATION_EVENT_KIND_FINAL {
		t.Errorf("events %v: want listening, partials and finals, the last a final", kinds)
	}
	if !heard {
		t.Error("no level of speech: the window's meter would not move")
	}
}

func TestServiceErrors(t *testing.T) {
	t.Parallel()
	d := &Driver{Mic: silentMic, Paths: PathsIn(t.TempDir()), FirstSound: 50 * time.Millisecond}
	c := serve(t, d)
	ctx := t.Context()
	start := func(field string) error {
		stream, err := c.Start(ctx, connect.NewRequest(&dictationv1.DictationServiceStartRequest{Field: field}))
		if err != nil {
			return err
		}
		for stream.Receive() {
			t.Errorf("event %v", stream.Msg())
		}
		return stream.Err()
	}
	if err := start("f"); connect.CodeOf(err) != connect.CodeFailedPrecondition && connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Errorf("start without a model: %v, want failed precondition", err)
	}
	d.Open = func() (Recognizer, error) { return &words{}, nil }
	if err := start("f"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("start without a microphone: %v, want failed precondition", err)
	}
	if err := start(""); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("start without a field: %v, want invalid argument", err)
	}
	stop, err := c.Stop(ctx, connect.NewRequest(&dictationv1.DictationServiceStopRequest{Field: "f"}))
	if err != nil || stop.Msg.GetStopped() {
		t.Errorf("stop of a field that does not dictate: %v %v", stop, err)
	}
	status, err := c.Status(ctx, connect.NewRequest(&dictationv1.DictationServiceStatusRequest{}))
	if err != nil || status.Msg.GetInstalled() || status.Msg.GetActiveField() != "" {
		t.Errorf("status: %v %v", status, err)
	}
}

// TestHandlerRefusesWorkers: a worker opens no microphone, downloads no model, loads none, stops no dictation, nor
// reads their status; the streams are refused as the unary calls are.
func TestHandlerRefusesWorkers(t *testing.T) {
	t.Parallel()
	opened := make(chan *io.PipeWriter, 1)
	c := serve(t, fakeDriver(heldMic(opened)), &plan.WorkerCaller{TaskID: "T1", WishID: "W1"})
	ctx := t.Context()
	denied := func(name string, err error) {
		t.Helper()
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s by a worker: %v, want permission denied", name, err)
		}
	}
	stream, err := c.Start(ctx, connect.NewRequest(&dictationv1.DictationServiceStartRequest{Field: "f"}))
	if err == nil {
		for stream.Receive() {
			t.Errorf("event %v", stream.Msg())
		}
		err = stream.Err()
	}
	denied("Start", err)
	select {
	case <-opened:
		t.Error("a worker opened the microphone")
	default:
	}
	install, err := c.Install(ctx, connect.NewRequest(&dictationv1.DictationServiceInstallRequest{}))
	if err == nil {
		for install.Receive() {
			t.Errorf("progress %v", install.Msg())
		}
		err = install.Err()
	}
	denied("Install", err)
	_, err = c.Stop(ctx, connect.NewRequest(&dictationv1.DictationServiceStopRequest{Field: "f"}))
	denied("Stop", err)
	_, err = c.Status(ctx, connect.NewRequest(&dictationv1.DictationServiceStatusRequest{}))
	denied("Status", err)
	_, err = c.Prepare(ctx, connect.NewRequest(&dictationv1.DictationServicePrepareRequest{}))
	denied("Prepare", err)
}

// TestServicePrepare loads the model when the window asks, before a dictation: the status says once it is loaded.
func TestServicePrepare(t *testing.T) {
	t.Parallel()
	d := fakeDriver(silentMic)
	c := serve(t, d)
	ctx := t.Context()
	status := func() bool {
		t.Helper()
		res, err := c.Status(ctx, connect.NewRequest(&dictationv1.DictationServiceStatusRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetLoaded()
	}
	if status() {
		t.Error("the model is loaded before anything asked for it")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		res, err := c.Prepare(ctx, connect.NewRequest(&dictationv1.DictationServicePrepareRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if res.Msg.GetLoaded() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("prepare never loaded the model")
		}
		time.Sleep(time.Millisecond)
	}
	if !status() {
		t.Error("the status does not say the model loaded")
	}
}
