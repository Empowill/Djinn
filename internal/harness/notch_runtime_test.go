package harness

import (
	"context"
	"slices"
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
	"github.com/empowill/djinn/internal/store"
	"github.com/empowill/djinn/internal/testx"
)

// isWorkerLowPriority says whether the task's fake worker was started below the window (lowNice).
func isWorkerLowPriority(h *Harness, taskID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.runs[taskID]
	if r == nil || r.worker == nil {
		return false
	}
	if fw, ok := r.worker.(*fakeWorker); ok {
		return fw.Nice() == lowNice
	}
	return false
}

// TestNotchRuntimePriorityAndPause verifies that lowering the operating load notch:
// 1. Leaves the running workers at the low CPU priority they started at under High (Q298, Q371).
// 2. Immediately pauses extra running workers in Q121 order (Q117 reversed).
// 3. Emits a paused status event and a journal entry with method "harness/notch".
// 4. Raising the notch back resumes paused workers first (Q123), still at low priority.
func TestNotchRuntimePriorityAndPause(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	lim := &limit{slots: 2}
	e := up(t, t.TempDir(), WithCapacity(lim.capacity), WithTick(10*time.Millisecond))
	wishID, _ := e.wish(t, nativeFolder(t))

	// Start two workers under High, disjoint write scopes.
	e.h.SetPolicy(machine.Policy{Notch: djinnv1.LoadNotch_LOAD_NOTCH_HIGH})

	w1 := e.mustSpawn(t, wishID, "Work 1", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s1"}})
	e.until(t, w1.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))

	w2 := e.mustSpawn(t, wishID, "Work 2", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s2"}})
	e.until(t, w2.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))

	if !isWorkerLowPriority(e.h, w1.GetId()) || !isWorkerLowPriority(e.h, w2.GetId()) {
		t.Fatal("expected low priority on running workers under High notch")
	}

	// Lower notch to Minimal, then reduce slots to 1: the other way round, a scheduler pass between the two
	// would pause W2 under High, and its event would name High.
	e.h.SetPolicy(machine.Policy{Notch: djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL})
	lim.set(1, "")

	// 1. Priorities unchanged.
	if !isWorkerLowPriority(e.h, w1.GetId()) || !isWorkerLowPriority(e.h, w2.GetId()) {
		t.Errorf("a worker left low priority after lowering notch")
	}

	// 2. Extra worker paused in Q121 order (Q117 reversed):
	// W2 started after W1, so W2 is paused; W1 remains running.
	e.until(t, w2.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_PAUSED))
	t1 := e.get(t, w1.GetId())
	if t1.GetStatus() != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Errorf("w1 status = %v, want RUNNING", t1.GetStatus())
	}

	if paused := e.h.Paused(); paused != 1 {
		t.Errorf("harness.Paused() = %d, want 1", paused)
	}

	// 3. Verify paused event and journal.
	w2Events := e.storedEvents(t, w2.GetId())
	if !slices.ContainsFunc(w2Events, func(ev *planv1.TaskEvent) bool {
		return ev.GetKind() == planv1.TaskEventKind_TASK_EVENT_KIND_STATUS &&
			strings.Contains(ev.GetText(), "paused: operating load lowered to Minimal")
	}) {
		t.Errorf("w2 missing paused event: %v", eventTexts(w2Events))
	}

	cmds, err := store.Commands(t.Context(), e.db, func(c store.Command) bool {
		return c.Actor == actorHarness && c.Method == methodNotch
	})
	if err != nil || len(cmds) == 0 {
		t.Errorf("no journal entries with actor %q and method %q: %v", actorHarness, methodNotch, err)
	}

	// 4. Raise notch back to High with 2 slots: W2 resumes first, at low priority still.
	lim.set(2, "")
	e.h.SetPolicy(machine.Policy{Notch: djinnv1.LoadNotch_LOAD_NOTCH_HIGH})
	e.until(t, w2.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	if paused := e.h.Paused(); paused != 0 {
		t.Errorf("harness.Paused() = %d, want 0", paused)
	}
	if !isWorkerLowPriority(e.h, w2.GetId()) {
		t.Errorf("w2 left low priority after raising notch to High")
	}
	w2Events = e.storedEvents(t, w2.GetId())
	if !slices.ContainsFunc(w2Events, func(ev *planv1.TaskEvent) bool {
		return ev.GetKind() == planv1.TaskEventKind_TASK_EVENT_KIND_STATUS &&
			strings.Contains(ev.GetText(), "resumed: a slot is free again")
	}) {
		t.Errorf("w2 missing resumed event: %v", eventTexts(w2Events))
	}

	// Cleanup.
	e.release(t, w1.GetId())
	e.release(t, w2.GetId())
	e.ended(t, w1.GetId())
	e.ended(t, w2.GetId())
}

