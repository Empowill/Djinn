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

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/machine"
	"github.com/empowill/djinn/internal/store"
	"github.com/empowill/djinn/internal/testx"
)

// TestPickBrake: the brake freezes what grows outside the gates, the most first; never a worker the gates admitted
// while anything else grows or waits for its interruption; when admitted workers alone grow, the last admitted.
func TestPickBrake(t *testing.T) {
	t.Parallel()
	const mib = 1 << 20
	at := time.Date(2026, 11, 7, 18, 0, 0, 0, time.UTC)
	escaped := func(code string, growth int64) brakeCandidate {
		return brakeCandidate{id: code, code: code, growth: growth * mib}
	}
	admitted := func(code string, growth int64, granted time.Time) brakeCandidate {
		return brakeCandidate{id: code, code: code, growth: growth * mib, admitted: true, granted: granted}
	}
	withGit := func(c brakeCandidate) brakeCandidate { c.git = true; return c }
	for _, tc := range []struct {
		name    string
		cands   []brakeCandidate
		pending bool
		want    string // "" for none
	}{
		{"nothing grows", []brakeCandidate{escaped("W1", 100), admitted("W2", 200, at)}, false, ""},
		{"the most grown outside the gates", []brakeCandidate{escaped("W1", 300), escaped("W2", 900), escaped("W3", 500)}, false, "W2"},
		{"outside the gates before an admitted one that grew more",
			[]brakeCandidate{admitted("W1", 5000, at), escaped("W2", 300)}, false, "W2"},
		{"no admitted one while what grows outside runs git",
			[]brakeCandidate{admitted("W1", 5000, at), withGit(escaped("W2", 300))}, false, ""},
		{"the next grown outside when the first runs git",
			[]brakeCandidate{withGit(escaped("W1", 900)), escaped("W2", 300), admitted("W3", 5000, at)}, false, "W2"},
		{"no admitted one while a frozen one waits for its interruption",
			[]brakeCandidate{admitted("W1", 5000, at)}, true, ""},
		{"only admitted ones grow: the last admitted, not the most grown",
			[]brakeCandidate{admitted("W1", 5000, at), admitted("W2", 300, at.Add(time.Minute)), admitted("W3", 900, at.Add(-time.Minute))},
			false, "W2"},
		{"the last admitted that does not run git",
			[]brakeCandidate{admitted("W1", 5000, at), withGit(admitted("W2", 300, at.Add(time.Minute)))}, false, "W1"},
		{"admitted ones, grants unknown: the most grown",
			[]brakeCandidate{admitted("W1", 300, time.Time{}), admitted("W2", 900, time.Time{})}, false, "W2"},
		{"grown as much outside the gates: the first by its code's number",
			[]brakeCandidate{escaped("W1000", 300), escaped("W999", 300)}, false, "W999"},
		{"admitted together, grown as much: the first by its code's number",
			[]brakeCandidate{admitted("W1000", 300, at), admitted("W999", 300, at)}, false, "W999"},
		{"an admitted one that does not grow is left", []brakeCandidate{admitted("W1", 10, at.Add(time.Hour)), admitted("W2", 300, at)}, false, "W2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			if c := pickBrake(slices.Clone(tc.cands), 256*mib, tc.pending); c != nil {
				got = c.code
			}
			if got != tc.want {
				t.Errorf("pickBrake = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestBrakeThresholds: the memory is short under 10 % available or at a PSI full of 20; calm above 15 % and a PSI full
// under 5; no brake at 0.
func TestBrakeThresholds(t *testing.T) {
	t.Parallel()
	b := DefaultBrake(10)
	const total = 32 << 30
	snap := func(availablePercent int, full float64) machine.Snapshot {
		s := machine.Snapshot{MemoryTotal: total, MemoryAvailable: total / 100 * uint64(availablePercent)}
		if full >= 0 {
			s.Memory = &machine.Pressure{Some: full, Full: full}
		}
		return s
	}
	for _, tc := range []struct {
		name        string
		s           machine.Snapshot
		short, calm bool
	}{
		{"8 % available", snap(8, 0), true, false},
		{"12 % available", snap(12, 0), false, false},
		{"16 % available", snap(16, 0), false, true},
		{"a PSI full of 25", snap(50, 25), true, false},
		{"a PSI full of 6", snap(50, 6), false, false},
		{"no PSI", snap(50, -1), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if short := b.short(tc.s) != ""; short != tc.short {
				t.Errorf("short = %v, want %v (%q)", short, tc.short, b.short(tc.s))
			}
			if calm := b.calm(tc.s); calm != tc.calm {
				t.Errorf("calm = %v, want %v", calm, tc.calm)
			}
		})
	}
	if got := b.short(snap(8, 0)); got != "8% of memory available (2.6 GiB)" {
		t.Errorf("short says %q", got)
	}
	if DefaultBrake(0).on() {
		t.Error("a brake at 0 percent is on")
	}
}

// brakeTest is a harness whose machine, workers' memory and gates the test sets, its clock moved by the test.
type brakeTest struct {
	*env
	clock    *fakeClock
	snap     atomic.Pointer[machine.Snapshot]
	mu       sync.Mutex
	memory   map[string]uint64 // by task
	admitted map[string]bool
	paused   []string // what docker paused or unpaused: "+W1", "-W1"
	told     []string
}

// upBrake starts a harness with a 32 GiB machine, 50 % available.
func upBrake(t *testing.T, opts ...Option) *brakeTest {
	t.Helper()
	bt := &brakeTest{clock: &fakeClock{at: time.Date(2026, 11, 7, 18, 0, 0, 0, time.UTC)},
		memory: map[string]uint64{}, admitted: map[string]bool{}}
	bt.press(50, 0)
	b := DefaultBrake(10)
	b.Memory = func(taskID, _ string) (uint64, bool) {
		bt.mu.Lock()
		defer bt.mu.Unlock()
		m, ok := bt.memory[taskID]
		return m, ok
	}
	b.Git = func(string) bool { return false }
	containers := Containers{
		Read: func(string) (machine.Group, error) { return machine.Group{Processes: 1}, nil },
		Pause: func(_ context.Context, pause bool, labels ...string) int {
			bt.mu.Lock()
			defer bt.mu.Unlock()
			sign := "-"
			if pause {
				sign = "+"
			}
			bt.paused = append(bt.paused, sign+strings.TrimPrefix(labels[0], "djinn.task="))
			return 1
		},
	}
	bt.env = up(t, t.TempDir(), append([]Option{
		WithClock(bt.clock.now), WithTick(10 * time.Millisecond), WithSilenceLimit(10 * time.Hour),
		WithTellDelay(10 * time.Millisecond), WithContainers(containers),
		WithBrake(func() machine.Snapshot { return *bt.snap.Load() }, b),
		func(h *Harness) { h.brakeTick = 10 * time.Millisecond },
	}, opts...)...)
	bt.h.TellLeads(func(_ context.Context, _, line string) error {
		bt.mu.Lock()
		defer bt.mu.Unlock()
		bt.told = append(bt.told, line)
		return nil
	})
	bt.h.HeldGates(func(id string) []string {
		bt.mu.Lock()
		defer bt.mu.Unlock()
		if bt.admitted[id] {
			return []string{AdmissionGate}
		}
		return nil
	}, func(string) []string { return nil })
	return bt
}

// press sets the machine's memory available, in percent of its 32 GiB, and its PSI full.
func (bt *brakeTest) press(availablePercent int, full float64) {
	const total = 32 << 30
	bt.snap.Store(&machine.Snapshot{MemoryTotal: total, MemoryAvailable: total / 100 * uint64(availablePercent),
		Memory: &machine.Pressure{Some: full, Full: full}})
}

// pressSwap sets the machine's memory available, in percent of its 32 GiB, with a 16 GiB swap of which swapFreePercent
// is left, and no PSI.
func (bt *brakeTest) pressSwap(availablePercent int, swapFreePercent uint64) {
	const total, swap = 32 << 30, 16 << 30
	bt.snap.Store(&machine.Snapshot{MemoryTotal: total, MemoryAvailable: total / 100 * uint64(availablePercent),
		SwapTotal: swap, SwapFree: swap / 100 * swapFreePercent, Memory: &machine.Pressure{}})
}

// hold sets what the task's worker holds, in MiB.
func (bt *brakeTest) hold(id string, mib uint64) {
	bt.mu.Lock()
	defer bt.mu.Unlock()
	bt.memory[id] = mib << 20
}

// step moves the clock by d, and waits until a pass of the brake's loop read the machine at that time.
func (bt *brakeTest) step(t *testing.T, d time.Duration) {
	t.Helper()
	at := bt.clock.now().Add(d)
	bt.clock.set(at)
	waitFor(t, "a brake reading at "+at.Format(time.TimeOnly), func() bool {
		bt.h.braking.Lock()
		defer bt.h.braking.Unlock()
		return bt.h.brakeAt.read.Equal(at)
	})
}

// frozen is how many workers the brake counts frozen.
func (bt *brakeTest) frozen() int {
	bt.h.braking.Lock()
	defer bt.h.braking.Unlock()
	return len(bt.h.brakeAt.frozen)
}

// toldLines are the lines the lead heard of the brake, once flushed.
func (bt *brakeTest) toldLines(t *testing.T, want string) []string {
	t.Helper()
	var lines []string
	waitFor(t, "the lead told "+want, func() bool {
		bt.h.batcher.Flush(t.Context())
		bt.mu.Lock()
		defer bt.mu.Unlock()
		lines = nil
		for _, l := range bt.told {
			if strings.Contains(l, "by the memory brake") || strings.Contains(l, " thawed: ") {
				lines = append(lines, l)
			}
		}
		return slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, want) })
	})
	return lines
}

