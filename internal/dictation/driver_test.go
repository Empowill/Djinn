package dictation

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"testing"
	"time"
)

// recording is a microphone that plays sound in chunks of 20 ms, at the pace of a real one divided by speed, then
// ends; closed, it stops.
func recording(sound []float32, speed int) Microphone {
	return func(context.Context) (io.ReadCloser, error) {
		r, w := io.Pipe()
		go func() {
			began := time.Now()
			pace := 20 * time.Millisecond / time.Duration(speed)
			b := make([]byte, 4*chunk)
			for i := 0; i < len(sound); i += chunk {
				time.Sleep(time.Until(began.Add(time.Duration(i/chunk) * pace)))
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

func fakeDriver(mic Microphone) *Driver {
	return &Driver{Mic: mic, Open: func() (Recognizer, error) { return &words{}, nil }, FirstSound: time.Second}
}

// collect reads a dictation's events until they close.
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
			out = append(out, ev)
		case <-timeout:
			t.Fatal("the dictation did not end within a minute")
		}
	}
}

func TestDriverDictatesARecording(t *testing.T) {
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
}

func TestDriverStopKeepsTheLastFinal(t *testing.T) {
	d := fakeDriver(recording(speech(10, [2]float64{0.3, 10}), 1))
	dict, err := d.Start(t.Context(), "f")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if d.Stop("other") {
		t.Error("Stop of a field that does not dictate stopped something")
	}
	if !d.Stop("f") {
		t.Fatal("Stop of the field that dictates did nothing")
	}
	events := collect(t, dict)
	if len(events) == 0 || events[len(events)-1].Kind != Final || events[len(events)-1].Text == "" {
		t.Errorf("events %+v: want the utterance cut by Stop to end on its final", events)
	}
	for _, ev := range events {
		if ev.Kind == Failed {
			t.Errorf("a stop is no failure: %+v", ev)
		}
	}
}

func TestDriverOneDictationAtATime(t *testing.T) {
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
}

func TestDriverEndsWithItsContext(t *testing.T) {
	d := fakeDriver(recording(speech(10, [2]float64{0.3, 10}), 1))
	ctx, cancel := context.WithCancel(t.Context())
	dict, err := d.Start(ctx, "f")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	collect(t, dict)
}

func TestDriverWithoutMicrophone(t *testing.T) {
	d := fakeDriver(silentMic)
	d.FirstSound = 100 * time.Millisecond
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
}

func TestDriverWithoutModel(t *testing.T) {
	d := &Driver{Mic: silentMic, Paths: PathsIn(t.TempDir())}
	_, err := d.Start(t.Context(), "f")
	if !errors.Is(err, ErrNoModel) && !errors.Is(err, ErrUnsupported) {
		t.Errorf("Start without a model: %v, want ErrNoModel", err)
	}
}

func TestDriverModelFailsToLoad(t *testing.T) {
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
}

func TestDriverUnloadsWhenIdle(t *testing.T) {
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
}

type closing struct {
	words
	closed chan struct{}
}

func (c *closing) Close() { close(c.closed) }
