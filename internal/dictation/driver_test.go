package dictation

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"testing"
	"time"
)

// recording is a microphone that plays sound in chunks of 20 ms, one per tick of 20 ms divided by speed, then ends;
// closed, it stops.
func recording(sound []float32, speed int) Microphone {
	return func(context.Context) (io.ReadCloser, error) {
		r, w := io.Pipe()
		go func() {
			tick := time.NewTicker(20 * time.Millisecond / time.Duration(speed))
			defer tick.Stop()
			b := make([]byte, 4*chunk)
			for i := 0; i < len(sound); i += chunk {
				if i > 0 {
					<-tick.C
				}
				part := sound[i:min(i+chunk, len(sound))]
				for j, v := range part {
					binary.LittleEndian.PutUint32(b[j*4:], math.Float32bits(v))
				}
				if _, err := w.Write(b[:4*len(part)]); err != nil {
					return
				}
			}
			_ = w.Close()
		}()
		return r, nil
	}
}

// silentMic is a microphone that sends nothing.
func silentMic(context.Context) (io.ReadCloser, error) {
	r, _ := io.Pipe()
	return r, nil
}

// heldMic is a microphone that sends nothing until the test writes to it: its pipes, in the order opened, come on
// opened.
func heldMic(opened chan<- *io.PipeWriter) Microphone {
	return func(context.Context) (io.ReadCloser, error) {
		r, w := io.Pipe()
		opened <- w
		return r, nil
	}
}

func fakeDriver(mic Microphone) *Driver {
	return &Driver{Mic: mic, Open: func() (Recognizer, error) { return &words{}, nil }, FirstSound: time.Second}
}

// collect reads a dictation's events until they close, its levels and its ready aside (TestSessionMeter and
// TestDriverStart check them).
func collect(t *testing.T, d *Dictation) []Event {
	t.Helper()
	var out []Event
	timeout := time.After(time.Minute)
	for {
		select {
		case ev, ok := <-d.Events:
			if !ok {
				return out
			}
			if ev.Kind != Level && ev.Kind != Ready {
				out = append(out, ev)
			}
		case <-timeout:
			t.Fatal("the dictation did not end within a minute")
		}
	}
}

// started is the result of a Start run beside the test.
type started struct {
	dict *Dictation
	err  error
}

func startBeside(ctx context.Context, d *Driver, field string) <-chan started {
	out := make(chan started, 1)
	go func() {
		dict, err := d.Start(ctx, field)
		out <- started{dict, err}
	}()
	return out
}

// sendSound writes a chunk of speech to a held microphone, as its first sound.
func sendSound(t *testing.T, w *io.PipeWriter) {
	t.Helper()
	b := make([]byte, 4*chunk)
	for j, v := range speech(0.02, [2]float64{0, 0.02}) {
		binary.LittleEndian.PutUint32(b[j*4:], math.Float32bits(v))
	}
	go func() { _, _ = w.Write(b) }()
}

// pwRecordHeader is the Sun AU header pw-record 1.6.2 writes into a pipe before its samples (recorded on the
// developer's machine): its data size, unknown, is 0xffffffff, a NaN read as a float32.
var pwRecordHeader = []byte{
	'd', 'n', 's', '.', 0x18, 0, 0, 0, 0xff, 0xff, 0xff, 0xff, 6, 0, 0, 0, 0x80, 0x3e, 0, 0, 1, 0, 0, 0,
}

// pwRecord is a microphone that sends pw-record's header, then sound, in reads of at most cut bytes.
func pwRecord(sound []float32, cut int) Microphone {
	return func(ctx context.Context) (io.ReadCloser, error) {
		rec, _ := recording(sound, 5)(ctx)
		return struct {
			io.Reader
			io.Closer
		}{&cutReader{io.MultiReader(bytes.NewReader(pwRecordHeader), rec), cut}, rec}, nil
	}
}

// cutReader reads at most n bytes at a time: a pipe may end a read inside a sample.
type cutReader struct {
	r io.Reader
	n int
}

func (c *cutReader) Read(p []byte) (int, error) { return c.r.Read(p[:min(len(p), c.n)]) }