// hasEvent says whether the task has a status event that holds text.
func (bt *brakeTest) hasEvent(t *testing.T, id, text string) bool {
	t.Helper()
	return slices.ContainsFunc(bt.storedEvents(t, id), func(ev *planv1.TaskEvent) bool {
		return ev.GetKind() == planv1.TaskEventKind_TASK_EVENT_KIND_STATUS && strings.Contains(ev.GetText(), text)
	})
}

// TestBrakeFreezesWhatEscapesTheGates: under strong pressure, the worker that grows outside the gates freezes first,
// its containers too, while the admitted one that grows more runs on; frozen 30 s, the memory still short, it is
// interrupted, and waits for calm to resume. Then the admitted one, alone to grow, freezes, is never interrupted however
// long the pressure lasts, and thaws after a minute of calm, its frozen time out of its budget, judged neither silent
// nor stalled; the interrupted one resumes a minute of calm later. The lead hears each step.
func TestBrakeFreezesWhatEscapesTheGates(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	bt := upBrake(t)
	wishID, _ := bt.wish(t, nativeFolder(t))
	w1 := bt.mustSpawn(t, wishID, "Admitted", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"a"}})
	w2 := bt.mustSpawn(t, wishID, "Escaped", "wait", &planv1.TaskServiceSpawnRequest{WriteScopes: []string{"b"}})
	bt.until(t, w1.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	bt.until(t, w2.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	bt.mu.Lock()
	bt.admitted[w1.GetId()] = true
	bt.mu.Unlock()
	granted := bt.clock.now()
	bt.h.GateGrants(func() map[string]time.Time { return map[string]time.Time{w1.GetId(): granted} })

	// Both start at 1 GiB; then the admitted one grows 3 GiB, the other 1 GiB, and the memory runs short.
	bt.hold(w1.GetId(), 1024)
	bt.hold(w2.GetId(), 1024)
	bt.step(t, time.Second)
	bt.hold(w1.GetId(), 4096)
	bt.hold(w2.GetId(), 2048)
	bt.press(6, 0)
	bt.step(t, time.Second)
	if st := bt.get(t, w2.GetId()).GetStatus(); st != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Fatalf("one reading of short memory froze W2: %v", st)
	}
	bt.step(t, time.Second)
	bt.until(t, w2.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_PAUSED))
	if st := bt.get(t, w1.GetId()).GetStatus(); st != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Fatalf("the admitted worker froze while another grew: %v", st)
	}
	if !bt.hasEvent(t, w2.GetId(), "paused: memory brake: 6% of memory available (1.9 GiB); it grew 1 GiB in 1 min outside the gates") {
		t.Errorf("W2's freeze event: %v", eventTexts(bt.storedEvents(t, w2.GetId())))
	}
	bt.toldLines(t, w2.GetCode()+" frozen by the memory brake")

	// Frozen past 30 s, the memory still short: W2 is interrupted, the admitted one untouched meanwhile.
	for range 3 {
		bt.step(t, 10*time.Second)
		if st := bt.get(t, w1.GetId()).GetStatus(); st != planv1.TaskStatus_TASK_STATUS_RUNNING {
			t.Fatalf("the admitted worker froze before W2's interruption: %v", st)
		}
	}
	bt.toldLines(t, w2.GetCode()+" interrupted by the memory brake")
	// The lead hears it as the worker is stopped; its event is stored once the run ends, a moment later.
	interrupted := "resuming: memory brake: frozen 30 s, the memory stayed short"
	waitFor(t, "W2's interruption event", func() bool { return bt.hasEvent(t, w2.GetId(), interrupted) })
	bt.hold(w2.GetId(), 200) // What grew went with its worker.
	// It waits for calm, the memory still short: resumed now, it would grow into it again (W25).
	held := "waiting: memory brake: interrupted, it resumes after 1 min of calm (15% of memory available or more, 17% with the swap full)"
	waitFor(t, "W2 held by the brake", func() bool { return bt.hasEvent(t, w2.GetId(), held) })

	// Only the admitted one grows now: it freezes, the last admitted, once the readings had 10 s to show what W2's
	// interruption gave back; it stays frozen, never interrupted.
	bt.hold(w1.GetId(), 6144)
	bt.step(t, time.Second)
	if st := bt.get(t, w1.GetId()).GetStatus(); st != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Fatalf("the admitted worker froze a second after W2's interruption: %v", st)
	}
	bt.step(t, 9*time.Second)
	bt.until(t, w1.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_PAUSED))
	frozenAt := bt.clock.now()
	bt.toldLines(t, w1.GetCode()+" frozen by the memory brake")
	if !bt.hasEvent(t, w1.GetId(), "only admitted commands grow, this one admitted last: never interrupted") {
		t.Errorf("W1's freeze event: %v", eventTexts(bt.storedEvents(t, w1.GetId())))
	}
	for range 4 {
		bt.step(t, 10*time.Minute)
	}
	if st := bt.get(t, w1.GetId()).GetStatus(); st != planv1.TaskStatus_TASK_STATUS_PAUSED {
		t.Fatalf("the admitted worker, frozen 40 min under pressure: %v, want still PAUSED", st)
	}
	if bt.hasEvent(t, w1.GetId(), "resuming") {
		t.Error("the admitted worker was interrupted")
	}
	if st := bt.get(t, w2.GetId()).GetStatus(); st != planv1.TaskStatus_TASK_STATUS_RESUMING ||
		bt.hasEvent(t, w2.GetId(), "resumed after the memory brake") {
		t.Fatalf("W2, interrupted, 40 min of short memory later: %v, want still RESUMING, not resumed", st)
	}

	// Calm: it thaws after a minute of it, not before.
	bt.press(40, 0)
	bt.step(t, time.Second)
	bt.step(t, 30*time.Second)
	if st := bt.get(t, w1.GetId()).GetStatus(); st != planv1.TaskStatus_TASK_STATUS_PAUSED {
		t.Fatalf("thawed after 30 s of calm: %v", st)
	}
	bt.step(t, 30*time.Second)
	thawed := bt.until(t, w1.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	// What it interrupted resumes after what it froze thawed, a minute of calm later.
	if bt.hasEvent(t, w2.GetId(), "resumed after the memory brake") {
		t.Error("W2 resumed with W1's thaw, not a minute of calm after it")
	}
	bt.step(t, time.Minute)
	waitFor(t, "W2 resumed in its session", func() bool { return bt.hasEvent(t, w2.GetId(), "resumed after the memory brake") })
	lines := bt.toldLines(t, w1.GetCode()+" thawed")
	if !slices.ContainsFunc(lines, func(l string) bool {
		return strings.Contains(l, w1.GetCode()+" thawed: the memory is calm again (40% available). Frozen 41 min at 6 GiB, its command's peak kept by the gates")
	}) {
		t.Errorf("the lead heard: %q", lines)
	}
	for _, l := range lines {
		if len(l) > 160 {
			t.Errorf("a line past 160 characters: %q", l)
		}
	}
	// Its frozen time is out of its budget, and it is judged neither silent nor stalled for it.
	now := bt.clock.now()
	if wall, held := taskWallTime(thawed, now), now.Sub(frozenAt); wall >= held {
		t.Errorf("wall time %v counts the %v frozen", wall, held)
	}
	if hl := bt.h.runningHealth(thawed, now.Add(time.Second)); hl != nil {
		t.Errorf("thawed, judged %v", hl)
	}
	bt.mu.Lock()
	paused := slices.Clone(bt.paused)
	bt.mu.Unlock()
	if want := []string{"+" + w2.GetId(), "+" + w1.GetId(), "-" + w1.GetId()}; !slices.Equal(paused, want) {
		t.Errorf("containers paused %v, want %v", paused, want)
	}
	cmds, err := store.Commands(t.Context(), bt.db, func(c store.Command) bool {
		return c.Actor == actorHarness && c.Method == methodBrake
	})
	if err != nil || len(cmds) != 4 {
		t.Errorf("journaled %d brake commands, want 4 (2 freezes, 1 interruption, 1 thaw): %v", len(cmds), err)
	}
	bt.release(t, w1.GetId())
	bt.ended(t, w1.GetId())
}

