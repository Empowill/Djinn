package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/empowill/djinn/internal/logx"
	"github.com/empowill/djinn/internal/server"
	"github.com/empowill/djinn/internal/testx/cabort"
)

// abortLine is what the djinn up of TestUpAbortLeavesItsStderrAndCore writes on its standard error before it aborts.
const abortLine = "djinn test: aborting in C"

// setTestAbort makes the djinn up of a test that asks it (DJINN_TEST_ABORT=1) abort in C once it serves, a core asked.
func setTestAbort() {
	if os.Getenv("DJINN_TEST_ABORT") != "1" {
		return
	}
	coresWanted = true
	afterServe = func() {
		fmt.Fprintln(os.Stderr, abortLine)
		cabort.Abort()
	}
}

// TestUpAbortLeavesItsStderrAndCore: a djinn up started in the background (its output in the console log) aborts in
// C, as glibc does on a corrupted heap (W1817, tilasm L162). The next start says it did not stop cleanly, and its
// crash file holds Go's report, the last lines of the standard error with the abort's, and the core, which it copies
// into the data folder when the machine's core pattern lets the kernel write one.
func TestUpAbortLeavesItsStderrAndCore(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.MkdirAll(logx.Folder(home), 0o700); err != nil {
		t.Fatal(err)
	}
	console, err := os.OpenFile(filepath.Join(home, LogFile), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer console.Close()
	// A line of an older run, which the crash file does not get.
	if _, err := console.WriteString("an older djinn up's line\n"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	bin := t.TempDir()
	crashing := exec.CommandContext(ctx, os.Args[0], "up")
	crashing.Env = environ(home, bin, "DJINN_TEST_ABORT=1")
	crashing.Stdout, crashing.Stderr = console, console
	if err := crashing.Run(); err == nil {
		t.Fatal("the djinn up that aborts ended without an error")
	}
	status, _ := crashing.ProcessState.Sys().(syscall.WaitStatus)
	if !status.Signaled() || status.Signal() != syscall.SIGABRT {
		b, _ := os.ReadFile(filepath.Join(home, LogFile))
		t.Fatalf("djinn up ended with %v, want the abort signal; its output:\n%s", crashing.ProcessState, b)
	}
	run, ok := readRun(home)
	if !ok || run.Pid != crashing.Process.Pid || run.Console <= 0 {
		t.Fatalf("the run noted: %+v, %v; want pid %d, its output in the console log after the older line", run, ok,
			crashing.Process.Pid)
	}
	// The kernel hands the core to the core pattern's program, which may still write it.
	core := ""
	if status.CoreDump() {
		for deadline := time.Now().Add(30 * time.Second); core == "" && time.Now().Before(deadline); {
			if core, _ = findCore(run); core == "" {
				time.Sleep(200 * time.Millisecond)
			}
		}
		if core == "" {
			_, why := findCore(run)
			t.Logf("a core was dumped, and this machine keeps it out of reach: %s", why)
		}
	} else {
		t.Logf("no core dumped: the core pattern or the hard limit forbids it on this machine")
	}
	stale, err := server.ReadAddr(home)
	if err != nil {
		t.Fatal(err)
	}

	again := exec.Command(os.Args[0], "up")
	again.Env = environ(home, bin)
	errs := &buffer{}
	again.Stderr = errs
	if err := again.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Process.Signal(syscall.SIGINT); _ = again.Wait() })
	answering(t, home, errs.String, stale)
	if !strings.Contains(errs.String(), "did not stop cleanly") {
		t.Errorf("the next start did not say the last one did not stop cleanly:\n%s", errs.String())
	}
	crashes := logx.Crashes(logx.Folder(home))
	if len(crashes) != 1 {
		t.Fatalf("crash files kept: %v, want one", crashes)
	}
	b, err := os.ReadFile(crashes[0])
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, want := range []string{
		"SIGABRT",
		fmt.Sprintf("djinn up %d, started ", run.Pid),
		"standard error (logs/console.log)",
		abortLine,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the crash file lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "an older djinn up's line") {
		t.Errorf("the crash file holds an older run's line:\n%s", text)
	}
	if core == "" {
		if !strings.Contains(text, "No core: ") {
			t.Errorf("the crash file does not say why there is no core:\n%s", text)
		}
		return
	}
	if !strings.Contains(text, "Core: "+core) {
		t.Errorf("the crash file does not name the core %s:\n%s", core, text)
	}
	kept := keptCore(home, core)
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(200 * time.Millisecond) {
		if _, err := os.Stat(kept); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) || time.Now().After(deadline) {
			t.Fatalf("the core is not kept in the data folder: %v", err)
		}
	}
	src, _ := os.Stat(core)
	dst, _ := os.Stat(kept)
	if src == nil || dst == nil || src.Size() != dst.Size() {
		t.Errorf("the core kept is not a whole copy: %v, %v", src, dst)
	}
}
