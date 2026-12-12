package dictation

import (
	"math"
	"strings"
	"sync"
	"time"
)

// The session schedules a recognizer that reads whole utterances (Parakeet is not a streaming model) so that text
// comes as early as it can. Adapted from the developer's live dictation (game_test, dictee-live/moteur/moteurs.py,
// SessionProgramme, W164): a partial is computed on the utterance under way (first after firstPartial seconds of
// speech, then every partialStep, one computation at a time); after speculate seconds of silence the final is
// computed already, and is the final if the silence reaches silenceEnd; a partial computed just after the end of
// speech, which covers the whole utterance, serves as its final.
const (
	// Sound kept before the start and after the end of speech.
	marginBefore = 0.25
	marginAfter  = 0.15
	firstPartial = 0.3
	partialStep  = 0.5
	// Past this computation time, no more partials: the engine no longer keeps up, the final would wait.
	maxPartialCompute = 2 * time.Second
	// A partial that ends between marginAfter and coverMax seconds after the speech serves as its final.
	coverMax = 0.6
	// levelEvery is how often a dictation tells how loud its sound is: the window's meter moves with the voice.
	levelEvery = 100 * time.Millisecond
)

// Recognizer turns an utterance, mono float32 at 16 kHz, into text.
type Recognizer interface {
	Transcribe(samples []float32) (string, error)
}

// EventKind says what an Event carries.
type EventKind int

const (
	// Partial is the text so far of an utterance under way: shown grey, replaced by the next partial or the final.
	Partial EventKind = iota + 1
	// Final is the text of an utterance, settled: shown white.
	Final
	// Failed says a computation failed; dictation goes on.
	Failed
	// Level tells how loud the sound was since the last Level, and whether it was speech.
	Level
	// Ready says the recognizer is loaded: the text follows.
	Ready
)

// Event is what a dictation tells its field.
type Event struct {
	Kind EventKind
	// Utterance counts the utterances of the dictation from 0: a partial and the final of the same one share it.
	Utterance int
	Text      string
	// Latency is, for a partial, the time since its utterance's speech started; for a final, since it ended. Both
	// from the sound's arrival in Djinn.
	Latency time.Duration
	// Compute is the recognizer's time on this text.
	Compute time.Duration
	// Speculated is set on a final computed before the end of the utterance was known.
	Speculated bool
	// Error says why a computation failed (Failed).
	Error string
	// Loudness is, for a Level, the root mean square of the sound since the last one: 0 when no sound came.
	Loudness float32
	// Speech is, for a Level, whether the segmenter counts the sound as speech: loud enough over the noise.
	Speech bool
}

type utterance struct{ seg, start, end int }

type current struct {
	seg, start, last int
	silent           bool
	partial          int
}

type task struct {
	kind            string // "final", "speculate", "partial"
	seg, start, end int
}

type result struct {
	text    string
	compute time.Duration
}

type session struct {
	rec  Recognizer
	emit func(Event)
	now  func() time.Time

	mu          sync.Mutex
	wake        chan struct{}
	seg         *segmenter
	sound       []float32
	origin      int // index of sound[0], in samples
	total       int
	t0          time.Time
	hasT0       bool
	next        int // the next utterance's number
	finished    []utterance
	cache       map[[2]int]result
	inflight    *task
	cur         *current
	lastCompute time.Duration
	computedAt  int // position of the stream at the end of the last computation
	emitted     map[int]bool
	closed      bool
	ending      bool
	done        chan struct{}
	pending     []Event
	// The sound since the last Level: its sum of squares and its number of samples.
	levelSum float64
	levelN   int
	// What the dictation heard, for its line in the log once it ends.
	tally tally
}

// tally is what a dictation heard and said: told in the log once it ends, without its words.
type tally struct {
	sound    time.Duration
	loudest  float64
	speech   time.Duration
	partials int
	finals   int
	words    int
	failures int
}

func newSession(emit func(Event)) *session {
	return &session{
		emit: emit, now: time.Now, wake: make(chan struct{}, 1), seg: newSegmenter(),
		cache: map[[2]int]result{}, emitted: map[int]bool{}, done: make(chan struct{}),
	}
}

// start runs the session's computations until it ends (finish, then all finals out) or close, and tells how loud its
// sound is meanwhile; done closes once both have stopped.
func (s *session) start() {
	stop := make(chan struct{})
	metered := make(chan struct{})
	go func() {
		defer close(metered)
		s.meter(stop)
	}()
	go func() {
		s.pump()
		close(stop)
		<-metered
		close(s.done)
	}()
}

