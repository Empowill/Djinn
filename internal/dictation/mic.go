package dictation

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

// ErrNoMicrophone says the machine has no microphone Djinn can hear: no capture program, or one that sends no
// sound.
var ErrNoMicrophone = errors.New("no microphone")

// Microphone opens the machine's microphone: the stream it returns is mono float32 little-endian at 16 kHz, until it
// is closed; pw-record's starts with a Sun AU header, which the driver drops (skipAU).
type Microphone func(ctx context.Context) (io.ReadCloser, error)

// captures are the programs that record the default microphone, in order of preference: PipeWire's, PulseAudio's,
// ALSA's on Linux, and ffmpeg on macOS. Djinn links no audio library: it builds without CGO.
func captures() [][]string {
	switch runtime.GOOS {
	case "linux":
		return [][]string{
			{"pw-record", "--rate", "16000", "--channels", "1", "--format", "f32", "-"},
			{"parec", "--rate=16000", "--channels=1", "--format=float32le", "--raw"},
			{"arecord", "-q", "-f", "FLOAT_LE", "-r", "16000", "-c", "1", "-t", "raw"},
		}
	case "darwin":
		return [][]string{
			{"ffmpeg", "-loglevel", "error", "-f", "avfoundation", "-i", ":default", "-ac", "1", "-ar", "16000", "-f", "f32le", "-"},
		}
	}
	return nil
}

// CaptureProgram is the program SystemMicrophone runs, or "" when the machine has none.
func CaptureProgram() string {
	for _, c := range captures() {
		if _, err := exec.LookPath(c[0]); err == nil {
			return c[0]
		}
	}
	return ""
}

// SystemMicrophone records the default microphone with the first capture program found.
func SystemMicrophone(ctx context.Context) (io.ReadCloser, error) {
	for _, c := range captures() {
		path, err := exec.LookPath(c[0])
		if err != nil {
			continue
		}
		cmd := exec.CommandContext(ctx, path, c[1:]...)
		stderr := &tail{}
		cmd.Stderr = stderr
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrNoMicrophone, c[0], err)
		}
		return &capture{cmd: cmd, out: out, stderr: stderr, name: c[0]}, nil
	}
	if names := captures(); len(names) > 0 {
		var progs []string
		for _, c := range names {
			progs = append(progs, c[0])
		}
		return nil, fmt.Errorf("%w: none of %s is installed", ErrNoMicrophone, strings.Join(progs, ", "))
	}
	return nil, fmt.Errorf("%w: Djinn cannot record sound on %s yet", ErrNoMicrophone, runtime.GOOS)
}

// capture is the sound of a capture program; closing it stops the program.
type capture struct {
	cmd    *exec.Cmd
	out    io.ReadCloser
	stderr *tail
	name   string
	once   sync.Once
	waited sync.Once
	err    error
}

// wait reaps the program once, and keeps how it ended.
func (c *capture) wait() error {
	c.waited.Do(func() { c.err = c.cmd.Wait() })
	return c.err
}

func (c *capture) Read(p []byte) (int, error) {
	n, err := c.out.Read(p)
	if errors.Is(err, io.EOF) {
		if werr := c.wait(); werr != nil {
			return n, fmt.Errorf("%s: %w: %s", c.name, werr, c.stderr.String())
		}
	}
	return n, err
}

func (c *capture) Close() error {
	c.once.Do(func() {
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		_ = c.wait() // Wait closes its pipe.
	})
	return nil
}

// tail keeps the last bytes a program writes on its error output, for its error.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 1024 {
		t.b = t.b[len(t.b)-1024:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(bytes.TrimSpace(t.b))
}
