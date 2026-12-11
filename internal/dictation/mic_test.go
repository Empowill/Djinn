package dictation

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestSystemMicrophone records half a second of the machine's microphone, where DJINN_DICTATION_MIC=1 says it has
// one, then closes it: the capture program stops.
// TestSystemMicrophone is serial: it opens the machine's one microphone.
func TestSystemMicrophone(t *testing.T) {
	if os.Getenv("DJINN_DICTATION_MIC") != "1" {
		t.Skip("DJINN_DICTATION_MIC=1 not set: the machine may have no microphone")
	}
	mic, err := SystemMicrophone(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 4*sampleRate/2)
	began := time.Now()
	if _, err := io.ReadFull(mic, b); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s sent half a second of sound in %v", CaptureProgram(), time.Since(began).Round(time.Millisecond))
	_ = mic.Close()
	if c, ok := mic.(*capture); ok && c.cmd.ProcessState == nil {
		t.Error("the capture program was not reaped")
	}
}

// TestMicrophoneWithoutProgram is serial: it sets PATH.
func TestMicrophoneWithoutProgram(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if CaptureProgram() != "" {
		t.Skip("a capture program is found without PATH")
	}
	if _, err := exec.LookPath("pw-record"); err == nil {
		t.Fatal("PATH still finds pw-record")
	}
	_, err := SystemMicrophone(t.Context())
	if err == nil {
		t.Fatal("a microphone without capture program")
	}
	if !errors.Is(err, ErrNoMicrophone) {
		t.Errorf("%v, want ErrNoMicrophone", err)
	}
}
