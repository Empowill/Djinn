package gate

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	djinnv1 "github.com/empowill/djinn/gen/go/djinn/v1"
	machinev1 "github.com/empowill/djinn/gen/go/machine/v1"
	"github.com/empowill/djinn/internal/machine"
	djinnserver "github.com/empowill/djinn/internal/server"
	"github.com/empowill/djinn/locales"
)

// TestShare: Gates.Share, djinn gate share, makes a hold of a gate alone that runs the caller shared, keeping its
// place; any other call is refused, saying why in the developer's language.
func TestShare(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"declared gate, readers pass", shareRecette},
		{"undeclared gate", shareUndeclared},
		{"refused", shareRefused},
		{"refused in French", shareRefusedFrench},
		{"nearest hold", shareNearestHold},
		{"tasks read outside the lock", shareWorksOutsideLock},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.run(t)
		})
	}
}

// TestServiceShare: the service finds the caller among the real processes, and a refusal is a failed precondition
// whose message is the reason.
func TestServiceShare(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the process tree is read from /proc here; machine.Within is tested on each system")
	}
	for _, c := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"ancestors", serviceShareAncestors},
		{"peer pid", serviceSharePeer},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.run(t)
		})
	}
}

// shareRefusedFrench: a refusal is in the developer's language.
func shareRefusedFrench(t *testing.T) {
	g := New(calm(), peaks{}, nil)
	g.lang = "fr"
	_, _, _, err := g.Share(t.Context(), "", "codegen", 4242)
	var refused *RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("Share = %v", err)
	}
	if want := locales.T("fr", "gate.share_none", map[string]string{"gate": "codegen", "pid": "4242", "name": "codegen"}); refused.Reason != want ||
		want == locales.T(locales.Source, "gate.share_none", map[string]string{"gate": "codegen", "pid": "4242", "name": "codegen"}) {
		t.Errorf("refused because %q, want the French %q", refused.Reason, want)
	}
}