func TestDriverStart(t *testing.T) {
	t.Parallel()
	t.Run("drops pw-record's header", func(t *testing.T) {
		t.Parallel()
		// The developer's dictation of 12/12 heard 26 s of sound and wrote nothing: loudest=NaN speech=0s, the header's
		// NaN in the first frame (W1937). Reads of 1278 bytes end inside samples, the first too.
		for _, cut := range []int{4 * chunk, 1278, 30} {
			d := fakeDriver(pwRecord(speech(3, [2]float64{0.5, 2}), cut))
			dict, err := d.Start(t.Context(), "f")
			if err != nil {
				t.Fatal(err)
			}
			if text := judge(t, collect(t, dict)); text == "" {
				t.Errorf("reads of %d bytes: no text", cut)
			}
		}
	})
	t.Run("dictates a recording", func(t *testing.T) {
		t.Parallel()
		d := fakeDriver(recording(speech(4, [2]float64{0.5, 2}, [2]float64{2.8, 3.5}), 5))
		dict, err := d.Start(t.Context(), "wish-title")
		if err != nil {
			t.Fatal(err)
		}
		if d.Active() != "wish-title" {
			t.Errorf("active field %q", d.Active())
		}
		events := collect(t, dict)
		judge(t, events)
		if d.Active() != "" {
			t.Errorf("active field %q after the end of the recording", d.Active())
		}
	})
	t.Run("says its model is ready before its text", func(t *testing.T) {
		t.Parallel()
		// The window says the model loads until then: the first dictation after a while waits for it (W1932).
		loaded := make(chan struct{})
		d := fakeDriver(recording(speech(2, [2]float64{0.3, 1.5}), 5))
		d.Open = func() (Recognizer, error) {
			<-loaded
			return &words{}, nil
		}
		dict, err := d.Start(t.Context(), "f")
		if err != nil {
			t.Fatal(err)
		}
		var kinds []EventKind
		for ev := range dict.Events {
			if ev.Kind == Level {
				if len(kinds) == 0 {
					close(loaded) // Sound comes while the model loads.
					kinds = append(kinds, Level)
				}
				continue
			}
			kinds = append(kinds, ev.Kind)
		}
		if len(kinds) < 3 || kinds[0] != Level || kinds[1] != Ready || !slices.Contains(kinds[2:], Final) ||
			slices.Contains(kinds[2:], Ready) {
			t.Errorf("events %v: want a level while the model loads, then ready once, then the text", kinds)
		}
	})
	t.Run("one dictation at a time", func(t *testing.T) {
		t.Parallel()
		d := fakeDriver(recording(speech(10, [2]float64{0.3, 10}), 1))
		first, err := d.Start(t.Context(), "a")
		if err != nil {
			t.Fatal(err)
		}
		second, err := d.Start(t.Context(), "b")
		if err != nil {
			t.Fatal(err)
		}
		collect(t, first) // Ends: the second took the microphone.
		if d.Active() != "b" {
			t.Errorf("active field %q, want b", d.Active())
		}
		d.Stop("b")
		collect(t, second)
	})
	t.Run("a start under way is cancelled by the next", func(t *testing.T) {
		t.Parallel()
		opened := make(chan *io.PipeWriter, 2)
		d := fakeDriver(heldMic(opened))
		d.FirstSound = time.Minute
		first := startBeside(t.Context(), d, "a")
		firstMic := <-opened
		second := startBeside(t.Context(), d, "b")
		secondMic := <-opened
		// The first is cancelled as soon as the second asks, even if its sound comes after.
		got := <-first
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("first Start: %v, want context.Canceled", got.err)
		}
		if _, err := firstMic.Write([]byte{0, 0, 0, 0}); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("the first microphone is still open: %v", err)
		}
		sendSound(t, secondMic)
		got = <-second
		if got.err != nil {
			t.Fatal(got.err)
		}
		if d.Active() != "b" {
			t.Errorf("active field %q, want b", d.Active())
		}
		d.Stop("b")
		collect(t, got.dict)
	})
	t.Run("concurrent starts leave one microphone open", func(t *testing.T) {
		t.Parallel()
		const n = 8
		var mics []*io.PipeWriter
		opened := make(chan *io.PipeWriter, n)
		d := fakeDriver(heldMic(opened))
		d.FirstSound = time.Minute
		results := make([]<-chan started, n)
		for i := range n {
			results[i] = startBeside(t.Context(), d, string(rune('a'+i)))
		}
		for range n {
			w := <-opened
			mics = append(mics, w)
			sendSound(t, w)
		}
		var live []*Dictation
		for _, r := range results {
			got := <-r
			switch {
			case got.err == nil:
				live = append(live, got.dict)
			case !errors.Is(got.err, context.Canceled):
				t.Errorf("Start: %v, want context.Canceled or a dictation", got.err)
			}
		}
		// Each live dictation but the active one ends by itself: the active one ends by Stop.
		if !d.Stop(d.Active()) {
			t.Fatalf("no dictation to stop, active %q", d.Active())
		}
		for _, dict := range live {
			collect(t, dict)
		}
		if d.Active() != "" {
			t.Errorf("active field %q after all ended", d.Active())
		}
		open := 0
		for _, w := range mics {
			if _, err := w.Write([]byte{0, 0, 0, 0}); !errors.Is(err, io.ErrClosedPipe) {
				open++
			}
		}
		if open != 0 {
			t.Errorf("%d microphones left open", open)
		}
	})
	t.Run("ends with its context", func(t *testing.T) {
		t.Parallel()
		d := fakeDriver(recording(speech(10, [2]float64{0.3, 10}), 1))
		ctx, cancel := context.WithCancel(t.Context())
		dict, err := d.Start(ctx, "f")
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		collect(t, dict)
	})
	t.Run("without microphone", func(t *testing.T) {
		t.Parallel()
		d := fakeDriver(silentMic)
		d.FirstSound = 20 * time.Millisecond
		if _, err := d.Start(t.Context(), "f"); !errors.Is(err, ErrNoMicrophone) {
			t.Errorf("Start with a silent microphone: %v, want ErrNoMicrophone", err)
		}
		d.Mic = func(context.Context) (io.ReadCloser, error) { return nil, ErrNoMicrophone }
		if _, err := d.Start(t.Context(), "f"); !errors.Is(err, ErrNoMicrophone) {
			t.Errorf("Start without a capture program: %v, want ErrNoMicrophone", err)
		}
		if d.Active() != "" {
			t.Errorf("active field %q after failed starts", d.Active())
		}
	})
	t.Run("without model", func(t *testing.T) {
		t.Parallel()
		d := &Driver{Mic: silentMic, Paths: PathsIn(t.TempDir())}
		_, err := d.Start(t.Context(), "f")
		if !errors.Is(err, ErrNoModel) && !errors.Is(err, ErrUnsupported) {
			t.Errorf("Start without a model: %v, want ErrNoModel", err)
		}
	})
	t.Run("model fails to load", func(t *testing.T) {
		t.Parallel()
		d := fakeDriver(recording(speech(10, [2]float64{0.3, 10}), 1))
		d.Open = func() (Recognizer, error) { return nil, errors.New("broken model") }
		dict, err := d.Start(t.Context(), "f")
		if err != nil {
			t.Fatal(err)
		}
		events := collect(t, dict)
		if len(events) != 1 || events[0].Kind != Failed || events[0].Error != "broken model" {
			t.Errorf("events %+v, want the failure of the model", events)
		}
	})
	t.Run("unloads the model when idle", func(t *testing.T) {
		t.Parallel()
		closed := make(chan struct{})
		d := fakeDriver(recording(speech(1, [2]float64{0.2, 0.6}), 5))
		d.Idle = 50 * time.Millisecond
		d.Open = func() (Recognizer, error) { return &closing{closed: closed}, nil }
		dict, err := d.Start(t.Context(), "f")
		if err != nil {
			t.Fatal(err)
		}
		collect(t, dict)
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Fatal("the model stayed loaded")
		}
	})
}