// TestNotchResumesInCodeOrder: of two workers the notch paused, started at the same time, the first by its code resumes
// first, W999 before W1000.
func TestNotchResumesInCodeOrder(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	clock := &fakeClock{at: time.Now()}
	lim := &limit{slots: 3}
	e := up(t, t.TempDir(), WithClock(clock.now), WithCapacity(lim.capacity), WithTick(10*time.Millisecond))
	wishID, _ := e.wish(t, nativeFolder(t))
	past := &planv1.Task{
		Id: store.NewID(), WishId: wishID, Code: "W997", Title: "Past work", Provider: planv1.Provider_PROVIDER_FAKE,
		Status: planv1.TaskStatus_TASK_STATUS_DONE, CreateTime: timestamppb.New(clock.now()),
	}
	if err := e.db.Tx(t.Context(), func(tx *store.Tx) error {
		if err := tx.Journal("test", "test/task", past); err != nil {
			return err
		}
		return tx.Put(past)
	}); err != nil {
		t.Fatal(err)
	}
	e.h.SetPolicy(machine.Policy{Notch: djinnv1.LoadNotch_LOAD_NOTCH_HIGH})
	start := func(code string) *planv1.Task {
		t.Helper()
		task := e.mustSpawn(t, wishID, "Work "+code, "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{code}})
		if task.GetCode() != code {
			t.Fatalf("code = %s, want %s", task.GetCode(), code)
		}
		return e.until(t, task.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	}

	// The oldest keeps the only slot left; the two others started at the same time.
	oldest := start("W998")
	clock.set(clock.now().Add(time.Second))
	w999, w1000 := start("W999"), start("W1000")
	e.h.SetPolicy(machine.Policy{Notch: djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL})
	lim.set(1, "")
	e.until(t, w999.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_PAUSED))
	e.until(t, w1000.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_PAUSED))

	// Its slot freed goes to one of them.
	e.release(t, oldest.GetId())
	e.ended(t, oldest.GetId())
	var resumed []string
	waitFor(t, "a paused worker to resume", func() bool {
		resumed = nil
		for _, w := range []*planv1.Task{w999, w1000} {
			if e.get(t, w.GetId()).GetStatus() == planv1.TaskStatus_TASK_STATUS_RUNNING {
				resumed = append(resumed, w.GetCode())
			}
		}
		return len(resumed) > 0
	})
	if !slices.Equal(resumed, []string{"W999"}) {
		t.Errorf("resumed first = %v, want W999", resumed)
	}
}

// TestNotchRuntimeMemoryInterrupt verifies that a paused worker is interrupted
// only when memory is short for a higher-priority worker that must start (Q122 A),
// entering RESUMING without spending resumes, and resumes in its session when memory frees. Paused before its worker
// said its session, it has none to resume: it starts again from its first prompt (W660, a pause right after it went
// RUNNING on the macOS runner).
func TestNotchRuntimeMemoryInterrupt(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	t.Run("in its session", func(t *testing.T) {
		t.Parallel()
		memoryInterrupt(t, true)
	})
	t.Run("before its session", func(t *testing.T) {
		t.Parallel()
		memoryInterrupt(t, false)
	})
}

// mutedFirst is the fake agent, whose first worker on a prompt holding marker says nothing until it ends: paused
// then, its task has no session known.
type mutedFirst struct {
	Fake
	marker string
	muted  *atomic.Bool
}

func (m mutedFirst) Start(ctx context.Context, spec Spec) (Worker, error) {
	w, err := m.Fake.Start(ctx, spec)
	if err != nil || !strings.Contains(spec.Prompt, m.marker) || !m.muted.CompareAndSwap(false, true) {
		return w, err
	}
	fw := w.(*fakeWorker)
	silent := make(chan Event)
	go func() {
		<-fw.done // Its first event waits on an unbuffered channel no one reads: stopped, it ends having said nothing.
		close(silent)
	}()
	return mutedWorker{fakeWorker: fw, events: silent}, nil
}

// mutedWorker is a fake worker whose events no one sees.
type mutedWorker struct {
	*fakeWorker
	events chan Event
}

func (w mutedWorker) Events() <-chan Event { return w.events }