// TestBrakeOffResumesInterrupted: a worker the brake interrupted waits for calm, the memory short, its lead told it
// resumes once calm; the brake turned off, it resumes at the next pass (W25: it resumed at once, into the shortage).
func TestBrakeOffResumesInterrupted(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	bt := upBrake(t)
	wishID, _ := bt.wish(t, nativeFolder(t))
	w := bt.mustSpawn(t, wishID, "Escaped", "wait", nil)
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	bt.hold(w.GetId(), 500)
	bt.step(t, time.Second)
	bt.hold(w.GetId(), 1500)
	bt.press(5, 0)
	bt.step(t, time.Second)
	bt.step(t, time.Second)
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_PAUSED))
	bt.step(t, 30*time.Second)
	bt.hold(w.GetId(), 100)
	lines := bt.toldLines(t, w.GetCode()+" interrupted by the memory brake")
	if !slices.ContainsFunc(lines, func(l string) bool { return strings.HasSuffix(l, "it resumes in its session once calm.") }) {
		t.Errorf("the lead heard: %q", lines)
	}
	waitFor(t, "held by the brake", func() bool { return bt.hasEvent(t, w.GetId(), "waiting: memory brake: interrupted") })
	for range 3 {
		bt.step(t, 10*time.Second)
	}
	if st := bt.get(t, w.GetId()).GetStatus(); st != planv1.TaskStatus_TASK_STATUS_RESUMING {
		t.Fatalf("interrupted, the memory short: %v, want RESUMING", st)
	}

	bt.h.SetBrake(0)
	bt.clock.set(bt.clock.now().Add(time.Second))
	bt.h.Wake()
	waitFor(t, "resumed with the brake off", func() bool { return bt.hasEvent(t, w.GetId(), "resumed after the memory brake") })
}