func TestDriverStop(t *testing.T) {
	t.Parallel()
	t.Run("keeps the last final", func(t *testing.T) {
		t.Parallel()
		d := fakeDriver(recording(speech(10, [2]float64{0.3, 10}), 5))
		dict, err := d.Start(t.Context(), "f")
		if err != nil {
			t.Fatal(err)
		}
		// Stopped once the utterance is under way: its first partial is out.
		first, ok := <-dict.Events
		for ok && (first.Kind == Level || first.Kind == Ready) {
			first, ok = <-dict.Events
		}
		if !ok || first.Kind != Partial {
			t.Fatalf("first event %+v, want a partial", first)
		}
		if d.Stop("other") {
			t.Error("Stop of a field that does not dictate stopped something")
		}
		if !d.Stop("f") {
			t.Fatal("Stop of the field that dictates did nothing")
		}
		events := append([]Event{first}, collect(t, dict)...)
		if last := events[len(events)-1]; last.Kind != Final || last.Text == "" {
			t.Errorf("events %+v: want the utterance cut by Stop to end on its final", events)
		}
		for _, ev := range events {
			if ev.Kind == Failed {
				t.Errorf("a stop is no failure: %+v", ev)
			}
		}
	})
	t.Run("cancels a start under way", func(t *testing.T) {
		t.Parallel()
		opened := make(chan *io.PipeWriter, 1)
		d := fakeDriver(heldMic(opened))
		d.FirstSound = time.Minute
		start := startBeside(t.Context(), d, "f")
		mic := <-opened
		if d.Active() != "f" {
			t.Errorf("active field %q while its microphone opens, want f", d.Active())
		}
		if !d.Stop("f") {
			t.Fatal("Stop of a field whose microphone opens did nothing")
		}
		if got := <-start; !errors.Is(got.err, context.Canceled) {
			t.Fatalf("Start stopped while it opened: %v, want context.Canceled", got.err)
		}
		if _, err := mic.Write([]byte{0, 0, 0, 0}); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("the microphone is still open: %v", err)
		}
		if d.Active() != "" {
			t.Errorf("active field %q after the cancelled start", d.Active())
		}
	})
}

