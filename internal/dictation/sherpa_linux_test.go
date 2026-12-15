package dictation

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// residentMB is the process's resident memory, in MB.
func residentMB(t *testing.T) int64 {
	t.Helper()
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(line, "VmRSS:"); ok {
			kb, err := strconv.ParseInt(strings.Fields(rest)[0], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return kb / 1024
		}
	}
	t.Fatal("no VmRSS")
	return 0
}

// TestParakeetUnloadGivesMemoryBack loads and unloads the real model a few times, as a focus that loads it ahead and
// the idle unload do over a day: each unload gives its gigabyte back. Before malloc_trim, glibc kept it: 655, 1451, then
// 2088 MB left after the 1st, 3rd and 4th unload (W1946). It runs where DJINN_DICTATION_LIB and DJINN_DICTATION_MODEL
// are set, as TestParakeetOnRecording.
func TestParakeetUnloadGivesMemoryBack(t *testing.T) {
	libDir, modelDir := os.Getenv("DJINN_DICTATION_LIB"), os.Getenv("DJINN_DICTATION_MODEL")
	if libDir == "" || modelDir == "" {
		t.Skip("DJINN_DICTATION_LIB and DJINN_DICTATION_MODEL not set")
	}
	before := residentMB(t)
	for i := range 3 {
		rec, err := openSherpa(libDir, modelDir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rec.Transcribe(make([]float32, 2*sampleRate)); err != nil {
			t.Fatal(err)
		}
		loaded := residentMB(t)
		rec.Close()
		left := residentMB(t)
		t.Logf("load %d: %d MB loaded, %d MB once unloaded (%d MB before the first)", i+1, loaded, left, before)
		if left-before > 300 {
			t.Errorf("load %d: %d MB kept once unloaded", i+1, left-before)
		}
	}
}