// TestBrakeThawedByHand: a worker the brake froze, resumed by hand, has its containers thawed too, and the brake
// forgets it: calm comes, nothing else thaws.
func TestBrakeThawedByHand(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	bt := upBrake(t)
	wishID, _ := bt.wish(t, nativeFolder(t))
	w := bt.mustSpawn(t, wishID, "Escaped", "wait", nil)
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	bt.hold(w.GetId(), 500)
	bt.step(t, time.Second)
	bt.hold(w.GetId(), 1500)
	bt.press(5, 0)
	bt.step(t, time.Second)
	bt.step(t, time.Second)
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_PAUSED))
	if _, err := bt.tasks.Resume(t.Context(), connect.NewRequest(&planv1.TaskServiceResumeRequest{TaskId: w.GetId()})); err != nil {
		t.Fatal(err)
	}
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	waitFor(t, "its containers thawed", func() bool {
		bt.mu.Lock()
		defer bt.mu.Unlock()
		return slices.Equal(bt.paused, []string{"+" + w.GetId(), "-" + w.GetId()})
	})
	bt.press(40, 0)
	bt.step(t, time.Second)
	frozen := bt.frozen()
	if frozen != 0 {
		t.Errorf("the brake still counts %d frozen", frozen)
	}
	bt.release(t, w.GetId())
	bt.ended(t, w.GetId())
}

