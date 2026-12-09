package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestConsoleTail: the start after a crash reads what the last djinn up wrote in the console log from its offset on,
// in the older file when a start rolled the log over, even when the run wrote from its first byte (W1817).
func TestConsoleTail(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		before  string // the console log before the run
		rotated bool   // a start rolled it over after the run
		want    []string
	}{
		{name: "the run after an older one", before: "older\n", want: []string{"the run's", "last"}},
		{name: "the run from the first byte, rolled over", rotated: true, want: []string{"the run's", "last"}},
		{name: "the run after an older one, rolled over", before: "older\n", rotated: true,
			want: []string{"the run's", "last"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "console.log")
			if err := os.WriteFile(path, []byte(c.before+"the run's\n\nlast\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			id := fileID(f)
			f.Close()
			if c.rotated {
				if id == 0 && c.before == "" {
					t.Skip("this system gives no file id: a run from the first byte is not known again")
				}
				if err := os.Rename(path, path+".1"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(strings.Repeat("the next start's line\n", 3)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := consoleTail(path, int64(len(c.before)), id); !slices.Equal(got, c.want) {
				t.Errorf("consoleTail = %q, want %q", got, c.want)
			}
		})
	}
}

// TestLookLate: a core the system writes after the start looked is found by the look that follows; a look ends when
// none may come.
func TestLookLate(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		after int32 // the look that finds it; 0: none
		later bool  // whether one may still come when none is found
		want  string
	}{
		{name: "found at the third look", after: 3, later: true, want: "/var/crash/core"},
		{name: "none may come", later: false},
		{name: "none within the wait", later: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var looks atomic.Int32
			find := func(lastRun) (string, string, bool) {
				if n := looks.Add(1); c.after != 0 && n >= c.after {
					return "/var/crash/core", "", false
				}
				return "", "none yet", c.later
			}
			if got := lookLate(lastRun{Pid: 1}, find, time.Millisecond, 100*time.Millisecond); got != c.want {
				t.Errorf("lookLate = %q, want %q", got, c.want)
			}
			if !c.later && looks.Load() != 1 {
				t.Errorf("looked %d times, want once", looks.Load())
			}
		})
	}
}
