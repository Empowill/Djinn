package harness

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	djinnv1 "github.com/empowill/djinn/gen/go/djinn/v1"
	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/machine"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/store"
	"github.com/empowill/djinn/internal/testx"
)

// spawnReq spawns a fake task with req's own fields, the wish and the provider set.
func (e *env) spawnReq(t *testing.T, wishID, title, prompt string, req *planv1.TaskServiceSpawnRequest) (*planv1.Task, error) {
	t.Helper()
	if req == nil {
		req = &planv1.TaskServiceSpawnRequest{}
	}
	if req.Provider == 0 {
		req.Provider = planv1.Provider_PROVIDER_FAKE
	}
	req.WishId, req.Title, req.Prompt = wishID, title, prompt
	res, err := e.tasks.Spawn(t.Context(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetTask(), nil
}

func (e *env) mustSpawn(t *testing.T, wishID, title, prompt string, req *planv1.TaskServiceSpawnRequest) *planv1.Task {
	t.Helper()
	task, err := e.spawnReq(t, wishID, title, prompt, req)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// release sends a message to the task's fake worker, which waits for one (its wait step): it goes on at once.
func (e *env) release(t *testing.T, id string) {
	t.Helper()
	e.until(t, id, isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, err := e.tasks.Send(t.Context(), connect.NewRequest(&planv1.TaskServiceSendRequest{TaskId: id, Text: "go on"}))
		if err == nil {
			return
		}
		// Running, its worker may not be there yet; ended, it never will be: its script has no wait.
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || time.Now().After(deadline) || e.get(t, id).GetEndTime() != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// ended waits until the task has ended, and returns it.
func (e *env) ended(t *testing.T, id string) *planv1.Task {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	e.watch(ctx, t, id, 0)
	task := e.get(t, id)
	if task.GetEndTime() == nil {
		t.Fatalf("task %s did not end: %v", task.GetCode(), task)
	}
	return task
}

// nativeFolder is a folder outside Git with an agent configuration: its workers edit without asking.
func nativeFolder(t *testing.T) string {
	dir := folder(t)
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# Rules\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// limit is a capacity a test changes as it goes.
type limit struct {
	mu       sync.Mutex
	slots    int
	pressure string
}

func (l *limit) capacity() (int, string, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.slots, "set by the test", l.pressure
}

func (l *limit) set(slots int, pressure string) {
	l.mu.Lock()
	l.slots, l.pressure = slots, pressure
	l.mu.Unlock()
}

// TestDependsOn: a task waits for its dependencies, says so, and starts once they are done; a task whose
// dependency failed fails too, and so do its own dependents. Not marked portable: the scheduler's smoke on Windows
// (CONTRIBUTING.md).
func TestDependsOn(t *testing.T) {
	t.Parallel()
	e := up(t, t.TempDir(), WithTick(time.Hour)) // Only a task that ends wakes the scheduler.
	wishID, _ := e.wish(t, nativeFolder(t))

	first := e.mustSpawn(t, wishID, "First", "wait\ntext one", nil)
	second := e.mustSpawn(t, wishID, "Second", "text two", &planv1.TaskServiceSpawnRequest{DependsOn: []string{"w1"}})
	if second.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING || second.GetWaitReason() != "waits for W1 (running)" ||
		!slices.Equal(second.GetDependsOn(), []string{first.GetId()}) || second.GetStartTime() != nil {
		t.Fatalf("second = %v", second)
	}
	e.release(t, first.GetId())
	// Watching a planned task follows it from its plan to its end.
	events := e.watch(t.Context(), t, second.GetId(), 0)
	checkSeqs(t, events, 1)
	texts := eventTexts(events)
	if len(texts) < 4 || texts[1] != "waiting: waits for W1 (running)" || !strings.HasPrefix(texts[2], "started fake") ||
		texts[len(texts)-1] != "done" {
		t.Errorf("events of the second task: %q", texts)
	}
	// Its start says how long it waited, and for what (W371): the page shows the waiting line as past.
	if len(texts) > 2 && !regexp.MustCompile(`, after waiting \d+ s: waits for W1 \(running\)$`).MatchString(texts[2]) {
		t.Errorf("start of the second task: %q; want the wait it ended", texts[2])
	}
	first, second = e.get(t, first.GetId()), e.get(t, second.GetId())
	if second.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE || second.GetWaitReason() != "" ||
		second.GetStartTime().AsTime().Before(first.GetEndTime().AsTime()) {
		t.Errorf("second started at %v, the first ended at %v: %v", second.GetStartTime().AsTime(), first.GetEndTime().AsTime(), second)
	}

	// A dependency that fails holds its dependents waiting instead of failing them.
	failing := e.mustSpawn(t, wishID, "Failing", "wait\nfail boom", nil)
	child := e.mustSpawn(t, wishID, "Child", "text never", &planv1.TaskServiceSpawnRequest{DependsOn: []string{failing.GetCode()}})
	grandchild := e.mustSpawn(t, wishID, "Grandchild", "text never", &planv1.TaskServiceSpawnRequest{DependsOn: []string{child.GetId()}})
	e.release(t, failing.GetId())
	if got := e.ended(t, failing.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_FAILED {
		t.Fatalf("failing = %v", got)
	}
	// The end lets the watchers go before it wakes the scheduler: the child says why it waits now in the next pass.
	held := "waiting: waits while its dependency " + failing.GetCode() + " is failed"
	if got := e.follow(t, child.GetId())(held, func(ev *planv1.TaskEvent) bool {
		return ev.GetKind() == planv1.TaskEventKind_TASK_EVENT_KIND_STATUS && ev.GetText() == held
	}); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING ||
		got.GetWaitReason() != "waits while its dependency "+failing.GetCode()+" is failed" || got.GetStartTime() != nil {
		t.Errorf("child = %v", got)
	}
	if got := e.get(t, grandchild.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING ||
		got.GetWaitReason() != "waits for "+child.GetCode()+" (pending)" || got.GetStartTime() != nil {
		t.Errorf("grandchild = %v", got)
	}

	// Spawning on a failed dependency is planned (it waits).
	late := e.mustSpawn(t, wishID, "Late", "x", &planv1.TaskServiceSpawnRequest{DependsOn: []string{failing.GetCode()}})
	if late.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING || late.GetWaitReason() != "waits while its dependency "+failing.GetCode()+" is failed" {
		t.Errorf("late = %v", late)
	}

	// A dependency that already stopped, or that is not a task of the wish, refuses the spawn.
	st := e.mustSpawn(t, wishID, "ToStop", "wait\ntext", nil)
	if _, err := e.tasks.Stop(t.Context(), connect.NewRequest(&planv1.TaskServiceStopRequest{TaskId: st.GetId()})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.spawnReq(t, wishID, "AfterStop", "x", &planv1.TaskServiceSpawnRequest{DependsOn: []string{st.GetCode()}}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("on a stopped dependency: %v", err)
	}
	for _, dep := range []string{"W99", store.NewID()} {
		if _, err := e.spawnReq(t, wishID, "Lost", "x", &planv1.TaskServiceSpawnRequest{DependsOn: []string{dep}}); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("on dependency %s: %v", dep, err)
		}
	}
}

// TestGateHeldOutside: a gate held outside the running workers (a person's terminal, a lead, a script) takes a slot:
// on a full machine a new worker waits, saying so, and starts once the gate is given back, woken with no tick. A
// running worker holds its own gates in its slot (Works). Djinn serves the gates: one slot of the three is kept for
// the merges and pushes (Q26).
func TestGateHeldOutside(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	l := &limit{slots: 3}
	e := up(t, t.TempDir(), WithCapacity(l.capacity), WithTick(time.Hour))
	var outside atomic.Int32
	e.h.GatesOutside(func() (int, int) { return int(outside.Load()), 0 })
	wishID, _ := e.wish(t, nativeFolder(t))
	busy := e.mustSpawn(t, wishID, "Busy", "sleep 1h", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s1"}})
	if !e.h.Works(busy.GetId()) {
		t.Errorf("the running worker of %s does not work", busy.GetCode())
	}

	outside.Store(1)
	next := e.mustSpawn(t, wishID, "Next", "text one", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s2"}})
	if next.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING || next.GetWaitReason() != "1 worker runs and 1 gate is held "+
		"outside the workers, 1 slot is kept for merges and pushes, the most this machine holds (set by the test)" {
		t.Fatalf("spawned beside a gate held outside: %v", next)
	}
	if e.h.Works(next.GetId()) {
		t.Errorf("the planned %s works", next.GetCode())
	}
	outside.Store(0)
	e.h.Wake()
	if got := e.ended(t, next.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		t.Errorf("once the gate is given back: %v", got)
	}
}

// TestSlotKeptForMerges: on a machine of several slots full of workers, one slot stays free for the gates of merges and
// pushes (Q26): a new worker never takes it, a merge's gate held outside the workers takes it and the machine holds no
// more than its slots, and once it is given back the slot is kept again. On a machine of one slot, nothing is kept: a
// worker takes it.
func TestSlotKeptForMerges(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	l := &limit{slots: 3}
	e := up(t, t.TempDir(), WithCapacity(l.capacity), WithTick(time.Hour))
	var outside, merges atomic.Int32
	e.h.GatesOutside(func() (int, int) { return int(outside.Load()), int(merges.Load()) })
	wishID, _ := e.wish(t, nativeFolder(t))
	first := e.mustSpawn(t, wishID, "First", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s1"}})
	second := e.mustSpawn(t, wishID, "Second", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s2"}})
	third := e.mustSpawn(t, wishID, "Third", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s3"}})
	for _, task := range []*planv1.Task{first, second} {
		if task.GetStatus() != planv1.TaskStatus_TASK_STATUS_RUNNING {
			t.Fatalf("%s does not run: %v", task.GetCode(), task)
		}
	}
	const kept = "2 workers run, 1 slot is kept for merges and pushes, the most this machine holds (set by the test)"
	if third.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING || third.GetWaitReason() != kept {
		t.Fatalf("the third took the kept slot: %v", third)
	}

	// A merge's gate held outside the workers takes the kept slot: the third still waits, for that gate.
	outside.Store(1)
	merges.Store(1)
	e.h.Wake()
	held := "2 workers run and 1 gate is held outside the workers, the most this machine holds (set by the test)"
	e.until(t, third.GetId(), func(t *planv1.Task) bool { return t.GetWaitReason() == held })
	outside.Store(0)
	merges.Store(0)
	e.h.Wake()
	e.until(t, third.GetId(), func(t *planv1.Task) bool { return t.GetWaitReason() == kept })

	for _, task := range []*planv1.Task{first, second, third} {
		e.release(t, task.GetId())
	}
	for _, task := range []*planv1.Task{first, second, third} {
		if got := e.ended(t, task.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
			t.Errorf("once a worker ended: %v", got)
		}
	}

	// One slot alone: nothing is kept, a worker takes it.
	l.set(1, "")
	alone := e.mustSpawn(t, wishID, "Alone", "text one", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s4"}})
	if got := e.ended(t, alone.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		t.Errorf("on one slot: %v", got)
	}
}

// TestSlots: never more workers than the slots, the next planned task starts as soon as one frees, and a planned
// task waits while the machine is under pressure.
func TestSlots(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	l := &limit{slots: 2}
	e := up(t, t.TempDir(), WithCapacity(l.capacity), WithTick(time.Hour))
	wishID, _ := e.wish(t, nativeFolder(t))

	var tasks []*planv1.Task
	for i := range 4 {
		tasks = append(tasks, e.mustSpawn(t, wishID, "Busy", "wait", &planv1.TaskServiceSpawnRequest{
			WriteScopes: []string{fmt.Sprintf("s%d", i)},
		}))
		if want := i < 2; (tasks[i].GetStatus() == planv1.TaskStatus_TASK_STATUS_RUNNING) != want {
			t.Fatalf("task %d: %v", i+1, tasks[i])
		}
	}
	if why := tasks[2].GetWaitReason(); why != "2 workers run, the most this machine holds (set by the test)" {
		t.Errorf("third waits because %q", why)
	}
	type span struct{ start, end time.Time }
	var spans []span
	// Each ends once told to: the first frees a slot for the third, the second for the fourth.
	for _, task := range tasks {
		e.release(t, task.GetId())
		got := e.ended(t, task.GetId())
		if got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
			t.Fatalf("%s: %v", got.GetCode(), got)
		}
		spans = append(spans, span{got.GetStartTime().AsTime(), got.GetEndTime().AsTime()})
	}
	for _, s := range spans {
		running := 0
		for _, o := range spans {
			if !o.start.After(s.start) && o.end.After(s.start) {
				running++
			}
		}
		if running > 2 {
			t.Errorf("%d workers ran at %v", running, s.start)
		}
	}
	// The scheduler wakes when a worker ends: the third starts with no tick, right after a slot frees.
	freed := spans[0].end
	if spans[1].end.Before(freed) {
		freed = spans[1].end
	}
	if gap := spans[2].start.Sub(freed); gap > 2*time.Second {
		t.Errorf("the third started %v after a slot freed", gap)
	}

	// Under pressure nothing starts, and the task says why; once the pressure falls, it starts.
	l.set(2, "simulated")
	waiting := e.mustSpawn(t, wishID, "Heavy", "text ok", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s5"}})
	if waiting.GetWaitReason() != "the machine is under pressure: simulated" {
		t.Fatalf("under pressure: %v", waiting)
	}
	e.h.Wake()
	time.Sleep(25 * time.Millisecond)
	if got := e.get(t, waiting.GetId()); got.GetStartTime() != nil {
		t.Fatalf("started under pressure: %v", got)
	}
	l.set(2, "")
	e.h.Wake()
	if got := e.ended(t, waiting.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		t.Errorf("after the pressure: %v", got)
	}
}

// TestMemoryHoldsWorker: on a tight machine the next worker waits, a slot free, with a reason naming the typical
// peak of a worker and the memory free; once the memory frees, it starts, the first one still running. The fake
// worker runs in Djinn's process, never measured: its typical peak is the policy's default.
func TestMemoryHoldsWorker(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	var mu sync.Mutex
	free := uint64(2 * machine.GiB)
	available := func() uint64 {
		mu.Lock()
		defer mu.Unlock()
		return free
	}
	e := up(t, t.TempDir(), WithCapacity((&limit{slots: 4}).capacity), WithMemory(available, machine.DefaultPolicy()),
		WithTick(10*time.Millisecond))
	wishID, _ := e.wish(t, nativeFolder(t))

	first := e.mustSpawn(t, wishID, "First", "sleep 30s", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s1"}})
	if first.GetStatus() != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Fatalf("first: %v", first)
	}
	// The first may still take its 1 GiB: 1 GiB is left, not the 1 GiB and 512 MiB a second needs.
	second := e.mustSpawn(t, wishID, "Second", "text ok", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s2"}})
	want := "a fake worker peaks at 1.0 GiB (none measured yet), 2.0 GiB free, 1.0 GiB of it for the workers running, " +
		"512 MiB kept"
	if second.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING || second.GetWaitReason() != want {
		t.Fatalf("second: %v, want it waiting because %q", second, want)
	}
	time.Sleep(30 * time.Millisecond)
	if got := e.get(t, second.GetId()); got.GetStartTime() != nil {
		t.Fatalf("started on a tight machine: %v", got)
	}
	mu.Lock()
	free = 3 * machine.GiB
	mu.Unlock()
	if got := e.ended(t, second.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		t.Errorf("once the memory freed: %v", got)
	}
	if got := e.get(t, first.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Errorf("the first should still run: %v", got)
	}
}

// TestPlannedSurvivesRestart: a task planned for later waits across a restart of djinn up, then starts.
func TestPlannedSurvivesRestart(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	home := t.TempDir()
	l := &limit{slots: 1, pressure: "simulated"}
	e := up(t, home, WithCapacity(l.capacity), WithTick(10*time.Millisecond))
	wishID, _ := e.wish(t, gitRepo(t))
	later := e.mustSpawn(t, wishID, "Later", "text later", &planv1.TaskServiceSpawnRequest{Later: true})
	if later.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING || !later.GetScheduled() {
		t.Fatalf("planned = %v", later)
	}
	e.down()
	l.set(1, "")
	e = up(t, home, WithCapacity(l.capacity), WithTick(10*time.Millisecond))
	if got := e.ended(t, later.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE || got.GetWorktree() == "" {
		t.Errorf("after the restart: %v", got)
	}
}

// TestStopPlanned: a planned task stops at once, and its dependents fail.
func TestStopPlanned(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	l := &limit{slots: 0}
	e := up(t, t.TempDir(), WithCapacity(l.capacity), WithTick(time.Hour))
	wishID, _ := e.wish(t, nativeFolder(t))
	first := e.mustSpawn(t, wishID, "First", "text one", nil)
	second := e.mustSpawn(t, wishID, "Second", "text two", &planv1.TaskServiceSpawnRequest{DependsOn: []string{"W1"}})
	res, err := e.tasks.Stop(t.Context(), connect.NewRequest(&planv1.TaskServiceStopRequest{TaskId: first.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Msg.GetTask(); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_STOPPED || got.GetStartTime() != nil {
		t.Errorf("stopped = %v", got)
	}
	if got := e.ended(t, second.GetId()); got.GetError() != "its dependency W1 ended stopped" {
		t.Errorf("dependent = %v", got)
	}
}

// TestWriteScopes: outside Git, tasks whose write scopes overlap never run together; in Git they do.
func TestWriteScopes(t *testing.T) {
	t.Parallel()
	e := up(t, t.TempDir(), WithTick(time.Hour))
	wishID, _ := e.wish(t, nativeFolder(t))

	src := e.mustSpawn(t, wishID, "Src", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"src/"}})
	app := e.mustSpawn(t, wishID, "App", "text app", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"./src/app"}})
	docs := e.mustSpawn(t, wishID, "Docs", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"docs"}})
	if src.GetStatus() != planv1.TaskStatus_TASK_STATUS_RUNNING || docs.GetStatus() != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Fatalf("separate scopes: %v, %v", src, docs)
	}
	if app.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING || app.GetWaitReason() != "W1 writes src, which overlaps src/app" {
		t.Fatalf("overlapping scope: %v", app)
	}
	whole := e.mustSpawn(t, wishID, "Whole", "text all", nil)
	if whole.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING {
		t.Fatalf("the whole folder ran beside a scope: %v", whole)
	}
	e.release(t, src.GetId())
	srcDone := e.ended(t, src.GetId())
	appDone := e.ended(t, app.GetId())
	e.release(t, docs.GetId())
	docsDone := e.ended(t, docs.GetId())
	wholeDone := e.ended(t, whole.GetId())
	if appDone.GetStartTime().AsTime().Before(srcDone.GetEndTime().AsTime()) {
		t.Errorf("W2 started before W1 ended")
	}
	for _, other := range []*planv1.Task{srcDone, appDone, docsDone} {
		if wholeDone.GetStartTime().AsTime().Before(other.GetEndTime().AsTime()) && other.GetEndTime().AsTime().After(wholeDone.GetStartTime().AsTime()) &&
			!other.GetStartTime().AsTime().After(wholeDone.GetStartTime().AsTime()) {
			t.Errorf("the whole folder ran beside %s", other.GetCode())
		}
	}

	// In Git each task has its worktree: overlapping scopes run together.
	wishID, _ = e.wish(t, gitRepo(t))
	a := e.mustSpawn(t, wishID, "A", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"app"}})
	b := e.mustSpawn(t, wishID, "B", "text b", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"app"}})
	if a.GetStatus() != planv1.TaskStatus_TASK_STATUS_RUNNING || b.GetStatus() != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Errorf("in Git: %v, %v", a, b)
	}
	e.release(t, a.GetId())
	e.ended(t, a.GetId())

	if _, err := e.spawnReq(t, wishID, "Out", "x", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"../other"}}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a scope out of the folder: %v", err)
	}
}

func TestScopes(t *testing.T) {
	t.Parallel()
	got, err := cleanScopes([]string{"src/", "./docs/../docs", "src", "b"})
	if err != nil || !slices.Equal(got, []string{"b", "docs", "src"}) {
		t.Errorf("cleanScopes = %v, %v", got, err)
	}
	if got, err := cleanScopes([]string{"src", "."}); err != nil || got != nil {
		t.Errorf("with the whole folder: %v, %v", got, err)
	}
	for _, bad := range []string{"/etc", "..", "a/../../b"} {
		if _, err := cleanScopes([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// TestRank: when a slot frees, the first wish of the rank is served first, whatever was planned first; the
// tasks of a paused wish wait until it is active again.
func TestRank(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	e := up(t, t.TempDir(), WithCapacity((&limit{slots: 1}).capacity), WithTick(15*time.Millisecond))
	older, _ := e.wish(t, nativeFolder(t))
	busy := e.mustSpawn(t, older, "Busy", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s1"}})
	olderNext := e.mustSpawn(t, older, "Older", "text older", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s2"}})
	w, err := e.wishes.Make(t.Context(), connect.NewRequest(&planv1.WishServiceMakeRequest{Title: "Newer", ProjectIds: []string{busy.GetProjectId()}}))
	if err != nil {
		t.Fatal(err)
	}
	newer := w.Msg.GetWish().GetId()
	if _, err := e.wishes.Move(t.Context(), connect.NewRequest(&planv1.WishServiceMoveRequest{WishId: newer, To: 1})); err != nil {
		t.Fatal(err)
	}
	newerNext := e.mustSpawn(t, newer, "Newer", "text newer", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s3"}})
	e.release(t, busy.GetId())
	a, b := e.ended(t, olderNext.GetId()), e.ended(t, newerNext.GetId())
	if !b.GetStartTime().AsTime().Before(a.GetStartTime().AsTime()) {
		t.Errorf("the newer wish, ranked first, started at %v, after the older one at %v", b.GetStartTime().AsTime(), a.GetStartTime().AsTime())
	}

	// A paused wish keeps its planned tasks waiting, and says why.
	if _, err := e.wishes.Pause(t.Context(), connect.NewRequest(&planv1.WishServicePauseRequest{WishId: newer})); err != nil {
		t.Fatal(err)
	}
	paused := e.mustSpawn(t, newer, "Paused", "text later", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s4"}})
	if paused.GetWaitReason() != "its wish is paused" {
		t.Fatalf("on a paused wish: %v", paused)
	}
	time.Sleep(40 * time.Millisecond)
	if got := e.get(t, paused.GetId()); got.GetStartTime() != nil {
		t.Fatalf("started on a paused wish: %v", got)
	}
	if _, err := e.wishes.Activate(t.Context(), connect.NewRequest(&planv1.WishServiceActivateRequest{WishId: newer})); err != nil {
		t.Fatal(err)
	}
	if got := e.ended(t, paused.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		t.Errorf("once active again: %v", got)
	}
}

// TestNote: an event from outside the worker reaches the task's events, whether its worker runs or not.
func TestNote(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	e := up(t, t.TempDir())
	wishID, _ := e.wish(t, nativeFolder(t))
	task := e.mustSpawn(t, wishID, "Gated", "wait", nil)
	e.until(t, task.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	e.h.Note(task.GetId(), Event{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_GATE, Text: "gate codegen: taken"})
	e.release(t, task.GetId())
	e.ended(t, task.GetId())
	e.h.Note(task.GetId(), Event{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_GATE, Text: "gate codegen: given back"})
	events := e.watch(t.Context(), t, task.GetId(), 0)
	checkSeqs(t, events, 1)
	texts := eventTexts(events)
	if !slices.Contains(texts, "gate codegen: taken") || texts[len(texts)-1] != "gate codegen: given back" {
		t.Errorf("events: %q", texts)
	}
}

// TestScopeForWorkerMemoryGuard: scopeFor applies the memory guardrail ceiling dynamically based on provider peaks,
// falling back to no ceiling when there are no measurements, and respecting MemoryController.
func TestScopeForWorkerMemoryGuard(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	// 1. Without scopes, returns nil
	h := &Harness{}
	if h.scopeFor(&planv1.Task{Code: "W1"}) != nil {
		t.Error("want nil without scopes")
	}

	// 2. Scopes without memory controller and no base memory returns uncapped scope
	sNoMem := &machine.Scopes{MemoryController: false}
	hNoMem := &Harness{scopes: sNoMem}
	hNoMem.SetPolicy(machine.Policy{WorkerMemoryGuard: 2.0})
	scFunc := hNoMem.scopeFor(&planv1.Task{Code: "W1"})
	if scFunc == nil {
		t.Fatal("want non-nil scope func")
	}
	sc := scFunc()
	if slices.Contains(sc.Prefix, "-p") {
		t.Errorf("expected uncapped scope when MemoryController is false, got prefix %v", sc.Prefix)
	}

	// 3. With store and MemoryController: true
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), store.File), plan.Entities()...)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	s := &machine.Scopes{MemoryController: true}
	hStore := &Harness{scopes: s, store: db, ctx: t.Context()}
	hStore.SetPolicy(machine.Policy{WorkerMemoryGuard: 2.5, WorkerMargin: 256 << 20})

	taskReq := &planv1.Task{
		Id:       store.NewID(),
		Code:     "W10",
		Provider: planv1.Provider_PROVIDER_CLAUDE,
	}

	// 3a. No measured tasks yet: ceiling is 0 ("sans mesure, pas de plafond")
	sc0 := hStore.scopeFor(taskReq)()
	for i, arg := range sc0.Prefix {
		if strings.HasPrefix(arg, "MemoryMax=") {
			t.Errorf("expected no MemoryMax without measurements, got %q", sc0.Prefix[i])
		}
	}

	// 3b. Add finished tasks with peaks for CLAUDE
	err = db.Tx(t.Context(), func(tx *store.Tx) error {
		for i := 0; i < 5; i++ {
			tDone := &planv1.Task{
				Id:        store.NewID(),
				Code:      fmt.Sprintf("W%d", i+1),
				Provider:  planv1.Provider_PROVIDER_CLAUDE,
				Status:    planv1.TaskStatus_TASK_STATUS_DONE,
				EndTime:   timestamppb.Now(),
				Resources: &planv1.Resources{PeakMemoryBytes: 100 << 20}, // 100 MiB
			}
			if err := tx.Journal("test", "put", tDone); err != nil {
				return err
			}
			if err := tx.Put(tDone); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Median peak is 100 MiB.
	// Factor 2.5 * 100 MiB = 250 MiB (262,144,000 bytes).
	// Forecast is peak + WorkerMargin = 100 MiB + 256 MiB = 356 MiB (373,293,056 bytes).
	// Guard ceiling = max(250 MiB, 356 MiB) = 356 MiB.
	sc1 := hStore.scopeFor(taskReq)()
	wantCeiling := strconv.FormatUint(356<<20, 10)
	var foundMemMax string
	for _, arg := range sc1.Prefix {
		if val, ok := strings.CutPrefix(arg, "MemoryMax="); ok {
			foundMemMax = val
		}
	}
	if foundMemMax != wantCeiling {
		t.Errorf("MemoryMax = %q, want %q", foundMemMax, wantCeiling)
	}

	// 3c. Also test with Policy.WorkerMemory hard ceiling (e.g. 300 MiB < 356 MiB)
	hStore.SetPolicy(machine.Policy{WorkerMemory: 300 << 20, WorkerMemoryGuard: 2.5, WorkerMargin: 256 << 20})
	sc2 := hStore.scopeFor(taskReq)()
	wantHard := strconv.FormatUint(300<<20, 10)
	foundMemMax = ""
	for _, arg := range sc2.Prefix {
		if val, ok := strings.CutPrefix(arg, "MemoryMax="); ok {
			foundMemMax = val
		}
	}
	if foundMemMax != wantHard {
		t.Errorf("MemoryMax with hard ceiling = %q, want %q", foundMemMax, wantHard)
	}
}

func TestSetPolicyDoesNotKillRunningWorkers(t *testing.T) {
	t.Parallel()
	e := up(t, t.TempDir(), WithTick(time.Hour))
	wishID, _ := e.wish(t, nativeFolder(t))

	// Start worker under MAX policy.
	e.h.SetPolicy(machine.NotchPolicy(djinnv1.LoadNotch_LOAD_NOTCH_MAX))
	task := e.mustSpawn(t, wishID, "BusyWorker", "wait\ntext done", nil)
	e.until(t, task.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))

	// Switch policy to MINIMAL while worker is actively running.
	minPolicy := machine.NotchPolicy(djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL)
	e.h.SetPolicy(minPolicy)

	// Verify running worker is not killed and remains running.
	curr := e.get(t, task.GetId())
	if curr.GetStatus() != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Fatalf("worker was prematurely terminated by SetPolicy: status=%v", curr.GetStatus())
	}

	// Release worker and verify it finishes successfully.
	e.release(t, task.GetId())
	got := e.ended(t, task.GetId())
	if got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		t.Fatalf("worker failed after SetPolicy: status=%v", got.GetStatus())
	}
}

func TestSpawnUnreadableSettingsWaitsThenStarts(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	repo := gitRepo(t)
	settingsFile := filepath.Join(repo, ".agents", "djinn.yaml")
	if err := os.MkdirAll(filepath.Dir(settingsFile), 0o700); err != nil {
		t.Fatal(err)
	}
	// Invalid YAML to make LoadSettings fail.
	if err := os.WriteFile(settingsFile, []byte(teamYAML("provider: [invalid\n")), 0o600); err != nil {
		t.Fatal(err)
	}

	e := up(t, t.TempDir(), WithTick(10*time.Millisecond))
	wishID, _ := e.wish(t, repo)

	// Spawning when settings are unreadable should put the task in PENDING state with wait reason.
	task := e.mustSpawn(t, wishID, "TaskWaiting", "text done", nil)
	if task.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING {
		t.Fatalf("status: got %v, want PENDING", task.GetStatus())
	}
	if !strings.HasPrefix(task.GetWaitReason(), "settings unreadable:") {
		t.Fatalf("wait reason: got %q, want prefix 'settings unreadable:'", task.GetWaitReason())
	}
	if task.GetWorktree() != "" {
		t.Fatalf("worktree: got %q, want empty", task.GetWorktree())
	}

	// Verify task does not start while settings are broken.
	time.Sleep(30 * time.Millisecond)
	curr := e.get(t, task.GetId())
	if curr.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING || curr.GetStartTime() != nil {
		t.Fatalf("task started while settings unreadable: %v", curr)
	}

	// Now fix the settings file.
	if err := os.WriteFile(settingsFile, []byte(teamYAML("provider: fake\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	e.h.wake()

	// Task should now start and finish DONE.
	got := e.ended(t, task.GetId())
	if got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		t.Fatalf("task after fixing settings: %v", got)
	}
}

// TestDependencyWorkIntegration verifies that only the merge of the previous task's work
// releases the task that depends on it:
// 1. Dependency closed by hand with unmerged commits: dependent waits.
// 2. Cleared record with unmerged commits: dependent waits.
// 3. Cleared record with merged commits: dependent starts.
// 4. No record and no commits: dependent starts.
// 5. Worktree check: when worker's worktree is created, unmerged dependency commits prevent starting.
func TestDependencyWorkIntegration(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	repo := gitRepo(t)
	mainBranch := plan.CheckedOutBranch(t.Context(), repo)

	lim := &limit{slots: 2}
	e := up(t, t.TempDir(), WithCapacity(lim.capacity), WithTick(time.Hour))
	wishID, projectID := e.wish(t, repo)

	// Create branch b1 with unmerged commit.
	b1 := "branch-unmerged-1"
	if _, err := git(t.Context(), repo, "checkout", "-b", b1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "app", "file1.txt"), []byte("work 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := git(t.Context(), repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := git(t.Context(), repo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "work 1"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(t.Context(), repo, "checkout", mainBranch); err != nil {
		t.Fatal(err)
	}

	// 1. Done dependency without integration record and with unmerged commits -> dependent waits.
	w1 := &planv1.Task{
		Id: store.NewID(), WishId: wishID, ProjectId: projectID, Code: "W1", Title: "Task 1",
		Status: planv1.TaskStatus_TASK_STATUS_DONE, Branch: b1, CreateTime: timestamppb.Now(),
	}
	if err := e.db.Tx(t.Context(), func(tx *store.Tx) error {
		_ = tx.Journal("test", "put", w1)
		return tx.Put(w1)
	}); err != nil {
		t.Fatal(err)
	}

	w2 := e.mustSpawn(t, wishID, "W2", "text 2", &planv1.TaskServiceSpawnRequest{
		DependsOn: []string{"W1"},
	})
	wantWait := "waits for W1's work to reach " + mainBranch
	if w2.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING || w2.GetWaitReason() != wantWait || w2.GetStartTime() != nil {
		t.Fatalf("w2 initially: status=%v, waitReason=%q, want %q", w2.GetStatus(), w2.GetWaitReason(), wantWait)
	}

	// 2. Cleared record with unmerged commits -> dependent waits.
	// Give W1 a committed integration record first, then clear it with --force. No slot is free between the two: a
	// pass that read the committed record (the one the spawn of W2 asked for, late under load) would start W2.
	lim.set(0, "")
	w1 = e.get(t, w1.GetId())
	w1.Integration = &planv1.TaskIntegration{
		State: planv1.IntegrationState_INTEGRATION_STATE_COMMITTED,
		Sha:   "deadbeef",
	}
	if err := e.db.Tx(t.Context(), func(tx *store.Tx) error {
		_ = tx.Journal("test", "put", w1)
		return tx.Put(w1)
	}); err != nil {
		t.Fatal(err)
	}

	none := "none"
	forceVal := true
	_, err := e.tasks.Update(t.Context(), connect.NewRequest(&planv1.TaskServiceUpdateRequest{
		TaskId:      w1.GetId(),
		Integration: &none,
		Force:       &forceVal,
	}))
	if err != nil {
		t.Fatalf("task update: %v", err)
	}
	lim.set(2, "")

	e.h.wake()
	settle(t, "w2 waits for W1's work once its integration record is cleared", func() bool {
		curr2 := e.get(t, w2.GetId())
		if curr2.GetStartTime() != nil || curr2.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING {
			t.Fatalf("w2 after clearing integration record: status=%v, waitReason=%q, want %q", curr2.GetStatus(), curr2.GetWaitReason(), wantWait)
		}
		return curr2.GetWaitReason() == wantWait
	})

	// 3. Cleared record with merged commits -> dependent starts.
	if _, err := git(t.Context(), repo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "merge", "--no-ff", "-m", "merge b1", b1); err != nil {
		t.Fatal(err)
	}
	e.h.wake()
	if got := e.ended(t, w2.GetId()); got.GetStartTime() == nil || got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		t.Errorf("w2 should have started and ended done after merge: %v", got)
	}

	// 4. No record and no commits -> dependent starts.
	b3 := "branch-no-commits"
	if _, err := git(t.Context(), repo, "branch", b3, mainBranch); err != nil {
		t.Fatal(err)
	}
	w3 := &planv1.Task{
		Id: store.NewID(), WishId: wishID, ProjectId: projectID, Code: "W3", Title: "Task 3",
		Status: planv1.TaskStatus_TASK_STATUS_DONE, Branch: b3, CreateTime: timestamppb.Now(),
	}
	if err := e.db.Tx(t.Context(), func(tx *store.Tx) error {
		_ = tx.Journal("test", "put", w3)
		return tx.Put(w3)
	}); err != nil {
		t.Fatal(err)
	}

	w4 := e.mustSpawn(t, wishID, "W4", "text 4", &planv1.TaskServiceSpawnRequest{
		DependsOn: []string{"W3"},
	})
	if got := e.ended(t, w4.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		t.Errorf("w4 = %v", got)
	}

	// 5. Worktree check: when worker's worktree is created, unmerged dependency commits prevent starting.
	// Create task W5 with unmerged commits on branch b5.
	b5 := "branch-unmerged-5"
	if _, err := git(t.Context(), repo, "checkout", "-b", b5); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "app", "file5.txt"), []byte("work 5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := git(t.Context(), repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := git(t.Context(), repo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "work 5"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(t.Context(), repo, "checkout", mainBranch); err != nil {
		t.Fatal(err)
	}

	w5 := &planv1.Task{
		Id: store.NewID(), WishId: wishID, ProjectId: projectID, Code: "W5", Title: "Task 5",
		Status: planv1.TaskStatus_TASK_STATUS_DONE, Branch: b5, CreateTime: timestamppb.Now(),
	}
	if err := e.db.Tx(t.Context(), func(tx *store.Tx) error {
		_ = tx.Journal("test", "put", w5)
		return tx.Put(w5)
	}); err != nil {
		t.Fatal(err)
	}

	// W6 depends on W5, planned for later.
	w6 := e.mustSpawn(t, wishID, "W6", "wait\ntext 6", &planv1.TaskServiceSpawnRequest{
		DependsOn: []string{w5.GetCode()},
		Later:     true,
	})

	// Directly invoke launchPlanned: worktree creation check fails because W5's work is not in start sha.
	err = e.h.launchPlanned(t.Context(), w6)
	if err != nil {
		t.Fatalf("launchPlanned: %v", err)
	}
	curr6 := e.get(t, w6.GetId())
	wantWait6 := "waits for W5's work to reach " + mainBranch
	if curr6.GetWaitReason() != wantWait6 {
		t.Errorf("curr6 waitReason = %q, want %q", curr6.GetWaitReason(), wantWait6)
	}
	if curr6.GetWorktree() != "" {
		t.Errorf("curr6 worktree should be empty, got %q", curr6.GetWorktree())
	}
	if curr6.GetStartTime() != nil {
		t.Errorf("curr6 should not have started")
	}

	// 6. Cancelled dependency with unmerged branch, --drop closed dependency with unmerged branch,
	// 0-commit committed dependency, and forkOf replacement do not block or tilt.
	wCancelled := &planv1.Task{
		Id: store.NewID(), WishId: wishID, ProjectId: projectID, Code: "W7", Title: "Cancelled task",
		Status: planv1.TaskStatus_TASK_STATUS_CANCELLED, Branch: b5, CreateTime: timestamppb.Now(),
	}
	wDroppedZero := &planv1.Task{
		Id: store.NewID(), WishId: wishID, ProjectId: projectID, Code: "W8", Title: "Dropped 0-commit task",
		Status: planv1.TaskStatus_TASK_STATUS_DONE, Branch: b3, CreateTime: timestamppb.Now(),
		Integration: &planv1.TaskIntegration{
			State:  planv1.IntegrationState_INTEGRATION_STATE_COMMITTED,
			Branch: mainBranch,
			Sha:    "",
		},
	}
	w5.Status = planv1.TaskStatus_TASK_STATUS_INTERRUPTED
	wForkReplacement := &planv1.Task{
		Id: store.NewID(), WishId: wishID, ProjectId: projectID, Code: "W9", Title: "Replacement for W5",
		Status: planv1.TaskStatus_TASK_STATUS_DONE, Branch: b3, ForkOf: w5.GetCode(), CreateTime: timestamppb.Now(),
		Integration: &planv1.TaskIntegration{
			State:  planv1.IntegrationState_INTEGRATION_STATE_COMMITTED,
			Branch: mainBranch,
			Sha:    "",
		},
	}
	wToDrop := &planv1.Task{
		Id: store.NewID(), WishId: wishID, ProjectId: projectID, Code: "W10", Title: "Stopped task closed with --drop",
		Status: planv1.TaskStatus_TASK_STATUS_STOPPED, Branch: b5, CreateTime: timestamppb.Now(),
	}
	if err := e.db.Tx(t.Context(), func(tx *store.Tx) error {
		for _, tk := range []*planv1.Task{w5, wCancelled, wDroppedZero, wForkReplacement, wToDrop} {
			_ = tx.Journal("test", "put", tk)
			if err := tx.Put(tk); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	dropVal := true
	if _, err := e.tasks.Done(t.Context(), connect.NewRequest(&planv1.TaskServiceDoneRequest{
		TaskId: wToDrop.GetId(), Drop: &dropVal, Note: "work superseded, dropped",
	})); err != nil {
		t.Fatalf("done --drop on W10: %v", err)
	}
	w11 := e.mustSpawn(t, wishID, "W11", "text 11", &planv1.TaskServiceSpawnRequest{
		DependsOn: []string{wCancelled.GetCode(), wDroppedZero.GetCode(), w5.GetCode(), wToDrop.GetCode()},
	})
	if got := e.ended(t, w11.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		t.Errorf("w11 = %v", got)
	}
}

// TestStartAnyway: a planned task that waits for the machine alone says so, and starts at once when forced, under
// pressure; one that waits for a dependency is refused, and keeps waiting. Only the first waits for room, the window's
// place; the second's hold is its dependency, the window's count of what holds a wish's waiting workers.
func TestStartAnyway(t *testing.T) {
	t.Parallel()
	l := &limit{slots: 1, pressure: "simulated"}
	e := up(t, t.TempDir(), WithCapacity(l.capacity), WithTick(time.Hour))
	wishID, _ := e.wish(t, nativeFolder(t))
	held := e.mustSpawn(t, wishID, "Held", "text ok", nil)
	if !held.GetMachineWait() || !held.GetRoomWait() || held.GetHold() != planv1.TaskHold_TASK_HOLD_PLACE ||
		held.GetWaitReason() != "the machine is under pressure: simulated" {
		t.Fatalf("under pressure: %v", held)
	}
	after := e.mustSpawn(t, wishID, "After", "text after", &planv1.TaskServiceSpawnRequest{DependsOn: []string{held.GetCode()}})
	if after.GetMachineWait() || after.GetRoomWait() || after.GetHold() != planv1.TaskHold_TASK_HOLD_DEPENDENCY {
		t.Errorf("waits for a dependency, not for the machine: %v", after)
	}
	start := func(id string) (*planv1.Task, error) {
		res, err := e.tasks.Start(t.Context(), connect.NewRequest(&planv1.TaskServiceStartRequest{TaskId: id}))
		if err != nil {
			return nil, err
		}
		return res.Msg.GetTask(), nil
	}
	if _, err := start(after.GetId()); connect.CodeOf(err) != connect.CodeFailedPrecondition ||
		!strings.Contains(err.Error(), "waits for W1") {
		t.Errorf("forcing a task held by a dependency: %v", err)
	}
	// A provider limit hold (TASK_HOLD_LIMIT) passes when started by hand (W409).
	held.Model = "claude-opus-4-6"
	limit := &planv1.Task{Id: store.NewID(), WishId: wishID, Code: "W9", Title: "Limited", Provider: held.GetProvider(),
		Model: "claude-opus-4-6", Status: planv1.TaskStatus_TASK_STATUS_RESUMING, Scheduled: true, CreateTime: timestamppb.Now(),
		ResumeAfter: timestamppb.New(time.Now().Add(time.Hour)), WaitReason: "the provider's quota for model claude-opus-4-6"}
	put := func(task *planv1.Task) {
		if err := e.db.Tx(t.Context(), func(tx *store.Tx) error {
			if err := tx.Journal("test", "put", task); err != nil {
				return err
			}
			return tx.Put(task)
		}); err != nil {
			t.Fatal(err)
		}
	}
	put(held)
	put(limit)
	got, err := start(held.GetId())
	if err != nil {
		t.Fatalf("forcing a task held by its provider's usage limit: %v", err)
	}
	if got.GetStartTime() == nil || got.GetMachineWait() || got.GetRoomWait() || got.GetHold() != 0 || got.GetWaitReason() != "" {
		t.Errorf("forced = %v", got)
	}
	if got := e.ended(t, held.GetId()); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		t.Errorf("forced, ended = %v", got)
	}
	if _, err := start(held.GetId()); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("forcing a task that ran: %v", err)
	}
}

// TestWaitedFor: a wait says itself to the second under an hour, to the minute above.
func TestWaitedFor(t *testing.T) {
	t.Parallel()
	for d, want := range map[time.Duration]string{
		-time.Second:                               "0 s",
		45*time.Second + 400*time.Millisecond:      "45 s",
		8*time.Minute + 28*time.Second:             "8 min 28 s",
		21*time.Minute + 22*time.Second:            "21 min 22 s",
		time.Hour + 5*time.Minute + 59*time.Second: "1 h 05 min",
	} {
		if got := waitedFor(d); got != want {
			t.Errorf("waitedFor(%v) = %q; want %q", d, got, want)
		}
	}
}
