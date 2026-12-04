package gate

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	machinev1 "github.com/empowill/djinn/gen/go/machine/v1"
	"github.com/empowill/djinn/internal/machine"
)

// TestShare: dolmen's recette (L126, Q788 B) holds the stack alone while it rebuilds it, then its script calls djinn
// gate share. The readers pass at once, even one that came behind another recette that waits to hold the stack alone;
// that recette stays behind until the first is given back and the readers end. The hold is found by the script's
// process, run by the holder's; a process it does not run is refused, saying who holds the gate.
func TestShare(t *testing.T) {
	t.Parallel()
	const script = 4242 // The recette's script, which djinn gate run (this test's process) runs.
	f := &tasks{rank: map[string]int{"W1": 0, "W2": 0, "W3": 0, "W4": 0}}
	g := New(calm(), peaks{}, f)
	g.tick = 10 * time.Millisecond
	g.within = func(pid, ancestor int) bool { return pid == script && ancestor == os.Getpid() }
	dolmenStack(g)
	began := time.Now()

	recette := await(t, func() <-chan func() {
		c, _ := ask(t, g, Request{Name: "stack", TaskID: "W1", What: "bash recette.sh", PID: os.Getpid()})
		return c
	}(), "W1's recette")
	other, otherWaits := run(t, g, "stack", "W2", "bash recette.sh")
	await(t, otherWaits, "W2's recette waits")
	reader, readerWaits := ask(t, g, Request{Name: "stack", TaskID: "W3", What: "task recette-pass", Beside: true})
	if why := times(await(t, readerWaits, "W3 waits")); !strings.Contains(why, "held by W1: bash recette.sh") {
		t.Errorf("W3 waits because %q", why)
	}
	notGranted(t, reader, "W3's reader while W1 holds the stack alone")

	// A process the hold does not run is refused, saying who holds the gate.
	_, _, _, err := g.Share(t.Context(), "", "stack", 999)
	var refused *RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("a process the hold does not run: %v", err)
	}
	want := "gate stack@dolmen: held alone by W1: bash recette.sh, which does not run this process (999) nor one of " +
		"its ancestors: run djinn gate share from within the command that djinn gate run stack -- <command> runs"
	if refused.Reason != want {
		t.Errorf("refused because\n%q, want\n%q", refused.Reason, want)
	}

	full, who, already, err := g.Share(t.Context(), "", "STACK", script)
	if err != nil || full != "stack@dolmen" || who != "W1: bash recette.sh" || already {
		t.Fatalf("Share = %q, %q, %v, %v", full, who, already, err)
	}
	giveReader := await(t, reader, "W3's reader once the stack is shared")
	giveLate := await(t, func() <-chan func() {
		c, _ := ask(t, g, Request{Name: "stack", TaskID: "W4", What: "task recette-pass", Beside: true})
		return c
	}(), "W4's reader, come after the share")
	notGranted(t, other, "W2's recette while W1's shared hold runs")
	if _, _, already, err := g.Share(t.Context(), "W1", "stack", script); err != nil || !already {
		t.Errorf("Share again = %v, %v", already, err)
	}

	// Given back, W1's hold no longer keeps the readers ahead; W2 waits for them, then goes.
	recette()
	notGranted(t, other, "W2's recette while the readers share the stack")
	giveReader()
	giveLate()
	await(t, other, "W2's recette once the readers end")()

	var modes []string
	for _, iv := range g.Intervals(began, true) {
		if iv.GetTaskId() == "W1" {
			modes = append(modes, iv.GetMode().String())
		}
	}
	if strings.Join(modes, " ") != "GATE_MODE_EXCLUSIVE GATE_MODE_SHARED" {
		t.Errorf("W1's intervals: %v", modes)
	}
	noted := strings.Join(f.noted(), "\n")
	if !strings.Contains(noted, "W1 gate stack@dolmen: shared, keeping its place") {
		t.Errorf("W1's events: %s", noted)
	}
}

// TestShareRefused: djinn gate share needs a hold of the gate alone that runs the caller: none held, one held shared
// from the start, or one of another task, are refused, saying why.
func TestShareRefused(t *testing.T) {
	t.Parallel()
	g := New(calm(), peaks{}, &tasks{rank: map[string]int{"W1": 0}})
	g.tick = 10 * time.Millisecond
	g.within = func(pid, ancestor int) bool { return pid == 4242 && ancestor == os.Getpid() }
	dolmenStack(g)

	reason := func(taskID, name string) string {
		t.Helper()
		_, _, _, err := g.Share(t.Context(), taskID, name, 4242)
		var refused *RefusedError
		if !errors.As(err, &refused) {
			t.Fatalf("Share(%s, %s) = %v", taskID, name, err)
		}
		return refused.Reason
	}
	if got := reason("", "stack"); !strings.HasPrefix(got, "gate stack: no hold of it alone runs this process (4242)") {
		t.Errorf("not held: %q", got)
	}

	give := await(t, func() <-chan func() {
		c, _ := ask(t, g, Request{Name: "stack", TaskID: "W1", What: "task recette", PID: os.Getpid(), Beside: true})
		return c
	}(), "W1's recette, beside")
	if got := reason("", "stack"); got != "gate stack@dolmen: W1: task recette holds it shared already, not alone: there is nothing to share" {
		t.Errorf("held shared: %q", got)
	}
	give()

	give = await(t, func() <-chan func() {
		c, _ := ask(t, g, Request{Name: "stack", TaskID: "W1", What: "bash recette.sh", PID: os.Getpid()})
		return c
	}(), "W1's recette, alone")
	if got := reason("W2", "stack"); !strings.HasPrefix(got, "gate stack: no hold of it alone runs this process") {
		t.Errorf("another task's hold: %q", got)
	}
	give()
}

// TestShareService: djinn gate share's call finds the hold among the real ancestors of the calling process, and a
// refusal is a failed precondition whose message is the reason.
func TestShareService(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the process tree is read from /proc here; machine.Within is tested on each system")
	}
	g := New(calm(), peaks{}, nil)
	g.tick = 10 * time.Millisecond
	client := server(t, g)
	// It says not what it runs: it holds the gate alone.
	hold, err := g.Take(t.Context(), Request{Name: "codegen", PID: os.Getpid()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Give()

	// The script's child: this process runs it, as djinn gate run runs the script that calls djinn gate share.
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	if !machine.Within(child.Process.Pid, os.Getpid()) {
		t.Fatal("this process does not run its child")
	}

	_, err = client.Share(t.Context(), connect.NewRequest(&machinev1.GateServiceShareRequest{Name: "codegen", Pid: int32(os.Getppid())}))
	if cerr := new(connect.Error); !errors.As(err, &cerr) || cerr.Code() != connect.CodeFailedPrecondition ||
		!strings.Contains(cerr.Message(), "held alone by a holder outside any task, which does not run this process") {
		t.Errorf("the parent's call: %v", err)
	}
	res, err := client.Share(t.Context(), connect.NewRequest(&machinev1.GateServiceShareRequest{Name: "codegen", Pid: int32(child.Process.Pid)}))
	if err != nil || res.Msg.GetName() != "codegen" || res.Msg.GetAlready() {
		t.Fatalf("the child's call: %v, %v", res, err)
	}
	if st := g.List(); len(st) != 1 || len(st[0].Sharers) != 1 || st[0].Holder != "a holder outside any task" {
		t.Errorf("gates: %+v", st)
	}
}