// memoryInterrupt plays TestNotchRuntimeMemoryInterrupt, the Wish 2 task paused once its session is known (said) or
// before it is.
func memoryInterrupt(t *testing.T, said bool) {
	var mu sync.Mutex
	free := uint64(5 * machine.GiB)
	available := func() uint64 {
		mu.Lock()
		defer mu.Unlock()
		return free
	}

	const w2Prompt = "wait in wish 2" // A wait step: the rest of the line is not read.
	providers := testProviders()
	if !said {
		providers[planv1.Provider_PROVIDER_FAKE] = mutedFirst{marker: w2Prompt, muted: &atomic.Bool{}}
	}
	lim := &limit{slots: 2}
	e := upWith(t, t.TempDir(), providers, WithEnlightenWorkers(), WithCapacity(lim.capacity),
		WithMemory(available, machine.DefaultPolicy()), WithTick(5*time.Millisecond))

	repo := nativeFolder(t)
	wish1, projectID := e.wish(t, repo)

	// Make a second wish (lower priority / rank 2).
	w2Res, err := e.wishes.Make(t.Context(), connect.NewRequest(&planv1.WishServiceMakeRequest{
		Title: "Wish Two", ProjectIds: []string{projectID},
	}))
	if err != nil {
		t.Fatal(err)
	}
	wish2 := w2Res.Msg.GetWish().GetId()

	// Spawn task in Wish 1 and task in Wish 2.
	w1Task := e.mustSpawn(t, wish1, "Wish 1 Task", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"w1"}})
	e.until(t, w1Task.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))

	w2Task := e.mustSpawn(t, wish2, "Wish 2 Task", w2Prompt, &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"w2"}})
	e.until(t, w2Task.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	if said {
		// RUNNING comes as its worker starts, its session when the worker says it: paused in between, it has
		// none to resume (the case below).
		e.until(t, w2Task.GetId(), func(t *planv1.Task) bool { return t.GetSessionId() != "" })
	}

	// Lower notch to Minimal (1 slot) so Wish 2 task is paused (extra worker in lower priority wish).
	lim.set(1, "")
	minPol := machine.DefaultPolicy()
	minPol.Notch = djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL
	e.h.SetPolicy(minPol)
	e.until(t, w2Task.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_PAUSED))
	if e.h.Paused() != 1 {
		t.Fatalf("expected 1 paused worker, got %d", e.h.Paused())
	}
	if !said {
		if got := e.get(t, w2Task.GetId()).GetSessionId(); got != "" {
			t.Fatalf("muted, the Wish 2 task has session %q", got)
		}
	}

	// Now constrict available memory so memory is short for a new task.
	// Standard worker forecast is 1 GiB + 512 MiB margin = 1.5 GiB.
	// With W1 (1.5 GiB) running and W2 (1.5 GiB) paused, engaged memory is 3.0 GiB.
	// With 3.5 GiB free, another 1.5 GiB cannot fit (3.0 + 1.5 = 4.5 > 3.5 GiB), so Djinn interrupts paused W2.
	// Once W2 is interrupted, only W1 (1.5 GiB) is engaged, leaving 2.0 GiB >= 1.5 GiB for the investigator.
	mu.Lock()
	free = uint64(3500 * machine.MiB)
	mu.Unlock()

	// An investigator is triggered in Wish 1 (must start).
	q := e.asker(wish1)
	asked := q.ask(t, "Which database?")
	q.enlighten(t, asked.GetCode(), "Investigate PostgreSQL vs SQLite")

	investigators := e.roles(t, wish1, planv1.TaskRole_TASK_ROLE_INVESTIGATOR)
	if len(investigators) != 1 {
		t.Fatalf("expected 1 investigator, got %d", len(investigators))
	}
	inv := investigators[0]

	// Wish 2 paused task must be interrupted to RESUMING with wait reason "made room for Q01: enlighten".
	// W1 is running and untouched; W2 was paused and is interrupted for memory (Q122 A).
	resumingW2 := e.until(t, w2Task.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RESUMING))
	if resumingW2 == nil {
		t.Fatal("wish 2 task was not interrupted to RESUMING")
	}
	if !strings.HasPrefix(resumingW2.GetWaitReason(), "made room for Q01: enlighten") {
		t.Errorf("wait reason = %q, want prefix 'made room for Q01: enlighten'", resumingW2.GetWaitReason())
	}
	if resumingW2.GetResumes() != 0 {
		t.Errorf("resumes = %d, want 0", resumingW2.GetResumes())
	}

	// The investigator runs in the room made for it, memory still short. Its fake worker ends within
	// milliseconds: polling for RUNNING may only ever see DONE, so wait for its end.
	if doneInv := e.ended(t, inv.GetId()); doneInv.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		t.Fatalf("investigator = %v, want DONE", doneInv)
	}

	// Free memory and restore High notch so the tasks finish.
	mu.Lock()
	free = 5 * machine.GiB
	mu.Unlock()
	lim.set(2, "")
	e.h.SetPolicy(machine.DefaultPolicy())

	// Wish 2 task resumes: in its session, it is told why it stopped and ends; with no session, it starts again
	// from its first prompt, which waits.
	how := ", resuming its session"
	if !said {
		how = ", from its first prompt"
	}
	e.untilText(t, w2Task.GetId(), "resumed after making room: ")
	if texts := eventTexts(e.storedEvents(t, w2Task.GetId())); !slices.ContainsFunc(texts, func(s string) bool {
		return strings.HasPrefix(s, "resumed after making room: ") && strings.Contains(s, how)
	}) {
		t.Errorf("wish 2 task did not resume %q: %q", how, texts)
	}
	if !said {
		e.release(t, w2Task.GetId())
	}
	doneW2 := e.until(t, w2Task.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_DONE))
	if doneW2.GetResumes() != 0 {
		t.Errorf("resumes = %d, want 0", doneW2.GetResumes())
	}

	// Cleanup.
	e.release(t, w1Task.GetId())
	e.ended(t, w1Task.GetId())
}