// shareRecette: dolmen's recette (L126, Q788 B) holds the stack alone while it rebuilds it, then its script calls djinn
// gate share. The readers pass at once, even one that came behind another recette that waits to hold the stack alone;
// that recette stays behind until the first is given back and the readers end. The hold is found by the script's
// process, run by the holder's; a process it does not run is refused, saying who holds the gate.
func shareRecette(t *testing.T) {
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

// shareUndeclared: a gate no project declares, codegen, held alone by a command that says not what it runs, then
// shared by djinn gate share (PR #57, Greptile): a light command passes at once, but another that would hold it alone
// waits for the shared hold, saying so, and goes once it is given back, not later for the light one.
func shareUndeclared(t *testing.T) {
	const script = 4242 // The script, which djinn gate run (this test's process) runs.
	g := New(calm(), peaks{}, &tasks{rank: map[string]int{"W1": 0, "W2": 0, "W3": 0}})
	g.tick = 10 * time.Millisecond
	g.within = func(pid, ancestor int) bool { return pid == script && ancestor == os.Getpid() }

	first := await(t, func() <-chan func() {
		c, _ := ask(t, g, Request{Name: "codegen", TaskID: "W1", PID: os.Getpid()})
		return c
	}(), "W1's hold alone")
	if full, _, _, err := g.Share(t.Context(), "W1", "codegen", script); err != nil || full != "codegen" {
		t.Fatalf("Share = %q, %v", full, err)
	}
	alone, aloneWaits := run(t, g, "codegen", "W2", "")
	if why := times(await(t, aloneWaits, "W2 waits")); why != "shared by W1, for Ns" {
		t.Errorf("W2 waits because %q", why)
	}
	light := await(t, func() <-chan func() { c, _ := run(t, g, "codegen", "W3", "make gen"); return c }(), "W3's light command")
	notGranted(t, alone, "W2's hold alone while W1's shared hold runs")

	first()
	await(t, alone, "W2's hold alone once W1's is given back")()
	light()
}

// shareRefused: djinn gate share needs a hold of the gate alone that runs the caller: none held, one held shared
// from the start, or one of another task, are refused, saying why.
func shareRefused(t *testing.T) {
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

// serviceShareAncestors: djinn gate share's call finds the hold among the real ancestors of the calling process, and a
// refusal is a failed precondition whose message is the reason.
func serviceShareAncestors(t *testing.T) {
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

// shareNearestHold (PR #57, Greptile): outside a task, a command holds stack in project A and runs one that holds
// stack in project B; djinn gate share stack, called within the second, shares B's hold, the nearest ancestor's, and
// never A's, whatever order the holds are read in.
func shareNearestHold(t *testing.T) {
	const outer, inner, script = 4100, 4200, 4300 // A's djinn gate run runs B's, which runs the script.
	// The holds sit in a map: read in another order each time.
	for i := range 20 {
		g := New(calm(), peaks{}, nil)
		g.tick = 10 * time.Millisecond
		g.within = func(pid, ancestor int) bool {
			return pid == ancestor || ancestor == outer && (pid == inner || pid == script) || ancestor == inner && pid == script
		}
		g.Declare(func(_, dir string) Declared {
			return Declared{Project: dir, File: ".agents/djinn.yaml", Gates: []*djinnv1.ProjectGate{{Name: "stack"}}}
		})
		a, err := g.Take(t.Context(), Request{Name: "stack", Dir: "a", What: "bash outer.sh", PID: outer}, nil)
		if err != nil {
			t.Fatal(err)
		}
		b, err := g.Take(t.Context(), Request{Name: "stack", Dir: "b", What: "bash inner.sh", PID: inner}, nil)
		if err != nil {
			t.Fatal(err)
		}
		full, _, _, err := g.Share(t.Context(), "", "stack", script)
		if err != nil || full != "stack@b" {
			t.Fatalf("pass %d: Share = %q, %v; want stack@b", i, full, err)
		}
		for _, st := range g.List() {
			if shared := len(st.Sharers) > 0; shared != (st.Name == "stack@b") {
				t.Fatalf("pass %d: %s shared %v", i, st.Name, shared)
			}
		}
		b.Give()
		a.Give()
	}
}

// worksHeld is a task list whose Works asks the gates what the task holds, as the harness asks Held under its own
// lock (lowestWorkTask) and takes that lock in Works: the gates must not call Works with their lock held.
type worksHeld struct {
	*tasks
	g *Gates
}

func (w *worksHeld) Works(id string) bool {
	_ = w.g.Held(id)
	return w.tasks.Works(id)
}

// shareWorksOutsideLock (PR #57, Greptile): Share reads whether the hold's task runs without the gates' lock, or a
// scheduler pass asking what a task holds, its own lock taken, and the share would wait for each other forever.
func shareWorksOutsideLock(t *testing.T) {
	const script = 4242
	f := &tasks{rank: map[string]int{"W1": 0}, works: map[string]bool{"W1": true}}
	w := &worksHeld{tasks: f}
	g := New(calm(), peaks{}, w)
	w.g = g
	g.tick = 10 * time.Millisecond
	g.within = func(pid, ancestor int) bool { return pid == script && ancestor == os.Getpid() }
	dolmenStack(g)
	give := await(t, func() <-chan func() {
		c, _ := ask(t, g, Request{Name: "stack", TaskID: "W1", What: "bash recette.sh", PID: os.Getpid()})
		return c
	}(), "W1's recette")

	done := make(chan error, 1)
	go func() {
		_, _, _, err := g.Share(t.Context(), "W1", "stack", script)
		done <- err
	}()
	if err := await(t, done, "end of the share: it waits for its own lock"); err != nil {
		t.Fatal(err)
	}
	give() // Not deferred: a share that never ends keeps the lock, and give would wait for it too.
}

// serviceSharePeer (PR #57, Greptile): the service takes the caller for the process at the other end of the
// socket, not the pid the request claims: a process the hold does not run cannot share it by naming one it does, and
// the one it runs can, whatever pid it claims.
func serviceSharePeer(t *testing.T) {
	g := New(calm(), peaks{}, nil)
	g.tick = 10 * time.Millisecond
	s := &service{g: g}
	hold, err := g.Take(t.Context(), Request{Name: "codegen", PID: os.Getpid()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Give()
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })

	// The parent, which the hold does not run, names the child.
	parent := djinnserver.WithPeerPID(t.Context(), os.Getppid())
	_, err = s.Share(parent, connect.NewRequest(&machinev1.GateServiceShareRequest{Name: "codegen", Pid: int32(child.Process.Pid)}))
	if cerr := new(connect.Error); !errors.As(err, &cerr) || cerr.Code() != connect.CodeFailedPrecondition ||
		!strings.Contains(cerr.Message(), fmt.Sprintf("does not run this process (%d)", os.Getppid())) {
		t.Fatalf("the parent's call naming the child: %v", err)
	}
	if st := g.List(); len(st) != 1 || len(st[0].Sharers) != 0 {
		t.Fatalf("shared by a process it does not run: %+v", st)
	}

	// The child names the parent: its own process is the one looked at.
	res, err := s.Share(djinnserver.WithPeerPID(t.Context(), child.Process.Pid),
		connect.NewRequest(&machinev1.GateServiceShareRequest{Name: "codegen", Pid: int32(os.Getppid())}))
	if err != nil || res.Msg.GetName() != "codegen" {
		t.Fatalf("the child's call: %v, %v", res, err)
	}
}