// TestBrakeAsTheBaseIsStuck: the base held, the scheduler's pass waits for it, as on 27/11 at 13:46 for 64 s (Q661);
// the memory runs short meanwhile, and the brake still freezes the worker that grows, its containers with it, within
// its two readings. Once the base is free, the scheduler records the freeze: the task paused, the lead told.
func TestBrakeAsTheBaseIsStuck(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	bt := upBrake(t)
	wishID, _ := bt.wish(t, nativeFolder(t))
	w := bt.mustSpawn(t, wishID, "Escaped", "wait", nil)
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	bt.hold(w.GetId(), 500)
	bt.step(t, time.Second)

	// The base's one connection held: every pass of the scheduler stops at its first read.
	holding, free := make(chan struct{}), make(chan struct{})
	held := make(chan error, 1)
	go func() {
		held <- bt.db.Tx(context.WithoutCancel(t.Context()), func(*store.Tx) error {
			close(holding)
			<-free
			return nil
		})
	}()
	<-holding
	freed := false
	release := func() {
		if !freed {
			freed = true
			close(free)
			if err := <-held; err != nil {
				t.Error(err)
			}
		}
	}
	defer release()
	bt.h.Wake()
	waitFor(t, "a scheduler pass stuck on the base", func() bool {
		if !bt.h.sched.TryLock() {
			return true
		}
		bt.h.sched.Unlock()
		bt.h.Wake()
		return false
	})

	bt.hold(w.GetId(), 1500)
	bt.press(5, 0)
	bt.step(t, time.Second)
	bt.step(t, time.Second)
	bt.h.mu.Lock()
	r := bt.h.runs[w.GetId()]
	frozen := r != nil && r.paused && r.brakePaused
	bt.h.mu.Unlock()
	if !frozen {
		t.Fatal("two readings of short memory, the scheduler stuck: the worker is not frozen")
	}
	bt.mu.Lock()
	paused := slices.Clone(bt.paused)
	bt.mu.Unlock()
	if want := []string{"+" + w.GetId()}; !slices.Equal(paused, want) {
		t.Errorf("containers paused %v, want %v", paused, want)
	}
	if bt.h.sched.TryLock() {
		bt.h.sched.Unlock()
		t.Fatal("the scheduler's pass did not wait for the base")
	}

	release()
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_PAUSED))
	if !bt.hasEvent(t, w.GetId(), "paused: memory brake: 5% of memory available") {
		t.Errorf("no pause event of the brake: %v", bt.storedEvents(t, w.GetId()))
	}
	bt.toldLines(t, w.GetCode()+" frozen by the memory brake")
	if _, err := bt.tasks.Resume(t.Context(), connect.NewRequest(&planv1.TaskServiceResumeRequest{TaskId: w.GetId()})); err != nil {
		t.Fatal(err)
	}
	bt.release(t, w.GetId())
	bt.ended(t, w.GetId())
}

