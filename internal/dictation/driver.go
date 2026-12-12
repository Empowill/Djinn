// Package dictation turns the machine's microphone into text for a field of the window, locally: Parakeet TDT on
// sherpa-onnx, loaded in Djinn's process, with no network once its model is installed. One field dictates at a
// time. Its text comes as partials (the utterance so far, grey) then one final per utterance (white).
package dictation

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/empowill/djinn/internal/logx"
)

// Driver runs the dictations of the window, one at a time.
type Driver struct {
	// Mic opens the microphone; nil is SystemMicrophone.
	Mic Microphone
	// Open loads the recognizer; nil loads Parakeet from Paths.
	Open  func() (Recognizer, error)
	Paths Paths
	// FirstSound is how long a microphone may take to send its first sound before it counts as none: 3 s if zero.
	FirstSound time.Duration
	// Idle is how long the model stays loaded after the last dictation: 5 minutes if zero.
	Idle time.Duration

	mu     sync.Mutex
	active *Dictation
	// starting is the dictation whose microphone opens, before its first sound: a Stop or another Start cancels it.
	starting *opening
	rec      Recognizer
	loaded   chan struct{} // closed once rec is loaded or failed; nil before the first load
	recErr   error
	idle     *time.Timer
}

// Dictation is the dictation of one field.
type Dictation struct {
	Field string
	// Events carries the dictation's text; it is closed once the dictation is over, its finals out.
	Events <-chan Event

	mic     io.ReadCloser
	sess    *session
	stop    sync.Once
	stopped atomic.Bool
}

// opening is a dictation under way to its first sound.
type opening struct {
	field     string
	cancelled chan struct{}
	once      sync.Once
}

func (o *opening) cancel() { o.once.Do(func() { close(o.cancelled) }) }

// Start opens the microphone and dictates into field until Stop, or until ctx ends. A dictation under way in
// another field is stopped first: its last final still comes. It fails with ErrNoModel before the model is
// installed, ErrNoMicrophone when no sound comes. The model starts loading at once, beside the microphone opening,
// if Prepare has not loaded it already: the sound heard meanwhile waits for it.
func (d *Driver) Start(ctx context.Context, field string) (*Dictation, error) {
	if err := d.installed(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.load()
	d.mu.Unlock()
	// The previous dictation ends, and a start under way is cancelled, before this one opens the microphone: two
	// Starts never leave two microphones open, and only the last one dictates.
	open := &opening{field: field, cancelled: make(chan struct{})}
	d.mu.Lock()
	if prev := d.active; prev != nil {
		d.active = nil
		prev.end()
	}
	if prev := d.starting; prev != nil {
		prev.cancel()
	}
	d.starting = open
	d.mu.Unlock()
	opened := false
	defer func() {
		if !opened {
			d.mu.Lock()
			if d.starting == open {
				d.starting = nil
			}
			d.mu.Unlock()
		}
	}()

	mic := d.Mic
	if mic == nil {
		mic = SystemMicrophone
	}
	sound, err := mic(context.WithoutCancel(ctx))
	if err != nil {
		return nil, err
	}
	first, err := d.firstSound(ctx, open, sound)
	if err != nil {
		_ = sound.Close()
		return nil, err
	}

	events := make(chan Event, 256)
	dict := &Dictation{Field: field, Events: events, mic: sound}
	dict.sess = newSession(func(ev Event) {
		if ev.Kind == Failed {
			logx.L().Warn("dictation failed", "field", field, "utterance", ev.Utterance, "err", ev.Error)
		}
		select {
		case events <- ev:
		case <-ctx.Done():
		}
	})
	d.mu.Lock()
	if d.starting != open {
		// Stopped, or replaced by another Start, while the microphone opened.
		d.mu.Unlock()
		_ = sound.Close()
		return nil, context.Canceled
	}
	d.starting = nil
	opened = true
	if d.idle != nil {
		d.idle.Stop()
	}
	d.active = dict
	// A model loaded already (Prepare, or a dictation within Idle) is the dictation's at once: ready is its first
	// event.
	rec := d.rec
	d.mu.Unlock()
	logx.L().Info("dictation listens", "field", field, "loaded", rec != nil)

	if rec != nil {
		dict.sess.setRecognizer(rec)
	}
	dict.sess.start()
	if rec == nil {
		go func() {
			rec, err := d.recognizer()
			if err != nil {
				dict.sess.fail(err.Error())
				dict.end()
				dict.sess.close()
				return
			}
			dict.sess.setRecognizer(rec)
		}()
	}
	go dict.listen(first)
	go func() {
		select {
		case <-ctx.Done():
			dict.end()
			dict.sess.close()
		case <-dict.sess.done:
		}
		<-dict.sess.done
		// What it heard, without its words: a dictation that wrote nothing says whether sound came, how loud, whether
		// any was speech, and what the engine made of it.
		h := dict.sess.heard()
		logx.L().Info("dictation ended", "field", field, "sound", h.sound.Round(time.Millisecond),
			"loudest", fmt.Sprintf("%.4f", h.loudest), "speech", h.speech, "partials", h.partials, "finals", h.finals,
			"words", h.words, "failures", h.failures)
		close(events)
		d.mu.Lock()
		if d.active == dict {
			d.active = nil
		}
		d.release()
		d.mu.Unlock()
	}()
	return dict, nil
}

// Stop ends the dictation of field, if it is the one under way: the microphone closes, the last utterance gets its
// final, then Events closes. A dictation whose microphone still opens is cancelled: its Start fails with
// context.Canceled.
func (d *Driver) Stop(field string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.starting != nil && d.starting.field == field {
		d.starting.cancel()
		d.starting = nil
		return true
	}
	if d.active == nil || d.active.Field != field {
		return false
	}
	d.active.end()
	d.active = nil
	return true
}

// Active is the field that dictates, or whose microphone opens, or "".
func (d *Driver) Active() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.starting != nil {
		return d.starting.field
	}
	if d.active == nil {
		return ""
	}
	return d.active.Field
}