// meter emits a Level every levelEvery until stop, or until the sound ends: the loudness of the sound pushed since the
// last one, 0 when none came (a microphone that sends nothing shows as such).
func (s *session) meter(stop <-chan struct{}) {
	tick := time.NewTicker(levelEvery)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		s.mu.Lock()
		over := s.ending || s.closed
		level := 0.0
		// Speech was heard since the last Level: sound came, and its last spoken frame ends within it.
		speech := s.levelN > 0 && s.seg.speaking && float64(s.seg.total-s.seg.last) <= levelEvery.Seconds()*sampleRate
		if s.levelN > 0 {
			level = math.Sqrt(s.levelSum / float64(s.levelN))
		}
		s.levelSum, s.levelN = 0, 0
		s.tally.loudest = max(s.tally.loudest, level)
		if speech {
			s.tally.speech += levelEvery
		}
		s.mu.Unlock()
		if over {
			continue
		}
		s.emit(Event{Kind: Level, Utterance: -1, Loudness: float32(level), Speech: speech})
	}
}

// setRecognizer hands the session its recognizer once loaded: sound pushed meanwhile waits for it.
func (s *session) setRecognizer(r Recognizer) {
	s.mu.Lock()
	s.rec = r
	s.pending = append(s.pending, Event{Kind: Ready, Utterance: -1})
	s.mu.Unlock()
	s.poke()
}

func (s *session) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// push takes the sound of the microphone, mono float32 at 16 kHz.
func (s *session) push(samples []float32) {
	s.mu.Lock()
	s.sound = append(s.sound, samples...)
	s.total += len(samples)
	for _, x := range samples {
		s.levelSum += float64(x) * float64(x)
	}
	s.levelN += len(samples)
	t := s.now().Add(-seconds(float64(s.total) / sampleRate))
	if !s.hasT0 || t.Before(s.t0) {
		s.t0, s.hasT0 = t, true
	}
	for _, ev := range s.seg.push(samples) {
		s.event(ev)
	}
	s.trim()
	s.mu.Unlock()
	s.poke()
}

// finish says the sound has ended: the utterance under way ends, and the session ends once its finals are out.
func (s *session) finish() {
	s.mu.Lock()
	for _, ev := range s.seg.finish() {
		s.event(ev)
	}
	s.ending = true
	s.mu.Unlock()
	s.poke()
}

// fail tells the field that something failed; dictation goes on.
func (s *session) fail(msg string) {
	s.mu.Lock()
	s.pending = append(s.pending, Event{Kind: Failed, Utterance: -1, Error: msg})
	s.mu.Unlock()
	s.poke()
}

// close stops the session at once, without the finals left.
func (s *session) close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.poke()
}

func (s *session) event(ev segment) {
	switch ev.kind {
	case segStart:
		s.cur = &current{seg: s.next, start: ev.at, last: ev.at, partial: ev.at}
		s.next++
	case segSilence:
		if s.cur != nil {
			s.cur.silent, s.cur.last = true, ev.end
		}
	case segResume:
		if s.cur != nil {
			s.cur.silent = false
		}
	case segEnd:
		if s.cur != nil {
			s.finished = append(s.finished, utterance{s.cur.seg, ev.start, ev.end})
			s.cur = nil
		}
	}
}

// trim drops the sound no computation can need any more.
func (s *session) trim() {
	keep := s.total - sampleRate
	for _, u := range s.finished {
		keep = min(keep, u.start)
	}
	if s.cur != nil {
		keep = min(keep, s.cur.start)
	}
	keep -= int(marginBefore*sampleRate) + sampleRate
	if keep-s.origin > 10*sampleRate {
		s.sound = append(s.sound[:0:0], s.sound[keep-s.origin:]...)
		s.origin = keep
	}
}

func (s *session) extract(a, b int) []float32 {
	a, b = max(s.origin, a), min(s.total, b)
	if b <= a {
		return nil
	}
	return append([]float32(nil), s.sound[a-s.origin:b-s.origin]...)
}

func (s *session) age(n int) time.Duration {
	if !s.hasT0 {
		return 0
	}
	return s.now().Sub(s.t0.Add(seconds(float64(n) / sampleRate)))
}

// choose returns the next computation, or nil; it emits the finals already computed. Under s.mu.
func (s *session) choose() *task {
	for len(s.finished) > 0 {
		u := s.finished[0]
		if r, ok := s.cache[[2]int{u.seg, u.end}]; ok {
			s.finished = s.finished[1:]
			s.final(u, r, true)
			continue
		}
		if s.inflight != nil && (s.inflight.seg == u.seg && s.inflight.end == u.end || s.awaitPartial(u.seg, u.end)) {
			return nil
		}
		return &task{"final", u.seg, u.start, u.end}
	}
	c := s.cur
	if c == nil || s.ending {
		return nil
	}
	if c.silent {
		if _, ok := s.cache[[2]int{c.seg, c.last}]; ok {
			return nil
		}
		if s.inflight != nil && (s.inflight.seg == c.seg && s.inflight.end == c.last || s.awaitPartial(c.seg, c.last)) {
			return nil
		}
		return &task{"speculate", c.seg, c.start, c.last}
	}
	if s.lastCompute > maxPartialCompute || s.inflight != nil {
		return nil
	}
	step := partialStep
	if c.partial == c.start {
		step = firstPartial
	}
	// Between two computations, at least the time of the last one: the engine stays free half the time, and the
	// final, computed after speculate seconds of silence, seldom waits behind a partial.
	free := float64(s.total-s.computedAt) >= s.lastCompute.Seconds()*sampleRate
	if free && float64(s.total-c.partial) >= step*sampleRate {
		c.partial = s.total
		return &task{"partial", c.seg, c.start, s.total}
	}
	return nil
}