// TestBrakeSpan: what the brake tells reads to the second under 10 min: frozen 1 min 30 s did read 2 min (W25).
func TestBrakeSpan(t *testing.T) {
	t.Parallel()
	for d, want := range map[time.Duration]string{
		32 * time.Second: "32 s", time.Minute: "1 min", 90*time.Second + 400*time.Millisecond: "1 min 30 s",
		56*time.Second + 600*time.Millisecond: "57 s", 41*time.Minute + 20*time.Second: "41 min",
	} {
		if got := span(d); got != want {
			t.Errorf("span(%v) = %q, want %q", d, got, want)
		}
	}
}

// TestBrakeDefaultFive: by default the brake freezes under 5 % of the machine's memory available (decision Q22 B),
// and thaws above 10 %.
func TestBrakeDefaultFive(t *testing.T) {
	t.Parallel()
	if machine.DefaultBrakeMemory != 5 {
		t.Fatalf("DefaultBrakeMemory = %d, want 5", machine.DefaultBrakeMemory)
	}
	b := DefaultBrake(machine.DefaultBrakeMemory)
	const total = 32 << 30
	at := func(availablePercent int) machine.Snapshot {
		return machine.Snapshot{MemoryTotal: total, MemoryAvailable: total / 100 * uint64(availablePercent)}
	}
	if b.short(at(6)) != "" || b.short(at(4)) == "" {
		t.Errorf("short at 6 %%: %q, at 4 %%: %q; want only 4 %% short", b.short(at(6)), b.short(at(4)))
	}
	if b.calm(at(9)) || !b.calm(at(11)) {
		t.Errorf("calm at 9 %%: %v, at 11 %%: %v; want only 11 %% calm", b.calm(at(9)), b.calm(at(11)))
	}
}