// TestNotchRuntimeAutoNeverPauses verifies Q124 (C):
// in Auto mode, stop starting workers, never pause running workers, which stay at low priority.
func TestNotchRuntimeAutoNeverPauses(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	lim := &limit{slots: 2}
	e := up(t, t.TempDir(), WithCapacity(lim.capacity), WithTick(10*time.Millisecond))
	wishID, _ := e.wish(t, nativeFolder(t))

	e.h.SetPolicy(machine.Policy{Notch: djinnv1.LoadNotch_LOAD_NOTCH_HIGH})

	w1 := e.mustSpawn(t, wishID, "Work 1", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s1"}})
	e.until(t, w1.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))

	w2 := e.mustSpawn(t, wishID, "Work 2", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"s2"}})
	e.until(t, w2.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))

	// Switch to Auto mode with Minimal notch, then reduce capacity slots to 1: the other way round, a scheduler
	// pass between the two pauses W2 under High notch before Auto mode is set.
	e.h.SetPolicy(machine.Policy{
		Auto:  true,
		Notch: djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL,
	})
	lim.set(1, "")

	// Wait a moment for any potential scheduler passes.
	time.Sleep(25 * time.Millisecond)

	// Both workers must remain RUNNING (never paused in Auto mode).
	t1 := e.get(t, w1.GetId())
	t2 := e.get(t, w2.GetId())
	if t1.GetStatus() != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Errorf("w1 status = %v, want RUNNING", t1.GetStatus())
	}
	if t2.GetStatus() != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Errorf("w2 status = %v, want RUNNING", t2.GetStatus())
	}
	if paused := e.h.Paused(); paused != 0 {
		t.Errorf("harness.Paused() = %d in Auto mode, want 0", paused)
	}

	// Low priority, as at any notch but Overclock.
	if !isWorkerLowPriority(e.h, w1.GetId()) || !isWorkerLowPriority(e.h, w2.GetId()) {
		t.Errorf("expected low priority on running workers in Auto mode under Minimal notch")
	}

	// Cleanup.
	e.release(t, w1.GetId())
	e.release(t, w2.GetId())
	e.ended(t, w1.GetId())
	e.ended(t, w2.GetId())
}

// TestLowestPausedWorkTaskInCodeOrder: for a task of the same wish that started at the same time, only a paused worker
// after it by its code's number is interrupted; of two, the last, W1000 before W999.
func TestLowestPausedWorkTaskInCodeOrder(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	at := time.Now()
	for _, tc := range []struct {
		name   string
		paused []string
		code   string
		role   planv1.TaskRole
		want   string // "" for none
	}{
		{"the paused one comes after", []string{"W1000"}, "W999", planv1.TaskRole_TASK_ROLE_UNSPECIFIED, "W1000"},
		{"the paused one comes before", []string{"W999"}, "W1000", planv1.TaskRole_TASK_ROLE_UNSPECIFIED, ""},
		{"an investigator takes the last of two", []string{"W999", "W1000"}, "W1001", planv1.TaskRole_TASK_ROLE_INVESTIGATOR, "W1000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := workersAt(t, planv1.TaskStatus_TASK_STATUS_PAUSED, at, tc.paused...)
			got, _ := h.lowestPausedWorkTask(t.Context(), &planv1.Task{
				Id: tc.code, Code: tc.code, WishId: "wish", Role: tc.role, StartTime: timestamppb.New(at),
			})
			if got.GetCode() != tc.want {
				t.Errorf("interrupted for %s = %q, want %q", tc.code, got.GetCode(), tc.want)
			}
		})
	}
}