type closing struct {
	words
	closed chan struct{}
}

func (c *closing) Close() { close(c.closed) }

// TestDriverPrepare loads the model before the dictation that needs it: the first Space after a while waited some
// seconds for it, 2.4 to 7 s on the developer's machine (W1946).
func TestDriverPrepare(t *testing.T) {
	t.Parallel()
	t.Run("loads the model before the dictation", func(t *testing.T) {
		t.Parallel()
		opens := make(chan struct{}, 4)
		loaded := make(chan struct{})
		d := fakeDriver(recording(speech(2, [2]float64{0.3, 1.5}), 5))
		d.Open = func() (Recognizer, error) {
			opens <- struct{}{}
			<-loaded
			return &words{}, nil
		}
		if d.Prepare() || d.Loaded() {
			t.Error("prepare tells the model loaded before it loads")
		}
		select {
		case <-opens:
		case <-time.After(5 * time.Second):
			t.Fatal("prepare did not load the model")
		}
		if d.Prepare() {
			t.Error("a second prepare tells the model loaded while it loads")
		}
		close(loaded)
		deadline := time.Now().Add(5 * time.Second)
		for !d.Prepare() {
			if time.Now().After(deadline) {
				t.Fatal("the model never told loaded")
			}
			time.Sleep(time.Millisecond)
		}
		// The dictation finds the model loaded: ready comes before the microphone's first level, and it is not loaded
		// again.
		dict, err := d.Start(t.Context(), "f")
		if err != nil {
			t.Fatal(err)
		}
		var kinds []EventKind
		for ev := range dict.Events {
			kinds = append(kinds, ev.Kind)
		}
		if len(kinds) == 0 || kinds[0] != Ready || !slices.Contains(kinds, Final) {
			t.Errorf("events %v: want ready first, then the text", kinds)
		}
		if n := len(opens); n != 0 {
			t.Errorf("the model was loaded %d more times", n)
		}
	})
	t.Run("the dictation loads the model while its microphone opens", func(t *testing.T) {
		t.Parallel()
		opened := make(chan *io.PipeWriter, 1)
		opens := make(chan struct{}, 1)
		d := fakeDriver(heldMic(opened))
		d.Open = func() (Recognizer, error) {
			opens <- struct{}{}
			return &words{}, nil
		}
		start := startBeside(t.Context(), d, "f")
		w := <-opened
		select {
		case <-opens:
		case <-time.After(5 * time.Second):
			t.Fatal("the model waited for the microphone's first sound")
		}
		sendSound(t, w)
		got := <-start
		if got.err != nil {
			t.Fatal(got.err)
		}
		_ = w.Close()
		collect(t, got.dict)
	})
	t.Run("without a model, nothing", func(t *testing.T) {
		t.Parallel()
		d := &Driver{Paths: PathsIn(t.TempDir())}
		if d.Prepare() || d.Loaded() {
			t.Error("prepare tells a model loaded that is not installed")
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.loaded != nil {
			t.Error("prepare loads a model that is not installed")
		}
	})
	t.Run("a prepared model unloads when idle", func(t *testing.T) {
		t.Parallel()
		closed := make(chan struct{})
		d := fakeDriver(nil)
		d.Idle = 50 * time.Millisecond
		d.Open = func() (Recognizer, error) { return &closing{closed: closed}, nil }
		d.Prepare()
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Fatal("the model stayed loaded with no dictation")
		}
		if d.Loaded() {
			t.Error("the model tells loaded once unloaded")
		}
	})
}