// TestBrakeSwapFull replays the machine of 03/12/2026 (L131, Q756 B): 30.5 GiB, its 15 GiB swap full. At the default
// 5 %, 7 % available freezes as soon as the swap is full, and so does 11 %, while 13 % does not; the swap free (half of
// it, or a tenth), or no swap at all, 7 % freezes nothing, as before. Calm needs 17 % with the swap full, 10 % otherwise.
// A threshold set above 12 % stays as it is.
func TestBrakeSwapFull(t *testing.T) {
	t.Parallel()
	b := DefaultBrake(machine.DefaultBrakeMemory)
	const total, swap = 30.5 * (1 << 30), 15 << 30
	at := func(availablePercent float64, swapFree uint64) machine.Snapshot {
		return machine.Snapshot{MemoryTotal: total, MemoryAvailable: uint64(total * availablePercent / 100),
			SwapTotal: swap, SwapFree: swapFree}
	}
	const full = 176 << 10 // what below read of it at 06:00 that day
	noSwap := at(7, 0)
	noSwap.SwapTotal = 0
	for _, tc := range []struct {
		name        string
		s           machine.Snapshot
		short, calm bool
	}{
		{"7 %, the swap full", at(7, full), true, false},
		{"11 %, the swap full", at(11, full), true, false},
		{"11 %, 9 % of the swap free", at(11, swap/100*9), true, false},
		{"13 %, the swap full", at(13, full), false, false},
		{"16 %, the swap full", at(16, full), false, false},
		{"18 %, the swap full", at(18, full), false, true},
		{"7 %, half the swap free", at(7, swap/2), false, false},
		{"7 %, 11 % of the swap free", at(7, swap/100*11), false, false},
		{"7 %, no swap", noSwap, false, false},
		{"11 %, half the swap free", at(11, swap/2), false, true},
		{"4 %, half the swap free", at(4, swap/2), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if short := b.short(tc.s) != ""; short != tc.short {
				t.Errorf("short = %v, want %v (%q)", short, tc.short, b.short(tc.s))
			}
			if calm := b.calm(tc.s); calm != tc.calm {
				t.Errorf("calm = %v, want %v", calm, tc.calm)
			}
		})
	}
	if got := b.short(at(7, full)); got != "7% of memory available (2.1 GiB), the swap full" {
		t.Errorf("short says %q", got)
	}
	if got := b.short(at(4, swap/2)); got != "4% of memory available (1.2 GiB)" {
		t.Errorf("short says %q with the swap free", got)
	}
	high := DefaultBrake(20)
	if high.short(at(19, full)) != "19% of memory available (5.8 GiB)" || high.short(at(21, full)) != "" ||
		high.calm(at(24, full)) || !high.calm(at(26, full)) {
		t.Errorf("a brake at 20 %% moved with the swap full: short at 19 %% %q, at 21 %% %q; calm at 24 %% %v, at 26 %% %v",
			high.short(at(19, full)), high.short(at(21, full)), high.calm(at(24, full)), high.calm(at(26, full)))
	}
}

