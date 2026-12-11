//go:build linux || darwin

package dictation

import (
	"os"
	"strings"
	"testing"
	"time"
	"unicode"
)

// TestParakeetOnRecording dictates a recording through the real engine, at the pace of a microphone: partials, then
// one final per utterance, its text close to the reference. The engine and its model are not in the repository nor
// in CI: the test runs where DJINN_DICTATION_LIB (sherpa-onnx's libraries), DJINN_DICTATION_MODEL (Parakeet's
// folder), DJINN_DICTATION_WAV and DJINN_DICTATION_TEXT (its words) are set, and logs its latencies.
// TestParakeetOnRecording is serial: it loads the real model, about a gigabyte, and measures its pace.
func TestParakeetOnRecording(t *testing.T) {
	libDir, modelDir := os.Getenv("DJINN_DICTATION_LIB"), os.Getenv("DJINN_DICTATION_MODEL")
	wavPath, want := os.Getenv("DJINN_DICTATION_WAV"), os.Getenv("DJINN_DICTATION_TEXT")
	if libDir == "" || modelDir == "" || wavPath == "" || want == "" {
		t.Skip("DJINN_DICTATION_LIB, DJINN_DICTATION_MODEL, DJINN_DICTATION_WAV and DJINN_DICTATION_TEXT not set")
	}
	f, err := os.Open(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	sound, err := ReadWAV(f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	rec, err := openSherpa(libDir, modelDir)
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close() // The driver's idle unload comes after the test.
	t.Logf("model loaded in %v", time.Since(began).Round(time.Millisecond))
	// One utterance first, so that the engine's first run (its allocations) is not in the measures.
	if _, err := rec.Transcribe(sound[:sampleRate]); err != nil {
		t.Fatal(err)
	}

	d := &Driver{Mic: recording(sound, 1), Open: func() (Recognizer, error) { return rec, nil }}
	dict, err := d.Start(t.Context(), "field")
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, dict)
	got := judge(t, events)
	if wer := wordErrorRate(want, got); wer > 0.25 {
		t.Errorf("final text %q is too far from %q: word error rate %.2f", got, want, wer)
	} else {
		t.Logf("final text %q, word error rate %.2f against %q", got, wer, want)
	}
}

// wordErrorRate is the edit distance in words between want and got, over the words of want; case and punctuation
// aside.
func wordErrorRate(want, got string) float64 {
	norm := func(s string) []string {
		return strings.Fields(strings.Map(func(r rune) rune {
			if unicode.IsPunct(r) && r != '\'' {
				return ' '
			}
			return r
		}, strings.ToLower(s)))
	}
	a, b := norm(want), norm(got)
	if len(a) == 0 {
		return 0
	}
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			sub := prev[j-1]
			if a[i-1] != b[j-1] {
				sub++
			}
			cur[j] = min(sub, prev[j]+1, cur[j-1]+1)
		}
		prev = cur
	}
	return float64(prev[len(b)]) / float64(len(a))
}