// awaitPartial: the computation under way is a partial that will cover utterance seg up to end + marginAfter.
func (s *session) awaitPartial(seg, end int) bool {
	v := s.inflight
	return v != nil && v.kind == "partial" && v.seg == seg &&
		float64(end)+marginAfter*sampleRate <= float64(v.end) && float64(v.end) <= float64(end)+coverMax*sampleRate
}

// lastSpoken is the end of speech of utterance seg if it is over or silent, else -1.
func (s *session) lastSpoken(seg int) int {
	for _, u := range s.finished {
		if u.seg == seg {
			return u.end
		}
	}
	c := s.cur
	if c != nil && c.seg == seg {
		if c.silent {
			return c.last
		}
		if float64(s.seg.last)+marginAfter*sampleRate <= float64(s.total) {
			return s.seg.last
		}
	}
	return -1
}

func (s *session) final(u utterance, r result, speculated bool) {
	s.emitted[u.seg] = true
	for k := range s.cache {
		if k[0] <= u.seg {
			delete(s.cache, k)
		}
	}
	s.pending = append(s.pending, Event{
		Kind: Final, Utterance: u.seg, Text: r.text, Latency: s.age(u.end), Compute: r.compute, Speculated: speculated,
	})
}

func (s *session) partial(seg, start int, r result) {
	s.pending = append(s.pending, Event{
		Kind: Partial, Utterance: seg, Text: r.text, Latency: s.age(start), Compute: r.compute,
	})
}

// flush emits the events gathered under the lock, outside it: a slow reader holds no push.
func (s *session) flush() {
	s.mu.Lock()
	out := s.pending
	s.pending = nil
	for _, ev := range out {
		switch ev.Kind {
		case Partial:
			s.tally.partials++
		case Final:
			s.tally.finals++
			s.tally.words += len(strings.Fields(ev.Text))
		case Failed:
			s.tally.failures++
		}
	}
	s.mu.Unlock()
	for _, ev := range out {
		s.emit(ev)
	}
}

func (s *session) pump() {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		s.mu.Lock()
		var t *task
		if !s.closed && s.rec != nil {
			t = s.choose()
		}
		over := s.closed || s.ending && t == nil && s.inflight == nil && len(s.finished) == 0
		if t == nil {
			s.mu.Unlock()
			s.flush()
			if over {
				return
			}
			select {
			case <-s.wake:
			case <-tick.C:
			}
			continue
		}
		a, b := t.start-int(marginBefore*sampleRate), t.end
		if t.kind != "partial" {
			b = t.end + int(marginAfter*sampleRate)
		}
		sound := s.extract(a, b)
		s.inflight = t
		rec := s.rec
		s.mu.Unlock()
		s.flush()

		began := s.now()
		text, err := rec.Transcribe(sound)
		r := result{text: text, compute: s.now().Sub(began)}

		s.mu.Lock()
		s.inflight = nil
		s.lastCompute = r.compute
		s.computedAt = s.total
		if err != nil {
			s.pending = append(s.pending, Event{Kind: Failed, Utterance: t.seg, Error: err.Error()})
			r.text = ""
		}
		switch t.kind {
		case "final":
			if len(s.finished) > 0 && s.finished[0].seg == t.seg {
				s.finished = s.finished[1:]
			}
			s.final(utterance{t.seg, t.start, t.end}, r, false)
		case "speculate":
			s.cache[[2]int{t.seg, t.end}] = r
			if r.text != "" && !s.emitted[t.seg] {
				s.partial(t.seg, t.start, r)
			}
		default:
			// A partial that left just after the end of speech covers the whole utterance already: it is its final.
			if d := s.lastSpoken(t.seg); d >= 0 && float64(d)+marginAfter*sampleRate <= float64(t.end) &&
				float64(t.end) <= float64(d)+coverMax*sampleRate {
				s.cache[[2]int{t.seg, d}] = r
			}
			if r.text != "" && !s.emitted[t.seg] {
				s.partial(t.seg, t.start, r)
			}
		}
		s.mu.Unlock()
		s.flush()
	}
}

func seconds(f float64) time.Duration { return time.Duration(f * float64(time.Second)) }

// heard is what the session heard and said so far, for the log.
func (s *session) heard() tally {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tally
	t.sound = seconds(float64(s.total) / sampleRate)
	return t
}
