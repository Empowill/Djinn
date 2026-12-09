package main

import (
	"context"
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
	// abort(3) ends on a fault (hlt on amd64) when the handler of Go returned before the process died of the signal
	// raised again: rare, a core either way.
	if !status.Signaled() || (status.Signal() != syscall.SIGABRT && status.Signal() != syscall.SIGSEGV) {
		b, _ := os.ReadFile(filepath.Join(home, LogFile))
		t.Fatalf("djinn up ended with %v, want the abort signal (or the fault abort ends on); its output:\n%s", crashing.ProcessState, b)
	}
	run, ok := readRun(home)
	if !ok || run.Pid != crashing.Process.Pid || run.Console <= 0 {
		t.Fatalf("the run noted: %+v, %v; want pid %d, its output in the console log after the older line", run, ok,
			crashing.Process.Pid)
	}
	if !status.CoreDump() {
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
	// The kernel hands the core to the core pattern's program, which may write it after the start looked: then the
	// start looks again in the background (keepCore, TestLookLate), which this test does not wait for.
	_, after, found := strings.Cut(text, "\nCore: ")
	if !found {
		if !strings.Contains(text, "No core: ") {
			t.Errorf("the crash file does not say why there is no core:\n%s", text)
		}
		return
	}
	core, _, _ := strings.Cut(after, ", copied to ")
	if !status.CoreDump() || !strings.HasPrefix(core, "/") {
		t.Fatalf("the crash file names a core %q, the process dumped one: %v", core, status.CoreDump())
	}
	// Its copy ends with a line in the log: the system wrote it whole by then.
	logFile := filepath.Join(logx.Folder(home), logx.File)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for deadline := time.Now().Add(time.Minute); ; <-tick.C {
		b, _ := os.ReadFile(logFile)
		if strings.Contains(string(b), "kept the last core") {
			break
		} else if strings.Contains(string(b), "keep the last core") || time.Now().After(deadline) {
			t.Fatalf("the core %s is not kept:\n%s", core, b)
		}
	}
	src, _ := os.Stat(core)
	dst, _ := os.Stat(keptCore(home, core))
	if src == nil || dst == nil || src.Size() != dst.Size() {
		t.Errorf("the core kept is not a whole copy: %v, %v", src, dst)
	}
}

// TestOfRun: a core or an apport report is of the run when its process is djinn up or a child of it (its web
// process); another program's, or a file that is not a core, is not.
func TestOfRun(t *testing.T) {
	t.Parallel()
	report := func(pid, ppid int) string {
		return fmt.Sprintf("ProblemType: Crash\nExecutablePath: /usr/lib/WebKitWebProcess\nProcStatus:\n Name:\t"+
			"WebKitWebProcess\n Pid:\t%d\n PPid:\t%d\nCoreDump: base64\n PPid:\t4242\n", pid, ppid)
	}
	for _, c := range []struct {
		name, file, text string
		want             bool
	}{
		{name: "the web process of the run", file: "_usr_lib_WebKitWebProcess.1000.crash", text: report(77, 4242),
			want: true},
		{name: "another program's web process", file: "_usr_lib_WebKitWebProcess.1000.crash", text: report(77, 99)},
		{name: "past the core: not read", file: "_usr_lib_WebKitWebProcess.1000.crash", text: report(77, 98)},
		{name: "not a core", file: "core.djinn.1000.4242", text: "process memory"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), c.file)
			if err := os.WriteFile(path, []byte(c.text), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := ofRun(path, 4242); got != c.want {
				t.Errorf("ofRun = %v, want %v", got, c.want)
			}
		})
	}
}