// TestBrakeSwapFullFreezesEarlier: at the default 5 %, a worker that grows outside the gates runs on at 7 % available
// while the swap has room, and freezes at 7 % once the swap is full (03/12/2026, L131), its lead told why; the swap
// still full, 15 % available is not calm yet, and 20 % thaws it after a minute.
func TestBrakeSwapFullFreezesEarlier(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	bt := upBrake(t)
	bt.h.SetBrake(machine.DefaultBrakeMemory)
	wishID, _ := bt.wish(t, nativeFolder(t))
	w := bt.mustSpawn(t, wishID, "Jest", "wait", nil)
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	bt.hold(w.GetId(), 500)
	bt.step(t, time.Second)

	bt.hold(w.GetId(), 9000)
	bt.pressSwap(7, 50)
	for range 3 {
		bt.step(t, time.Second)
	}
	if st := bt.get(t, w.GetId()).GetStatus(); st != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Fatalf("7 %% available, half the swap free: %v, want RUNNING", st)
	}
	bt.pressSwap(7, 0)
	bt.step(t, time.Second)
	bt.step(t, time.Second)
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_PAUSED))
	bt.toldLines(t, w.GetCode()+" frozen by the memory brake: 7% of memory available (2.2 GiB), the swap full")

	bt.pressSwap(15, 0)
	for range 2 {
		bt.step(t, time.Minute)
	}
	if bt.frozen() != 1 {
		t.Fatalf("15 %% available, the swap full: %d frozen, want 1 (calm from 17 %%)", bt.frozen())
	}
	bt.pressSwap(20, 0)
	bt.step(t, time.Second)
	bt.step(t, time.Minute)
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	bt.toldLines(t, w.GetCode()+" thawed: the memory is calm again (20% available)")
	bt.release(t, w.GetId())
	bt.ended(t, w.GetId())
}

// TestBrakeSetAtOnce: a threshold the window sets (SetBrake) counts from the next pass: lowered to 5 %, 8 % available
// freezes nothing, 4 % does; set to 0, the brake is off and what it froze thaws, its lead told.
func TestBrakeSetAtOnce(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	bt := upBrake(t) // 10 %
	wishID, _ := bt.wish(t, nativeFolder(t))
	w := bt.mustSpawn(t, wishID, "Escaped", "wait", nil)
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	bt.hold(w.GetId(), 500)
	bt.step(t, time.Second)

	bt.h.SetBrake(5)
	bt.hold(w.GetId(), 1500)
	bt.press(8, 0)
	for range 3 {
		bt.step(t, time.Second)
	}
	if st := bt.get(t, w.GetId()).GetStatus(); st != planv1.TaskStatus_TASK_STATUS_RUNNING {
		t.Fatalf("8 %% available under a brake at 5 %%: %v, want RUNNING", st)
	}
	bt.press(4, 0)
	bt.step(t, time.Second)
	bt.step(t, time.Second)
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_PAUSED))
	bt.toldLines(t, w.GetCode()+" frozen by the memory brake")

	// Off, the memory still short: it thaws at the next pass, and no reading freezes it again.
	bt.h.SetBrake(0)
	bt.clock.set(bt.clock.now().Add(time.Second))
	bt.h.Wake()
	bt.until(t, w.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_RUNNING))
	bt.toldLines(t, w.GetCode()+" thawed: the memory brake is off")
	bt.clock.set(bt.clock.now().Add(time.Minute))
	bt.h.Wake()
	frozen := bt.frozen()
	if frozen != 0 {
		t.Errorf("the brake, off, still counts %d frozen", frozen)
	}
	bt.release(t, w.GetId())
	bt.ended(t, w.GetId())
}