// end closes the microphone: listen sees its end and finishes the session.
func (dict *Dictation) end() {
	dict.stop.Do(func() {
		dict.stopped.Store(true)
		_ = dict.mic.Close()
	})
}

// listen hands the microphone's sound to the session until it ends.
func (dict *Dictation) listen(first []byte) {
	whole := len(first) / 4 * 4
	dict.sess.push(floats(first[:whole]))
	carry := append([]byte(nil), first[whole:]...) // A read may end inside a sample.
	buf := make([]byte, 4*sampleRate/50)           // 20 ms
	for {
		n, err := dict.mic.Read(buf)
		if n > 0 {
			carry = append(carry, buf[:n]...)
			whole := len(carry) / 4 * 4
			dict.sess.push(floats(carry[:whole]))
			carry = append(carry[:0], carry[whole:]...)
		}
		if err != nil {
			// A microphone closed by end fails as it can; one that ends by itself says why.
			if !errors.Is(err, io.EOF) && !dict.stopped.Load() {
				dict.sess.fail("microphone: " + err.Error())
			}
			dict.end()
			dict.sess.finish()
			return
		}
	}
}

// firstSound waits for the microphone's first sound, its bytes without pw-record's header: a capture program without a
// device waits, or ends. A Stop, another Start or the end of ctx cancels the wait.
func (d *Driver) firstSound(ctx context.Context, open *opening, sound io.Reader) ([]byte, error) {
	limit := d.FirstSound
	if limit == 0 {
		limit = 3 * time.Second
	}
	type read struct {
		b   []byte
		err error
	}
	got := make(chan read, 1)
	go func() {
		b := make([]byte, 4*sampleRate/50)
		n, err := io.ReadAtLeast(sound, b, auHeader)
		b = b[:n]
		if err == nil {
			b, err = skipAU(sound, b)
		}
		if err == nil && len(b) < 4 {
			// Only the header came: the sound is still to come.
			m, rerr := io.ReadAtLeast(sound, b[len(b):cap(b)], 4-len(b))
			b, err = b[:len(b)+m], rerr
		}
		got <- read{b, err}
	}()
	select {
	case r := <-got:
		if r.err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNoMicrophone, r.err)
		}
		return r.b, nil
	case <-open.cancelled:
		return nil, context.Canceled
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(limit):
		return nil, fmt.Errorf("%w: no sound in %v", ErrNoMicrophone, limit)
	}
}

