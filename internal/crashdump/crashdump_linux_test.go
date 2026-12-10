package crashdump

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
	"github.com/empowill/djinn/internal/testx/cabort"
)

// childHome, set by TestAbortInC, makes the test binary the process that crashes, its data folder that home.
const childHome = "DJINN_CRASHDUMP_CHILD"

// abortLine is what the process of TestAbortInC writes on its standard error before it aborts.
const abortLine = "crashdump test: aborting in C"

func TestMain(m *testing.M) {
	if home := os.Getenv(childHome); home != "" {
		abortInC(home)
	}
	os.Exit(m.Run())
}

// abortInC does what djinn up does at its start (the log and its crash file, NoteRun, ArmCores), then aborts in C.
func abortInC(home string) {
	start := time.Now()
	console, id := ConsoleOffset(filepath.Join(logx.Folder(home), logx.Console))
	if _, err := logx.Start(home); err != nil {
		fmt.Fprintln(os.Stderr, "start the log:", err)
		os.Exit(3)
	}
	NoteRun(home, start, console, id)
	did, err := ArmCores()
	fmt.Fprintln(os.Stderr, "cores:", did, err)
	fmt.Fprintln(os.Stderr, abortLine)
	cabort.Abort()
	os.Exit(4)
}

// TestAbortInC: a process whose standard error is the console log aborts in C, as glibc does on a corrupted heap
// (W1817, tilasm L162). Read, at the next start, writes into the crash file Go's report, the last lines of the
// standard error with the abort's and not an older run's, and the core; KeepCore copies the core into CoresDir when the
// machine's core pattern let the kernel write one.
func TestAbortInC(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.MkdirAll(logx.Folder(home), 0o700); err != nil {
		t.Fatal(err)
	}
	consolePath := filepath.Join(logx.Folder(home), logx.Console)
	console, err := os.OpenFile(consolePath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer console.Close()
	if _, err := console.WriteString("an older run's line\n"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
	child.Env = append(os.Environ(), childHome+"="+home)
	child.Stdout, child.Stderr = console, console
	if err := child.Run(); err == nil {
		t.Fatal("the process that aborts ended without an error")
	}
	status, _ := child.ProcessState.Sys().(syscall.WaitStatus)
	// abort(3) ends on a fault (hlt on amd64) when Go's handler returned before the signal raised again killed it.
	if !status.Signaled() || (status.Signal() != syscall.SIGABRT && status.Signal() != syscall.SIGSEGV) {
		b, _ := os.ReadFile(consolePath)
		t.Fatalf("the process ended with %v, want the abort signal; its output:\n%s", child.ProcessState, b)
	}

	found, ok := Read(home, consolePath)
	if !ok || found.Run.Pid != child.Process.Pid || found.Run.Console <= 0 {
		t.Fatalf("Read = %+v, %v; want pid %d, its output in the console log after the older line", found.Run, ok,
			child.Process.Pid)
	}
	b, err := os.ReadFile(filepath.Join(logx.Folder(home), logx.CrashFile))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, want := range []string{
		"SIGABRT",
		"goroutine ", // Go's trace
		"crashdump.abortInC(",
		fmt.Sprintf("djinn up %d, started ", child.Process.Pid),
		"standard error (logs/console.log)",
		abortLine,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the crash file lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "an older run's line") {
		t.Errorf("the crash file holds an older run's line:\n%s", text)
	}
	if strings.Index(text, "SIGABRT") > strings.Index(text, "stopped without a clean stop") {
		t.Errorf("Go's report does not come first:\n%s", text)
	}

	if !status.CoreDump() {
		t.Logf("no core dumped: the core pattern or the hard limit forbids it on this machine")
		if !strings.Contains(text, "No core: ") {
			t.Errorf("the crash file does not say why there is no core:\n%s", text)
		}
		return
	}
	// The core pattern's program (apport) may write the core after Read looked: KeepCore looks again then, for
	// lateCore. The test looks for lateTest only: a slower collector skips the test instead of holding it a minute.
	core := found.Core
	if core == "" && found.Later {
		if core = lookLate(found.Run, findCore, 200*time.Millisecond, lateTest); core == "" {
			t.Skipf("the collector wrote no core within %v: %s", lateTest, found.NoCore)
		}
	}
	if core == "" {
		pattern, _ := os.ReadFile(corePattern)
		if strings.Contains(string(pattern), "systemd-coredump") {
			t.Skipf("systemd-coredump keeps the core: %s", found.NoCore)
		}
		t.Fatalf("the process dumped a core, none found: %s\n%s", found.NoCore, text)
	}
	found.Core, found.Later = core, false
	keepCore(home, found, 50*time.Millisecond) // a short steady wait: KeepCore waits 2 s
	src, _ := os.Stat(core)
	dst, _ := os.Stat(KeptCore(home, core))
	if src == nil || dst == nil || src.Size() != dst.Size() {
		t.Errorf("the core kept is not a whole copy of %s: %v, %v", core, src, dst)
	}
	t.Logf("core %s (%d MB) kept", core, src.Size()>>20)
}

// lateTest bounds TestAbortInC's look for a core the collector writes after Read: apport writes it in ~200 ms.
const lateTest = 3 * time.Second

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
