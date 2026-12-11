package dictation

import (
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// chunk is the sound a microphone hands over at once: 20 ms.
const chunk = sampleRate / 50

// dictate feeds sound to a session in chunks of 20 ms, one per tick, at the pace of a microphone when realTime (else
// five times faster), then ends it and returns its events once its finals are out, its levels and its ready aside.
func dictate(t *testing.T, rec Recognizer, sound []float32, realTime bool) []Event {
	t.Helper()
	var mu sync.Mutex
	var events []Event
	s := newSession(func(ev Event) {
		if ev.Kind == Level || ev.Kind == Ready {
			return
		}
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})
	s.setRecognizer(rec)
	s.start()
	pace := 20 * time.Millisecond
	if !realTime {
		pace /= 5
	}
	tick := time.NewTicker(pace)
	defer tick.Stop()
	for i := 0; i < len(sound); i += chunk {
		if i > 0 {
			<-tick.C
		}
		s.push(sound[i:min(i+chunk, len(sound))])
	}
	s.finish()
	select {
	case <-s.done:
	case <-time.After(time.Minute):
		s.close()
		t.Fatal("the session did not end within a minute of its sound")
	}
	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(events)
}

// judge checks that every utterance has its partials, then one final, and none after; it logs the latencies and
// returns the final texts joined.
func judge(t *testing.T, events []Event) string {
	t.Helper()
	final := map[int]bool{}
	var firsts, finals []time.Duration
	var texts []string
	partials := 0
	for _, ev := range events {
		switch ev.Kind {
		case Partial:
			if final[ev.Utterance] {
				t.Errorf("partial %q of utterance %d after its final", ev.Text, ev.Utterance)
			}
			if partials == 0 || !slices.ContainsFunc(events[:slices.Index(events, ev)], func(e Event) bool {
				return e.Kind == Partial && e.Utterance == ev.Utterance
			}) {
				firsts = append(firsts, ev.Latency)
			}
			partials++
		case Final:
			if final[ev.Utterance] {
				t.Errorf("second final %q of utterance %d", ev.Text, ev.Utterance)
			}
			final[ev.Utterance] = true
			finals = append(finals, ev.Latency)
			if ev.Text != "" {
				texts = append(texts, ev.Text)
			}
		case Failed:
			t.Errorf("utterance %d failed: %s", ev.Utterance, ev.Error)
		}
	}
	if partials == 0 {
		t.Error("no partial text")
	}
	if len(finals) == 0 {
		t.Error("no final text")
	}
	t.Logf("%d utterances, %d partials; first partial after speech start: %v (median %v); final after speech end: "+
		"%v (median %v)", len(finals), partials, firsts, median(firsts), finals, median(finals))
	return strings.Join(texts, " ")
}

func median(d []time.Duration) time.Duration {
	if len(d) == 0 {
		return 0
	}
	s := slices.Sorted(slices.Values(d))
	return s[len(s)/2]
}

// words is a recognizer that hears one word per 200 ms of sound, at once.
type words struct {
	mu    sync.Mutex
	calls int
}

func (w *words) Transcribe(samples []float32) (string, error) {
	w.mu.Lock()
	w.calls++
	w.mu.Unlock()
	n := len(samples) / (sampleRate / 5)
	return strings.TrimSpace(strings.Repeat("word ", n)), nil
}

// speech is a sound of quiet noise with bursts of tone where speech would be: each pair is a start and an end in
// seconds; it lasts until end.
func speech(end float64, bursts ...[2]float64) []float32 {
	out := make([]float32, int(end*sampleRate))
	for i := range out {
		out[i] = float32(0.001 * math.Sin(float64(i)*0.37))
	}
	for _, b := range bursts {
		for i := int(b[0] * sampleRate); i < int(b[1]*sampleRate); i++ {
			out[i] = float32(0.2 * math.Sin(2*math.Pi*220*float64(i)/sampleRate))
		}
	}
	return out
}

func TestSegmenterCutsUtterances(t *testing.T) {
	t.Parallel()
	s := newSegmenter()
	var evs []segment
	sound := speech(4, [2]float64{0.5, 1.5}, [2]float64{1.6, 2}, [2]float64{3, 3.4})
	for i := 0; i < len(sound); i += chunk {
		evs = append(evs, s.push(sound[i:min(i+chunk, len(sound))])...)
	}
	evs = append(evs, s.finish()...)
	var kinds []segmentKind
	for _, e := range evs {
		kinds = append(kinds, e.kind)
	}
	// A pause of 0.1 s keeps one utterance; one of 0.2 s speculates; one of 0.5 s ends it.
	want := []segmentKind{segStart, segSilence, segEnd, segStart, segSilence, segEnd}
	if !slices.Equal(kinds, want) {
		t.Fatalf("events %v, want %v", kinds, want)
	}
	if evs[0].at != 8000 || evs[2].start != 8000 || evs[2].end != 32000 {
		t.Errorf("first utterance %+v %+v: want 0.5 s to 2 s (8000 to 32000)", evs[0], evs[2])
	}
}

func TestSegmenterCutsLongSpeech(t *testing.T) {
	t.Parallel()
	s := newSegmenter()
	var ends int
	sound := speech(17, [2]float64{0.5, 17})
	for i := 0; i < len(sound); i += chunk {
		for _, e := range s.push(sound[i:min(i+chunk, len(sound))]) {
			if e.kind == segEnd {
				ends++
			}
		}
	}
	if ends != 1 {
		t.Errorf("%d ends in 16.5 s of speech, want 1 cut at 15 s", ends)
	}
}

func TestSessionPartialsThenOneFinal(t *testing.T) {
	t.Parallel()
	sound := speech(5, [2]float64{0.5, 2}, [2]float64{3, 4})
	events := dictate(t, &words{}, sound, false)
	judge(t, events)
	var finals []string
	for _, ev := range events {
		if ev.Kind == Final {
			finals = append(finals, ev.Text)
		}
	}
	// Each final covers its utterance with the margins: 1.5 s + 0.4 s, 1 s + 0.4 s.
	if want := []string{strings.TrimSpace(strings.Repeat("word ", 9)), strings.TrimSpace(strings.Repeat("word ", 7))}; !slices.Equal(finals, want) {
		t.Errorf("finals %q, want %q", finals, want)
	}
}

func TestSessionWaitsForItsRecognizer(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var events []Event
	s := newSession(func(ev Event) {
		if ev.Kind == Level || ev.Kind == Ready {
			return
		}
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})
	s.start()
	sound := speech(2, [2]float64{0.2, 1})
	for i := 0; i < len(sound); i += chunk {
		s.push(sound[i:min(i+chunk, len(sound))])
	}
	s.finish()
	// A session that ended without its recognizer would emit no final: the one final checked below says it waited.
	select {
	case <-s.done:
		t.Fatal("the session ended without its recognizer")
	default:
	}
	s.setRecognizer(&words{})
	select {
	case <-s.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the session did not end once its recognizer came")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 || events[0].Kind != Final || events[0].Text == "" {
		t.Errorf("events %+v, want one final", events)
	}
}

// TestSessionMeter: about ten times a second, a dictation tells how loud its sound is, and whether it is speech, so that
// the window shows the microphone hearing (W1932: nothing showed it, and no text came); no sound at all is a level of
// 0; once the sound ends, no level comes.
func TestSessionMeter(t *testing.T) {
	t.Parallel()
	levels := make(chan Event, 256)
	s := newSession(func(ev Event) {
		if ev.Kind == Level {
			levels <- ev
		}
	})
	s.setRecognizer(&words{})
	s.start()
	// until pushes sound, if any, before each level, until one is as want says.
	until := func(name string, sound []float32, want func(Event) bool) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			if sound != nil {
				s.push(sound)
			}
			select {
			case ev := <-levels:
				if want(ev) {
					return
				}
			case <-deadline:
				t.Fatalf("no level of %s within 5 s", name)
			}
		}
	}
	noise, voice := speech(0.1), speech(0.1, [2]float64{0, 0.1})
	until("noise", noise, func(ev Event) bool { return !ev.Speech && ev.Loudness > 0 && ev.Loudness < 0.002 })
	until("speech", voice, func(ev Event) bool { return ev.Speech && ev.Loudness > 0.1 })
	until("no sound", nil, func(ev Event) bool { return !ev.Speech && ev.Loudness == 0 })
	s.finish()
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the session did not end")
	}
	for len(levels) > 0 {
		<-levels
	}
	select {
	case ev := <-levels:
		t.Errorf("a level after the end: %+v", ev)
	case <-time.After(2 * levelEvery):
	}
	if h := s.heard(); h.loudest < 0.1 || h.speech == 0 || h.sound == 0 {
		t.Errorf("heard %+v: want the loudest level, some speech and some sound", h)
	}
}

func TestReadWAVResamples(t *testing.T) {
	t.Parallel()
	// 48 kHz stereo, 16 bits: 4800 frames, 0.1 s.
	var b strings.Builder
	data := make([]byte, 4800*2*2)
	for i := range 4800 {
		v := int16(16384)
		data[i*4], data[i*4+1] = byte(v), byte(v>>8)
		data[i*4+2], data[i*4+3] = 0, 0
	}
	le := func(n uint32, w int) string {
		s := make([]byte, w)
		for i := range w {
			s[i] = byte(n >> (8 * i))
		}
		return string(s)
	}
	b.WriteString("RIFF" + le(uint32(36+len(data)), 4) + "WAVE")
	b.WriteString("fmt " + le(16, 4) + le(1, 2) + le(2, 2) + le(48000, 4) + le(48000*4, 4) + le(4, 2) + le(16, 2))
	b.WriteString("data" + le(uint32(len(data)), 4) + string(data))
	got, err := ReadWAV(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1600 || math.Abs(float64(got[0])-0.25) > 1e-6 {
		t.Errorf("%d samples, first %v: want 1600 at 0.25", len(got), got[0])
	}
}