// installed is nil when the model is in place, ErrNoModel before, ErrUnsupported on a system without an engine.
func (d *Driver) installed() error {
	if d.Open != nil {
		return nil
	}
	ok, err := d.Paths.Installed()
	if err != nil {
		return err
	}
	if !ok {
		return ErrNoModel
	}
	return nil
}

// Prepare loads the model ahead of a dictation, in the background, for a field that may dictate soon: loading it takes
// some seconds (2.4 to 7 s measured, W1946), which the first words would wait for. A model loaded already stays loaded
// Idle from now. It tells whether the model is loaded; before the model is installed it does nothing.
func (d *Driver) Prepare() bool {
	if d.installed() != nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.rec != nil {
		d.release()
		return true
	}
	d.load()
	return false
}

// Loaded tells whether the model is loaded: a dictation's words come without waiting for it.
func (d *Driver) Loaded() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.rec != nil
}

// recognizer loads the model once, and waits for a load under way.
func (d *Driver) recognizer() (Recognizer, error) {
	d.mu.Lock()
	loaded := d.load()
	d.mu.Unlock()
	<-loaded
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.rec, d.recErr
}

// load starts loading the model unless it is loaded or loading, and returns the channel closed once it is loaded or
// failed. Once loaded with no dictation under way, it unloads after Idle. Under d.mu.
func (d *Driver) load() chan struct{} {
	if d.loaded == nil {
		loaded := make(chan struct{})
		d.loaded = loaded
		go func() {
			began := time.Now()
			var rec Recognizer
			var err error
			if d.Open != nil {
				rec, err = d.Open()
			} else {
				rec, err = d.openSherpa()
			}
			logx.Took(slog.LevelInfo, "dictation model loaded", began, "err", err)
			d.mu.Lock()
			d.rec, d.recErr = rec, err
			if err != nil {
				d.loaded = nil // The next dictation tries again.
			}
			d.release() // The dictation may be over already, or none came after a Prepare.
			d.mu.Unlock()
			close(loaded)
		}()
	}
	return d.loaded
}

func (d *Driver) openSherpa() (Recognizer, error) {
	r, err := openSherpa(d.Paths.Engine, d.Paths.Model)
	if err != nil {
		return nil, err
	}
	return r, nil
}

// release unloads the model after Idle without a dictation: it takes about a gigabyte. Under d.mu.
func (d *Driver) release() {
	if d.active != nil || d.rec == nil {
		return
	}
	idle := d.Idle
	if idle == 0 {
		idle = 5 * time.Minute
	}
	if d.idle != nil {
		d.idle.Stop()
	}
	d.idle = time.AfterFunc(idle, func() {
		d.mu.Lock()
		if d.active != nil || d.rec == nil {
			d.mu.Unlock()
			return
		}
		rec := d.rec
		d.rec, d.loaded = nil, nil
		d.mu.Unlock()
		// Out of d.mu: unloading takes about 100 ms (W1946), a Status or a Start need not wait for it.
		if c, ok := rec.(interface{ Close() }); ok {
			c.Close()
		}
	})
}

// auHeader is the size of a Sun AU header without annotation, the one pw-record writes.
const auHeader = 24

// skipAU drops the Sun AU header pw-record writes before its samples (little-endian, magic "dns.", then the offset of
// the samples). Into a pipe it cannot write the size of its data: that word stays 0xffffffff, a NaN read as a sample,
// and a NaN in the first frame made the segmenter's noise floor NaN for the whole dictation: no speech, no text (W1937).
// Other capture programs send raw samples, returned as they came.
func skipAU(r io.Reader, b []byte) ([]byte, error) {
	if len(b) < auHeader || string(b[:4]) != "dns." {
		return b, nil
	}
	off := int64(binary.LittleEndian.Uint32(b[4:]))
	if off < auHeader || off > 1<<16 {
		off = auHeader
	}
	if off > int64(len(b)) {
		_, err := io.CopyN(io.Discard, r, off-int64(len(b)))
		return b[:0], err
	}
	return b[off:], nil
}

// floats reads float32 little-endian samples. A sample that is not a number counts as silence: one NaN would stop the
// segmenter and the meter for the rest of the dictation.
func floats(b []byte) []float32 {
	out := make([]float32, len(b)/4)
	for i := range out {
		v := math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			v = 0
		}
		out[i] = v
	}
	return out
}
