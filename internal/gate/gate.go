// Package gate grants the gates: named resources (code generation, the local stack, an end-to-end run, a paid model
// run), granted only while the machine is not under pressure and has the memory the command peaked at. It also admits
// each command a worker's Bash runs that neither reads nor edits (Request.Shared, djinn gate hook): shared with the
// other commands, it waits only for a machine out of pressure and the memory its measured peak needs. The cost of a
// command, not its gate's name, says how it passes (Q17 B): a light command under a gate's name shares it, as many at
// once as the machine holds; a command measured heavy (Heavy) holds its gate alone and goes one at a time, whatever its
// gate: it also waits for the heavy command another task runs. A lit ifrit, or a request that names no command, holds
// its gate alone too. Djinn's own requests to merge a task's
// work, settle a merge or check a push go first, the first come first; then the others, the first wish of the rank
// first (Q26), then the work of its first azima (Task.rank). A holder keeps its gate until it gives it back, its
// connection ends, its process ends or the timeout it asked for passes: none is taken back for a request that goes
// first, nor for holding long (G5 of L04); one held past 3 times its usual hold, or an hour unmeasured, is told to the
// lead (Tasks.HoldsLong): past AloneLimit, a hold alone or heavy is made shared and light, the
// holder running on, and the next in line passes (piste D of L127).
// A lit ifrit's gate has no timeout: it is held until the ifrit goes out or ends, at its out time at the latest (T51),
// and goes to no one first for it. A gate held outside a running worker takes a worker's slot.
// A task never waits for itself (Q684): a request that would wait, through a holder or the waiters ahead of it, for a
// gate its own task holds passes under that hold when it is the same gate, or when the hold runs the request (its
// process an ancestor of the asker); otherwise it is refused at once (RefusedError), saying which hold and what to do.
package gate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	machinev1 "github.com/empowill/djinn/gen/go/machine/v1"
	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/harness"
	"github.com/empowill/djinn/internal/logx"
	"github.com/empowill/djinn/internal/machine"
	"github.com/empowill/djinn/internal/render"
	"github.com/empowill/djinn/locales"
)

// Tasks is what the gates need from the tasks: to name a holder, to rank waiters by their wish and their azima, to know
// the tasks served first, to tell a task's events, whether a task's worker runs, which holds its gates in its own slot,
// and whether a task is a lit ifrit, which holds its gates until it goes out or ends. The harness is one.
type Tasks interface {
	Describe(ctx context.Context, taskID string) (string, error)
	Ranks(ctx context.Context, taskIDs []string) map[string]int
	// Places gives the position of each task's azima among the azimas of its wish (Task.rank), from 0; a task part of
	// no azima, or unknown, is not in the map.
	Places(ctx context.Context, taskIDs []string) map[string]int
	// Prior tells which of the tasks Djinn serves first (dispatch.Prior): urgent, for feedback, a correction, an
	// investigation…; their commands pass an alone command that waits for a declared gate. Unknown: not in the map.
	Prior(ctx context.Context, taskIDs []string) map[string]bool
	Note(taskID string, ev harness.Event)
	// Works tells whether the task's worker runs in a slot. The gates never call it with their lock held: the harness
	// asks them what a task holds (Held) with its own lock held, which Works takes.
	Works(taskID string) bool
	// HoldsLong tells the lead of the task's wish that its holder holds a gate long, line saying which and how long:
	// nothing is taken back. It must not call the gates back.
	HoldsLong(taskID, line string)
	// Ifrit tells whether the task is an ifrit lit now, and when it goes out unless the developer comes back (zero:
	// not known yet); once it no longer is, why says why: "went out: …", "ended". A task that is no ifrit is not lit,
	// and has no why. It must not call the gates back.
	Ifrit(ctx context.Context, taskID string) (lit bool, out time.Time, why string)
}

// Machine is what the gates need from the machine: its pressure, its memory, and the policy that judges them. The
// monitor is one.
type Machine interface {
	Snapshot() machine.Snapshot
	Policy() machine.Policy
}

// Costs gives what a command was measured to cost, in its project: the task's, else the one holding dir; zero when
// never measured. Ask counts a run of the command asked under the gate, whether it then runs to its end or not.
// Record counts a run Djinn measured itself: an admitted command, which no djinn gate run waits for.
// machine.Peaks is one.
type Costs interface {
	Cost(ctx context.Context, taskID, dir, command string) machine.Cost
	Ask(ctx context.Context, gate, taskID, dir, command string)
	Record(ctx context.Context, run *machinev1.CommandServiceRecordRequest)
}

// Log keeps the intervals of the gates: Add one released, Since those released after cutoff, the first released
// first. machine.Intervals keeps them in the store, for three months; without one, the last 2,000 stay in memory.
type Log interface {
	Add(ctx context.Context, iv *machinev1.GateInterval)
	Since(ctx context.Context, cutoff time.Time) []*machinev1.GateInterval
}

// memoryLog is the last 2,000 intervals, in memory: the Log of gates given none.
type memoryLog struct {
	mu  sync.Mutex
	ivs []*machinev1.GateInterval
}

func (m *memoryLog) Add(_ context.Context, iv *machinev1.GateInterval) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ivs = append(m.ivs, iv)
	if len(m.ivs) > 2000 {
		m.ivs = m.ivs[len(m.ivs)-2000:]
	}
}

func (m *memoryLog) Since(_ context.Context, cutoff time.Time) []*machinev1.GateInterval {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*machinev1.GateInterval
	for _, iv := range m.ivs {
		if iv.GetReleaseTime() == nil || iv.GetReleaseTime().AsTime().After(cutoff) {
			out = append(out, iv)
		}
	}
	return out
}

// Read reads what the process pid uses, with every process it started: machine.ReadWorker.
type Read func(pid int) (machine.Group, error)

// A hold that asked for no timeout is never taken back while its holder lives: past LongTimes its usual hold, the
// 95th percentile of its command's measured holds, but never before MinLongHold, or past UnmeasuredLong when its
// command was never measured, its task's lead is told (Tasks.HoldsLong).
const (
	LongTimes      = 3
	MinLongHold    = 10 * time.Minute
	UnmeasuredLong = time.Hour
)

// MemoryWait is the longest a command waits for the memory its peak needs: past it, it is admitted all the same, and
// its worker is told why. A peak learned wrong, or a machine that never frees enough, never holds a worker for good
// (W139). On macOS, it bounds the wait of a heavy command at warning memory pressure (Policy.Warned) the same way.
const MemoryWait = 5 * time.Minute

// Commands is the name the admissions of the workers' commands go by (Request.Shared): in Held, Waiting, a task's
// events and the intervals of the gates.
const Commands = harness.AdmissionGate

// A command is heavy when it was measured past DefaultHeavyMemory of peak memory or DefaultHeavyCPU of CPU time,
// unless Heavy says otherwise (the window's settings).
const (
	DefaultHeavyMemory = 2 << 30
	DefaultHeavyCPU    = time.Minute
)

// DefaultAloneLimit is how long a holder keeps its gate alone, or the heavy turn, before it is made shared (AloneLimit,
// piste D of L127, Q773 A): the next in line passes, the holder runs on. Twice the longest legitimate hold measured
// (a push check's test suite, 8 to 13 minutes under load), a fraction of the worst case it bounds (W606's 2-hour bench
// that held stack@dolmen and the heavy turn on 2/12).
const DefaultAloneLimit = 30 * time.Minute

// Gates grants the gates. Its zero value is not usable: New makes one.
type Gates struct {
	machine Machine                             // nil: never under pressure, its memory unknown
	costs   Costs                               // nil: no command measured
	tasks   Tasks                               // nil: holders outside any task only
	tick    time.Duration                       // how often a waiter looks at the machine again, and a holder's process is looked at
	findBy  time.Duration                       // how long an admission looks for its command's process (Request.Find)
	every   time.Duration                       // how often a holder's process is read (Measure)
	read    Read                                // nil: holders not measured
	freed   func()                              // called when a gate is given or taken back (Freed)
	heavy   machine.Cost                        // a command measured past either is heavy (Heavy)
	alone   time.Duration                       // how long a gate is held alone, or the heavy turn, before it is shared (AloneLimit)
	minLong time.Duration                       // MinLongHold; tests shorten it
	noLong  time.Duration                       // UnmeasuredLong; tests shorten it
	memWait time.Duration                       // MemoryWait; tests shorten it
	granted func() time.Time                    // the time of a grant; nil: now (tests fix it)
	track   func(pid int, taskID string) func() // told of a worker's command holding a gate (Track); nil: none
	within  func(pid, ancestor int) bool        // whether ancestor runs pid, at any depth: machine.Within; tests fake it
	lang    string                              // the language of the reasons a person reads (Share's refusals)

	projectResolver func(taskID, dir string) string
	declared        func(taskID, dir string) Declared // the gates a project declares (Declare); nil: none
	log             Log                               // the intervals of the gates (Keep)

	mu     sync.Mutex
	held   map[string]*waiter // the gates held alone, by name
	shared map[*waiter]bool   // the gates held shared: the admissions, and the light commands under a gate's name
	queue  []*waiter          // in arrival order
	seq    int
}

// waiter is a holder of a gate, or one that waits for it.
type waiter struct {
	name, taskID, who, what string
	dir, project            string
	peak                    uint64                            // the command's highest measured peak memory; 0 when never measured
	shared                  bool                              // held with others: an admission, or a light command under a gate's name
	admission               bool                              // an admission (Request.Shared): it goes by Commands, its process found (Find)
	heavy                   bool                              // the command was measured heavy: it goes one at a time (Heavy)
	exclusive               bool                              // held alone under a gate its project declares: it waits for those that share it too
	opened                  time.Time                         // when djinn gate share made its hold alone shared, keeping its place (Share); zero: never; guarded by Gates.mu
	demoted                 time.Time                         // when its hold alone, or its heavy turn, passed AloneLimit and was shared (demote); zero: never; guarded by Gates.mu
	unverified              bool                              // shared on the pid its call named, which Djinn could not check (Share); guarded by Gates.mu
	label                   string                            // how a reason names the declared gate it is for, "stack (dolmen, .agents/djinn.yaml)"; "" for another
	find                    func(skip func(pid int) bool) int // finds the admitted command's process (Request.Find)
	lost                    bool                              // no process of its command was found; guarded by Gates.mu
	pid                     int                               // the holder's process; 0 when unknown
	caller                  int                               // the process that asked (Request.Caller); 0 when unknown
	under                   string                            // the hold of its own task it passed under, "W1: task run-back holds stack@dolmen"; "" for none; guarded by Gates.mu
	underNote               string                            // what its task's events say of under, in Gates.lang; guarded by Gates.mu
	refusal                 string                            // why it was refused rather than wait for its own task; guarded by Gates.mu
	refused                 chan struct{}                     // closed when it is refused (RefusedError)
	first                   bool                              // Djinn's request for a merge or a push: it goes before the others (Request.First)
	ifrit                   bool                              // taken for a lit ifrit: held until it goes out or ends, with no timeout unless asked
	timeout                 time.Duration                     // the timeout it asked for (Request.Timeout); 0: none
	long                    time.Duration                     // how long it holds before its task's lead is told (LongTimes); 0: never
	usual                   time.Duration                     // its command's usual hold, the 95th percentile measured; 0: never measured
	timed                   bool                              // the holder asked for its timeout (Request.Timeout)
	seq                     int
	asked                   time.Time               // when the gate was requested
	since, until            time.Time               // when it was granted, and when it is taken back at the latest; guarded by Gates.mu (since is set once, at the grant, before granted closes: keep and give read it bare)
	out                     time.Time               // when the ifrit holding it goes out unless the developer comes back; zero: not known
	granted                 chan struct{}           // closed when the gate is granted
	changed                 chan struct{}           // the cause to wait changed
	done                    chan struct{}           // closed when the gate is given or taken back
	why, cause              string                  // guarded by Gates.mu
	stints                  []stint                 // each reason it waited for, in turn (Waited); guarded by Gates.mu
	waitCause               machinev1.GateWaitCause // what it waited for last; guarded by Gates.mu
	unmeasured              bool                    // its command had no measured cost of its own when it asked
	memory                  time.Time               // when it first waited for the memory; guarded by Gates.mu
	forced                  string                  // why it was granted past MemoryWait, "" when it was not; guarded by Gates.mu
	forcedNote              string                  // what its task's events say of forced, in Gates.lang; guarded by Gates.mu
	back                    string                  // why Djinn took the gate back; guarded by Gates.mu
	leaving                 bool                    // given or taken back, its task being told; guarded by Gates.mu
	use                     *planv1.Resources
	cpu                     time.Duration // the holder's CPU time at the last reading
	read                    time.Time     // when it was last read
	reads                   int           // how many times it was read
}

// New returns the gates of machine m (nil: never under pressure, its memory unknown), the commands' measured costs
// being costs (nil: none measured), the holders' tasks being tasks (nil: none known).
func New(m Machine, costs Costs, tasks Tasks) *Gates {
	return &Gates{
		machine: m, costs: costs, tasks: tasks, tick: time.Second, findBy: 3 * time.Second, held: map[string]*waiter{},
		shared: map[*waiter]bool{}, minLong: MinLongHold, noLong: UnmeasuredLong, memWait: MemoryWait,
		log: &memoryLog{}, alone: DefaultAloneLimit,
		heavy:  machine.Cost{Peak: DefaultHeavyMemory, CPU: DefaultHeavyCPU},
		within: machine.Within, lang: render.SystemLanguage(),
	}
}

// Heavy sets when a command is heavy: measured past memory bytes of peak memory, or cpu of CPU time; 0 keeps the
// default of either. djinn up reads them in the window's settings.
func (g *Gates) Heavy(memory uint64, cpu time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if memory > 0 {
		g.heavy.Peak = memory
	}
	if cpu > 0 {
		g.heavy.CPU = cpu
	}
}

// AloneLimit sets how long a holder keeps its gate alone, or the heavy turn, before Djinn makes it shared; 0 keeps
// DefaultAloneLimit. djinn up reads it in the window's settings.
func (g *Gates) AloneLimit(d time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if d > 0 {
		g.alone = d
	}
}

// heavyCost says whether a command that cost c is heavy. The caller holds g.mu.
func (g *Gates) heavyCost(c machine.Cost) bool {
	return c.Peak >= g.heavy.Peak || c.CPU >= g.heavy.CPU && c.CPU > 0
}

// Keep keeps the intervals of the gates in log: djinn up gives machine.Intervals, which keeps them in the store.
func (g *Gates) Keep(log Log) { g.log = log }

// Measure reads, every interval, what each holder whose process is known uses, with read: djinn up gives
// machine.ReadWorker, where the system lets it measure (machine.NotMeasured).
func (g *Gates) Measure(every time.Duration, read Read) { g.every, g.read = every, read }

// Freed calls f each time a gate is given or taken back: a slot may have freed. djinn up wakes the scheduler.
func (g *Gates) Freed(f func()) { g.freed = f }

// Track calls f with the process of each worker's command that holds a gate, djinn gate run, and its task, as it
// takes it; what f returns is called once the gate is given back. djinn up records them: none outlives it (W514).
func (g *Gates) Track(f func(pid int, taskID string) func()) { g.track = f }

// tracked tells the tracker of the holder pid of the task taskID; what it returns is called once the gate is given back.
func (g *Gates) tracked(pid int, taskID string) func() {
	if g.track == nil || pid <= 0 || taskID == "" {
		return func() {}
	}
	return g.track(pid, taskID)
}

// ProjectResolver sets the function that resolves a task and directory to a project name.
func (g *Gates) ProjectResolver(fn func(taskID, dir string) string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.projectResolver = fn
}

// Request is what a holder asks a gate for.
type Request struct {
	Name string
	// TaskID, when not empty, is the task the gate is taken for: its events say when it waits, takes and gives the
	// gate back.
	TaskID string
	// What says what the holder runs, in the folder Dir: a command measured in its project waits until the machine
	// has the memory it peaked at.
	What, Dir string
	// PID is the holder's process, 0 when unknown: it is measured while it holds the gate, and the gate goes back
	// once it ends.
	PID int
	// Timeout is how long the gate may be held: Djinn takes it back after that. 0: none, the gate held as long as its
	// holder lives, its task's lead told when it holds long (LongTimes); a lit ifrit holds its gates until it goes out
	// or ends.
	Timeout time.Duration
	// First tells that Djinn takes the gate to merge a task's work into its branch (its wish's or its azima's), to
	// settle such a merge, or to check a push: it blocks what comes after the task, so it goes before every other
	// request, the first come first, and never waits for one that came after it (Q26).
	First bool
	// Shared asks an admission rather than a gate, for the command a worker's Bash runs (djinn gate hook): Name is
	// left out, the admission goes by Commands. It waits only for a machine out of pressure and the memory its
	// measured peak needs, in the gates' order, and is held by as many as it admits; a command measured heavy waits
	// for the heavy command of another task. It needs PID or Find: the admission is held until that process ends.
	// A gate's name asked for a light command (What, not measured heavy) is shared the same way, without being asked:
	// it waits only for one that holds its name alone (a heavy command, a lit ifrit) and a merge that goes first.
	// A command a pattern of its project's gates names goes by that gate instead, name@project, alone or shared as
	// the pattern says (Declare).
	Shared bool
	// Beside tells that the command only reads what its gate guards (djinn gate run --beside): it shares the gate,
	// heavy or not, unless an alone pattern of its project names it. Without it, a command no pattern names holds a
	// declared gate alone.
	Beside bool
	// Find, when PID is 0, finds the process of the admitted command, leaving out those skip says, once it starts:
	// 0 while it is not found. The admission is given back when no process is found within a few seconds: its
	// command ran too short to be found, or did not run.
	Find func(skip func(pid int) bool) int
	// Caller is the process that asks, when known; PID when 0: djinn gate run's own, the agent whose Bash runs the
	// admitted command. A gate its task holds by Caller or by one of its ancestors runs the request: it never waits for
	// that hold, even through the waiters ahead of it (Q684).
	Caller int
}

// RefusedError is the error of a request Djinn refuses at once rather than have it wait for a gate its own task holds,
// through another gate or the waiters ahead of it (Q684): the task would wait for itself. Reason names the hold, the
// command that holds it and what to do.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// stint is a reason a waiter waited for, from when: the reason without the time its holder had held, which a
// waiter told once goes stale as it waits on (W174).
type stint struct {
	text string
	kind machinev1.GateWaitCause
	from time.Time
}

// Hold is a gate held.
type Hold struct {
	g    *Gates
	w    *waiter
	once sync.Once
}

// Give gives the gate back; calling it again, or once Djinn took it back, does nothing.
func (h *Hold) Give() { h.once.Do(func() { h.g.give(h.w, "", nil) }) }

// Done is closed once the gate is no longer held: given back, or taken back (TakenBack says why).
func (h *Hold) Done() <-chan struct{} { return h.w.done }

// Waited says what the holder waited for before the gate was granted, each reason in turn with how long it waited
// for it, its gate's label first: "stack (dolmen, .agents/djinn.yaml): behind W2: docker build ., which waits to hold
// it alone, shared by W1: task recette (10s), then held by W2: docker build . (11s)". "" when it did not wait.
func (h *Hold) Waited() string {
	h.g.mu.Lock()
	defer h.g.mu.Unlock()
	return h.w.waited()
}

// waited is Hold.Waited. The caller holds g.mu.
func (w *waiter) waited() string {
	if len(w.stints) == 0 && w.forced == "" && w.under == "" {
		return ""
	}
	parts := make([]string, 0, len(w.stints))
	for i, s := range w.stints {
		end := w.since
		if i+1 < len(w.stints) {
			end = w.stints[i+1].from
		}
		if i == len(w.stints)-1 && w.forced != "" && s.kind == machinev1.GateWaitCause_GATE_WAIT_CAUSE_MEMORY {
			break // forced says how long it waited for the memory, and why.
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", s.text, max(end.Sub(s.from), 0).Round(time.Second)))
	}
	if w.forced != "" {
		parts = append(parts, w.forced)
	}
	if w.under != "" {
		parts = append(parts, "passed under its own task's hold: "+w.under)
	}
	if n := len(parts); n > maxStints {
		parts = slices.Concat(parts[:2], []string{fmt.Sprintf("%d more", n-4)}, parts[n-2:])
	}
	text := strings.Join(parts, ", then ")
	if w.label != "" {
		text = w.label + ": " + text
	}
	return text
}

// maxStints is how many reasons Waited names at most: past them, the first two and the last two, and how many between.
const maxStints = 5

// TakenBack says why Djinn took the gate back before its holder gave it: its process ended, it held it past its
// timeout, or its ifrit went out or ended; "" when it did not.
func (h *Hold) TakenBack() string {
	h.g.mu.Lock()
	defer h.g.mu.Unlock()
	return h.w.back
}

// Name is a gate's name as Djinn keeps it: names ignore case.
func Name(s string) string { return strings.ToLower(s) }

// Take waits until the gate is granted, and returns it held. waiting is called each time the reason to wait
// changes. Take fails when ctx ends first.
func (g *Gates) Take(ctx context.Context, r Request, waiting func(why string)) (*Hold, error) {
	name, taskID, what := Name(r.Name), r.TaskID, r.What
	if r.Shared {
		if r.PID <= 0 && r.Find == nil {
			return nil, errors.New("an admission needs the process of its command")
		}
		name = Commands
	}
	timeout := max(r.Timeout, 0)
	who := "a holder outside any task"
	if taskID != "" {
		if g.tasks == nil {
			return nil, errors.New("no task is known here")
		}
		var err error
		if who, err = g.tasks.Describe(ctx, taskID); err != nil {
			return nil, err
		}
	}
	// A lit ifrit's own gates, not Djinn's merges of its work: held until it goes out or ends.
	var ifrit bool
	var out time.Time
	if taskID != "" && !r.First && !r.Shared {
		ifrit, out, _ = g.tasks.Ifrit(ctx, taskID)
	}
	var cost machine.Cost
	if what != "" {
		who += ": " + what
		if g.costs != nil {
			cost = g.costs.Cost(ctx, taskID, r.Dir, what)
		}
	}
	g.mu.Lock()
	g.seq++
	heavy := g.heavyCost(cost)
	// A light command shares its gate's name (Q17 B), and so does one said beside (djinn gate run --beside): only a
	// heavy one, a lit ifrit's server, or a holder that says not what it runs holds it alone.
	shared := r.Shared || (what != "" && !heavy || r.Beside) && !ifrit
	g.mu.Unlock()
	// A gate the project declares: name@project, alone or shared as its patterns say, alone when none names the command
	// and it is not said beside; an ifrit's serve holds it alone.
	full, alone, label, declared := g.declaredGate(Request{
		TaskID: taskID, What: what, Dir: r.Dir, First: r.First, Shared: r.Shared, Beside: r.Beside,
	}, name)
	if declared {
		name, shared = full, !alone && !ifrit
	}
	if what != "" && g.costs != nil {
		g.costs.Ask(ctx, name, taskID, r.Dir, what)
	}
	g.mu.Lock()
	var proj string
	if g.projectResolver != nil {
		proj = g.projectResolver(taskID, r.Dir)
	}
	long, usual := g.noLong, time.Duration(0)
	if cost.Held > 0 && cost.Head == "" {
		long, usual = max(LongTimes*cost.Held, g.minLong), cost.Held
	}
	if timeout > 0 || ifrit {
		long = 0 // Taken back at its timeout, or once its ifrit goes out.
	}
	w := &waiter{
		name: name, taskID: taskID, who: who, what: what, dir: r.Dir, project: proj, peak: cost.Peak, pid: r.PID, first: r.First,
		shared: shared, admission: r.Shared, heavy: heavy, exclusive: declared && !shared, label: label, find: r.Find, unmeasured: what != "" && (cost.Peak == 0 && cost.CPU == 0 || cost.Head != ""),
		waitCause: machinev1.GateWaitCause_GATE_WAIT_CAUSE_NONE,
		ifrit:     ifrit, out: out, timeout: timeout, long: long, usual: usual, timed: timeout > 0, seq: g.seq,
		asked: time.Now(), caller: cmp.Or(r.Caller, r.PID),
		granted: make(chan struct{}), changed: make(chan struct{}, 1), done: make(chan struct{}), refused: make(chan struct{}),
	}
	g.queue = append(g.queue, w)
	g.mu.Unlock()
	g.note(w, locales.T(g.lang, "gate.note_asked", nil))

	tick := time.NewTicker(g.tick)
	defer tick.Stop()
	said := ""
	for {
		g.pass(ctx)
		select {
		case <-w.granted:
			g.mu.Lock()
			forced, forcedNote, underNote := w.forced, w.forcedNote, w.underNote
			g.mu.Unlock()
			if forced != "" {
				g.note(w, forcedNote)
				if waiting != nil {
					waiting(forced)
				}
			}
			if underNote != "" {
				g.note(w, underNote)
			}
			g.note(w, locales.T(g.lang, "gate.note_taken", nil))
			go g.keep(context.WithoutCancel(ctx), w) // It follows the hold, not the call that asked for it.
			return &Hold{g: g, w: w}, nil
		case <-w.refused:
			g.mu.Lock()
			why := w.refusal
			g.mu.Unlock()
			g.note(w, locales.T(g.lang, "gate.note_refused", map[string]string{"why": why}))
			return nil, &RefusedError{Reason: why}
		case <-w.changed:
			g.mu.Lock()
			why := w.why
			g.mu.Unlock()
			if why != said && why != "" {
				said = why
				g.note(w, locales.T(g.lang, "gate.note_waiting", map[string]string{"why": why}))
				if waiting != nil {
					waiting(why)
				}
			}
		case <-tick.C:
		case <-ctx.Done():
			g.mu.Lock()
			if g.held[name] == w {
				// Granted as the caller left: give it back at once.
				delete(g.held, name)
			}
			delete(g.shared, w) // Likewise for one held shared.
			g.queue = slices.DeleteFunc(g.queue, func(o *waiter) bool { return o == w })
			g.mu.Unlock()
			g.pass(context.WithoutCancel(ctx))
			return nil, ctx.Err()
		}
	}
}

// give gives the gate back, or, with the key of why, takes it back saying why, and grants it to the next waiter. Its
// task is told before the gate frees: no waiter, whose own pass grants it, takes it before then. Its task's events say
// why in the developer's language, TakenBack in English.
func (g *Gates) give(w *waiter, key string, params map[string]string) {
	g.mu.Lock()
	if !g.holds(w) || w.leaving {
		g.mu.Unlock()
		return // Given or taken back already.
	}
	w.leaving = true
	g.mu.Unlock()
	why := ""
	switch {
	case key != "":
		why = locales.T(locales.Source, key, params)
		g.note(w, locales.T(g.lang, "gate.note_taken_back", map[string]string{"why": locales.T(g.lang, key, params)}))
	case w.lost:
		g.note(w, locales.T(g.lang, "gate.note_given_back_lost", nil))
	default:
		g.note(w, locales.T(g.lang, "gate.note_given_back",
			map[string]string{"held": time.Since(w.since).Round(time.Second).String()}))
	}
	outside := g.outside(w.taskID)
	g.mu.Lock()
	if g.held[w.name] == w {
		delete(g.held, w.name)
	}
	delete(g.shared, w)
	w.back = why
	close(w.done)
	run := g.measured(w, why)
	var iv *machinev1.GateInterval
	if !w.since.IsZero() {
		iv = g.interval(w, outside)
		iv.ReleaseTime = timestamppb.Now()
	}
	g.mu.Unlock()
	if iv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		g.log.Add(ctx, iv)
		cancel()
	}
	if run != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		g.costs.Record(ctx, run)
		cancel()
	}
	g.pass(context.Background())
	if g.freed != nil {
		g.freed()
	}
}

// holds says whether w holds its gate or its admission now. The caller holds g.mu.
func (g *Gates) holds(w *waiter) bool {
	if w.shared {
		return g.shared[w]
	}
	return g.held[w.name] == w
}

// Shown says whether the interval iv goes in the series of the gates unless all the admissions are asked for: every
// gate, shared or held alone, and an admission only when it waited a second or more or its command is heavy; the many
// that pass at once would hide the gates from the Hourglass's frieze. Every interval is kept all the same (Log).
func Shown(iv *machinev1.GateInterval) bool {
	return iv.GetMode() != machinev1.GateMode_GATE_MODE_SHARED || iv.GetGate() != Commands || iv.GetHeavy() ||
		iv.GetGrantTime().AsTime().Sub(iv.GetAskedTime().AsTime()) >= time.Second
}

// interval is the hold w as the intervals of the gates keep it, not released yet; outside says whether it was held
// outside a running worker. The caller holds g.mu.
func (g *Gates) interval(w *waiter, outside bool) *machinev1.GateInterval {
	project := w.project
	if project == "" && g.projectResolver != nil {
		project = g.projectResolver(w.taskID, w.dir)
	}
	mode := machinev1.GateMode_GATE_MODE_EXCLUSIVE
	if w.shared {
		mode = machinev1.GateMode_GATE_MODE_SHARED
	}
	iv := &machinev1.GateInterval{
		Gate: w.name, Command: w.what, Project: project, TaskId: w.taskID,
		AskedTime: timestamppb.New(w.asked), GrantTime: timestamppb.New(w.since),
		// What it waited for, each holder in turn with its own time, as djinn gate hook reads it: not the last reason as
		// the waiter was told it, its holder's time frozen when the cause changed ("held by W2 …, for 0s", W175).
		Mode: mode, Heavy: w.heavy, WaitCause: w.waitCause, WaitReason: w.waited(),
		PeakMemoryBytes: w.use.GetPeakMemoryBytes(), Unmeasured: w.unmeasured, Outside: outside && (!w.shared || w.heavy),
	}
	if from := later(w.opened, w.demoted); !from.IsZero() {
		// Shared by djinn gate share, or past AloneLimit: its time alone was kept then (Share, demote); this one starts
		// there, with no wait.
		iv.AskedTime, iv.GrantTime = timestamppb.New(from), timestamppb.New(from)
		iv.WaitCause, iv.WaitReason = machinev1.GateWaitCause_GATE_WAIT_CAUSE_NONE, ""
	}
	return iv
}

// measured is the run of an admission given back as its command ended, as Djinn read it, to count in what the
// command costs; nil when there is none to count: a gate, shared or not (djinn gate run counts its own), an admission taken back, or
// one whose command ended before a reading after the first (its shell is read each second for its first readings,
// readEvery, then every few seconds: a command under a second goes unmeasured). Its peak is the highest reading, not
// the kernel's: the shell is the agent's child, not Djinn's, and no wait4 gives Djinn its rusage. The caller holds
// g.mu.
func (g *Gates) measured(w *waiter, why string) *machinev1.CommandServiceRecordRequest {
	if !w.admission || why != "" || g.costs == nil || w.what == "" || w.reads < 2 || w.since.IsZero() {
		return nil
	}
	held := time.Since(w.since)
	return &machinev1.CommandServiceRecordRequest{
		TaskId: w.taskID, Directory: w.dir, Command: w.what, CpuSeconds: w.cpu.Seconds(), Seconds: held.Seconds(),
		PeakMemoryBytes: w.use.GetPeakMemoryBytes(), ExitCode: -1, WaitSeconds: w.since.Sub(w.asked).Seconds(),
		HeldSeconds: held.Seconds(), Gate: w.name,
	}
}

// keep follows a holder while it holds its gate: it reads what its process uses, and takes the gate back once that
// process ends or the timeout it asked for passes. A gate is never taken back from a holder that lives for holding it
// long: past w.long its task's lead is told, once. A lit ifrit's gate has no timeout of its own: it follows the
// ifrit's out time, pushed back by each action of the developer, and is taken back once the ifrit goes out or ends.
func (g *Gates) keep(ctx context.Context, w *waiter) {
	defer logx.Crash("gate keep", "gate", w.name, "task", w.taskID)
	tick := time.NewTicker(g.tick)
	defer tick.Stop()
	var limit, long, alone <-chan time.Time
	g.mu.Lock()
	// Read under g.mu: djinn gate share may share the hold as soon as Take returns (Share, PR #74).
	aloneFor, bounded := g.alone, !w.ifrit && (!w.shared || w.heavy)
	g.mu.Unlock()
	if bounded && aloneFor > 0 {
		// A lit ifrit holds its gates alone until it goes out (T51): its out time bounds it, not this.
		timer := time.NewTimer(time.Until(w.since.Add(aloneFor)))
		defer timer.Stop()
		alone = timer.C
	}
	if w.timed {
		timer := time.NewTimer(time.Until(w.since.Add(w.timeout)))
		defer timer.Stop()
		limit = timer.C
	}
	if w.long > 0 {
		timer := time.NewTimer(time.Until(w.since.Add(w.long)))
		defer timer.Stop()
		long = timer.C
	}
	g.measure(w)
	if w.pid == 0 && w.find != nil && !g.found(w) {
		return
	}
	for {
		select {
		case <-w.done:
			return
		case <-limit:
			g.give(w, "gate.back_timeout", map[string]string{"timeout": w.timeout.String()})
			return
		case <-long:
			g.holdsLong(w)
		case <-alone:
			g.demote(w, aloneFor)
		case <-tick.C:
			if w.pid != 0 && !alive(w.pid) {
				if w.admission {
					g.give(w, "", nil) // Its command ended: an admission lasts that long.
				} else {
					g.give(w, "gate.back_process_ended", map[string]string{"pid": strconv.Itoa(w.pid)})
				}
				return
			}
			if w.ifrit {
				lit, out, why := g.tasks.Ifrit(ctx, w.taskID)
				if !lit {
					if why == "" || why == "ended" {
						g.give(w, "gate.back_ifrit_ended", nil)
					} else {
						g.give(w, "gate.back_ifrit", map[string]string{"why": why}) // The harness's why, in English.
					}
					return
				}
				g.mu.Lock()
				w.out = out
				w.until = w.latest()
				g.mu.Unlock()
			}
			if time.Since(w.read) >= g.readEvery(w) {
				g.measure(w)
			}
		}
	}
}

// fastReads is how many first readings of a holder come each tick rather than each Measure interval: a command of a
// few seconds is read twice or more, which its cost needs (measured); one that lasts reads every interval after.
const fastReads = 5

// readEvery is how often the holder w is read now: each tick for its first fastReads readings, then each interval.
func (g *Gates) readEvery(w *waiter) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	if w.reads < fastReads {
		return min(g.every, g.tick)
	}
	return g.every
}

// demote makes the hold w, alone or heavy past limit, shared and light (piste D of L127, Q773 A): the next in line
// passes, as for a hold djinn gate share opened, but one that waits to hold the gate alone no longer waits for it
// (sharer). Nothing is taken back and the holder runs on: its process is not touched. Its task's events, its lead and
// the log say who passed the limit and by how much.
func (g *Gates) demote(w *waiter, limit time.Duration) {
	outside := g.outside(w.taskID) // Read without g.mu, as give and Share do.
	g.mu.Lock()
	if !g.holds(w) || w.leaving || w.shared && !w.heavy || !w.demoted.IsZero() {
		g.mu.Unlock()
		return // Given back, or shared by djinn gate share, meanwhile.
	}
	// Its time alone, or heavy, is kept now, as a hold given back; the rest, shared and light, once it is (interval).
	before := g.interval(w, outside)
	now := time.Now()
	before.ReleaseTime = timestamppb.New(now)
	heavy := w.heavy
	held := rounded(now.Sub(w.since))
	g.mu.Unlock()
	lctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	g.log.Add(lctx, before)
	cancel()
	what := "held alone"
	if heavy {
		what = "held alone as a heavy command"
	}
	over := rounded(max(held-limit, 0))
	// In English: the keys of the gates' notes live in locales/, which W1766 rewrites meanwhile.
	g.note(w, fmt.Sprintf("%s for %s, %s past the limit of %s: now shared, the next in line passes; the command runs on",
		what, held, over, limit))
	logx.L().Warn("a gate held alone past its limit is now shared", "gate", w.name, "holder", w.who, "task", w.taskID,
		"held", held, "limit", limit, "over", over, "heavy", heavy)
	if w.taskID != "" && g.tasks != nil {
		g.tasks.HoldsLong(w.taskID, fmt.Sprintf("Djinn: %s %s gate %s for %s, past the limit of %s: the gate is now "+
			"shared, the next in line passes; the command runs on.", w.who, what, w.name, held, limit))
	}
	g.mu.Lock()
	if !g.holds(w) || w.leaving || w.shared && !w.heavy || !w.demoted.IsZero() {
		g.mu.Unlock()
		return
	}
	if g.held[w.name] == w {
		delete(g.held, w.name)
	}
	w.shared, w.exclusive, w.heavy, w.demoted = true, false, false, now
	g.shared[w] = true
	g.mu.Unlock()
	g.pass(context.Background())
	if g.freed != nil {
		g.freed()
	}
}

// later is the later of a and b.
func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// holdsLong tells w's task, and its lead, that w holds its gate long; a holder outside any task is logged. Nothing is
// taken back.
func (g *Gates) holdsLong(w *waiter) {
	held := rounded(time.Since(w.since))
	usual := "its command never measured"
	note := locales.T(g.lang, "gate.note_held_long_unmeasured", map[string]string{"held": held.String()})
	if w.usual > 0 {
		usual = fmt.Sprintf("past %d times its usual hold of %s", LongTimes, rounded(w.usual))
		note = locales.T(g.lang, "gate.note_held_long",
			map[string]string{"held": held.String(), "times": strconv.Itoa(LongTimes), "usual": rounded(w.usual).String()})
	}
	g.note(w, note)
	if w.taskID == "" || g.tasks == nil {
		logx.L().Warn("a gate held long", "gate", w.name, "holder", w.who, "held", held)
		return
	}
	what := "gate " + w.name
	if w.admission {
		what = "its admitted command"
	}
	line := fmt.Sprintf("Djinn: %s has held %s for %s, %s; nothing is taken back: see whether it hangs.",
		w.who, what, held, usual)
	g.tasks.HoldsLong(w.taskID, line)
}

// rounded is d to the second, to the millisecond under a second.
func rounded(d time.Duration) time.Duration {
	if d < time.Second {
		return d.Round(time.Millisecond)
	}
	return d.Round(time.Second)
}

// found looks for the process of the admitted command w for findBy, often: a command of a second is found before it
// ends. It says whether it found it; when it did not, the admission is given back.
func (g *Gates) found(w *waiter) bool {
	every := min(g.tick, 100*time.Millisecond)
	tick := time.NewTicker(every)
	defer tick.Stop()
	deadline := time.Now().Add(g.findBy)
	for {
		pid := w.find(func(pid int) bool {
			g.mu.Lock()
			defer g.mu.Unlock()
			for h := range g.shared {
				if h.pid == pid {
					return true // Another admission's command.
				}
			}
			for _, h := range g.held {
				if h.pid == pid {
					return true // One that holds a declared gate alone.
				}
			}
			return false
		})
		if pid > 0 {
			g.mu.Lock()
			w.pid = pid
			g.mu.Unlock()
			g.measure(w)
			return true
		}
		if time.Now().After(deadline) {
			g.mu.Lock()
			w.lost = true
			g.mu.Unlock()
			g.give(w, "", nil)
			return false
		}
		select {
		case <-w.done:
			return false
		case <-tick.C:
		}
	}
}

// latest is when the holder gives its gate back at the latest: the end of the timeout it asked for, zero when none;
// for a lit ifrit, its out time, or the timeout it asked for if sooner, zero when neither is known. The caller holds
// g.mu, or w is not granted yet.
func (w *waiter) latest() time.Time {
	var end time.Time
	if w.timed {
		end = w.since.Add(w.timeout)
	}
	if !w.ifrit {
		return end
	}
	if w.timed && (w.out.IsZero() || end.Before(w.out)) {
		return end
	}
	return w.out
}

// measure reads what the holder's process uses, and keeps it with its peaks.
func (g *Gates) measure(w *waiter) {
	if g.read == nil || w.pid == 0 {
		return
	}
	got, err := g.read(w.pid)
	now := time.Now()
	if err != nil || got.Processes == 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	var cpu float64
	if d := now.Sub(w.read); !w.read.IsZero() && d > 0 && got.CPU >= w.cpu {
		cpu = math.Round(float64(got.CPU-w.cpu)/float64(d)*1000) / 10
	}
	w.cpu, w.read = got.CPU, now
	w.reads++
	w.use = &planv1.Resources{
		CpuPercent: cpu, MemoryBytes: got.Memory, Processes: int32(got.Processes),
		PeakCpuPercent: max(w.use.GetPeakCpuPercent(), cpu), PeakMemoryBytes: max(w.use.GetPeakMemoryBytes(), got.Memory),
		ReadTime: timestamppb.New(now),
	}
}

// outside says whether a holder holds its gate outside a running worker: then the gate takes a slot of its own.
// The caller does not hold g.mu: the tasks have their own lock.
func (g *Gates) outside(taskID string) bool {
	return taskID == "" || g.tasks == nil || !g.tasks.Works(taskID)
}

// Outside counts the gates held outside any running worker, by a person's terminal, a lead, a script or Djinn's
// merges and pushes, and of them the merges' and pushes' (Request.First): each takes a worker's slot, so no new worker
// starts on it while it is held. A worker's gate is in the worker's own slot. A gate held shared, an admission or a
// light command under a gate's name, takes no slot (G9 of L04): only one held alone does, and a heavy admission.
func (g *Gates) Outside() (n, merges int) {
	g.mu.Lock()
	holders := make([]*waiter, 0, len(g.held))
	for _, h := range g.held {
		holders = append(holders, h)
	}
	for h := range g.shared {
		if h.heavy {
			holders = append(holders, h)
		}
	}
	g.mu.Unlock()
	for _, h := range holders {
		if g.outside(h.taskID) {
			n++
			if h.first {
				merges++
			}
		}
	}
	return n, merges
}

// pass grants each free gate to its first waiter, unless the machine is under pressure or lacks the memory the
// waiter's command peaked at; it tells every other waiter why it waits. Djinn's merges and pushes come first, the
// first come first; then the others, the first wish of the rank first, then the first azima of its rank, then the first
// come. A waiter for a merge or a push that cannot have its gate yet keeps it from the others; within a class, one the
// memory holds goes before one it does not. A gate held shared waits in the same order: an admission (Request.Shared)
// for the pressure and the memory only, a light command under a gate's name also for one that holds that name alone
// and for a merge that waits for it. The first in this order that waits to hold a declared gate alone keeps it from
// those that stand after it or ask it after, but the merges, the pushes and the requests of a task served first
// (Tasks.Prior). A heavy command, gate or
// admission, also waits while another task's heavy command holds its own, and a merge or a push that waits so keeps the
// turn from the heavy commands of the workers; one under a gate's name does not wait for the light commands that share
// it. On macOS, the memory available holds no command
// (Policy.Room): the pressure level does. Normal admits; at warning, a heavy command beside a measured holder waits
// (Policy.Warned), as long as for the memory at most; at critical, every waiter waits (Policy.GatePressure).
func (g *Gates) pass(ctx context.Context) {
	var snap machine.Snapshot
	var policy machine.Policy
	if g.machine != nil {
		snap, policy = g.machine.Snapshot(), g.machine.Policy()
	}
	pressure := policy.GatePressure(snap)
	g.mu.Lock()
	var ids []string
	for _, w := range g.queue {
		if w.taskID != "" && !w.first {
			ids = append(ids, w.taskID)
		}
	}
	g.mu.Unlock()
	ranks, places, priors := map[string]int{}, map[string]int{}, map[string]bool{}
	if g.tasks != nil && len(ids) > 0 {
		ranks, places, priors = g.tasks.Ranks(ctx, ids), g.tasks.Places(ctx, ids), g.tasks.Prior(ctx, ids)
	}
	rank := func(w *waiter) int {
		if r, ok := ranks[w.taskID]; ok {
			return r
		}
		return math.MaxInt // Outside any task, or unknown: after the ranked wishes.
	}
	place := func(w *waiter) int {
		if p, ok := places[w.taskID]; ok {
			return p
		}
		return math.MaxInt // Part of no azima: after the ranked azimas of its wish.
	}
	// prior: Djinn's merge or push, or a request of a task Djinn serves first (Tasks.Prior).
	prior := func(w *waiter) bool { return w.first || priors[w.taskID] }

	g.mu.Lock()
	defer g.mu.Unlock()
	var held uint64
	for _, h := range g.held {
		held += h.peak
	}
	for h := range g.shared {
		held += h.peak
	}
	queue := slices.Clone(g.queue)
	slices.SortStableFunc(queue, func(a, b *waiter) int {
		switch {
		case a.first != b.first:
			if a.first {
				return -1
			}
			return 1
		case a.first:
			return cmp.Compare(a.seq, b.seq)
		}
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(place(a), place(b)), cmp.Compare(a.seq, b.seq))
	})
	// The merges and pushes that wait for each gate in this pass, and why the first of them waits; heavyTurn stands
	// for the turn of the heavy commands.
	const heavyTurn = "\x00heavy"
	merges, mergeWhy, mergeBase, mergeCause := map[string]int{}, map[string]string{}, map[string]string{}, map[string]string{}
	// What each waiter waits for in this pass: a holder, or a waiter ahead of it (the first merge of a turn among
	// them), to find a task that would wait for itself (ownHold).
	blocker, mergeHead := map[*waiter]*waiter{}, map[string]*waiter{}
	var waits []waitNow
	// The first, in this order, of those that wait to hold a declared gate alone, by name: who stands after it in this
	// order or came after it, alone or to share it, goes behind it, even while it waits for the heavy turn or the memory
	// (W1327, Q753: W1269's film.sh, alone and light, passed a proof.sh that waited for the heavy turn). Its place, not
	// its arrival alone: a request that came before it but stands after it does not pass it (PR #52); its arrival too:
	// one ranked before it that came after it waits all the same, or requests to share would keep it waiting forever.
	// A request of a task served first passes it, unless it is of one too.
	aloneNext, at := map[string]*waiter{}, make(map[*waiter]int, len(queue))
	for i, w := range queue {
		at[w] = i
		if w.exclusive && aloneNext[w.name] == nil {
			aloneNext[w.name] = w
		}
	}
	for _, w := range queue {
		// why is told the waiter now; base is the same without the time its holder has held, kept for Waited.
		var why, base, cause string
		var kind machinev1.GateWaitCause
		h := g.held[w.name]
		if w.name == Commands {
			h = nil
		}
		var sharer, ahead *waiter
		switch {
		case h == nil && w.exclusive:
			sharer = g.sharer(w)
		case h == nil && !w.shared && w.name != Commands:
			// A gate no project declares, held alone then shared by djinn gate share: one that would hold it alone
			// still waits for that hold, as under a declared gate, not for the light commands that share it (PR #57).
			if o := g.opened(w.name); o != nil && (w.taskID == "" || o.taskID != w.taskID) {
				sharer = o
			}
		}
		if a := aloneNext[w.name]; h == nil && a != nil && a != w && (at[a] < at[w] || a.seq < w.seq) && (!prior(w) || prior(a)) {
			ahead = a
		}
		heavy := g.heavyHolder(w)
		if ahead != nil && w.shared && g.opened(w.name) != nil {
			// Shared by djinn gate share: the one alone waits for that hold all the same, and those that share it pass.
			ahead = nil
		}
		switch {
		case h != nil:
			blocker[w] = h
			base, cause = "held by "+h.who, "held by "+h.who
			why = fmt.Sprintf("%s, for %s", base, time.Since(h.since).Round(time.Second))
			kind = machinev1.GateWaitCause_GATE_WAIT_CAUSE_HELD
			if h.ifrit {
				// Its out time moves with each action of the developer: the waiter is told the one known as the cause changed.
				why, cause = "held by ifrit "+h.who+"; released when you leave", "held by ifrit "+h.who
				if !h.until.IsZero() {
					why += ", at " + harness.ClockText(h.until, time.Now()) + " at the latest"
				}
				base = why
			}
			if n := merges[w.name]; !w.first && n > 0 {
				then := fmt.Sprintf(", then %d merges or pushes go first", n)
				if n == 1 {
					then = ", then 1 merge or push goes first"
				}
				why, base, cause = why+then, base+then, cause+then
			}
		case sharer != nil:
			blocker[w] = sharer
			base = "shared by " + sharer.who
			why = fmt.Sprintf("%s, for %s", base, time.Since(sharer.since).Round(time.Second))
			cause, kind = base, machinev1.GateWaitCause_GATE_WAIT_CAUSE_HELD
		case ahead != nil:
			blocker[w] = ahead
			// Named with what the one ahead waits for: the first that shares the gate, or the heavy command of the turn.
			why = "behind " + ahead.who + ", which waits to hold it alone"
			cause, kind = "behind "+ahead.who, machinev1.GateWaitCause_GATE_WAIT_CAUSE_HELD
			if s := g.sharer(ahead); s != nil {
				why, cause = why+", shared by "+s.who, cause+", shared by "+s.who
			} else if hv := g.heavyHolder(ahead); hv != nil {
				why, cause = why+", after the heavy command of "+hv.who, cause+", after the heavy command of "+hv.who
			}
			base = why
		case pressure != "":
			why = "the machine is under pressure: " + pressure
			base, cause, kind = why, why, machinev1.GateWaitCause_GATE_WAIT_CAUSE_PRESSURE
		case !w.first && w.name != Commands && merges[w.name] > 0:
			blocker[w] = mergeHead[w.name]
			why = "a merge or a push goes first: " + mergeWhy[w.name]
			base, cause, kind = "a merge or a push goes first: "+mergeBase[w.name], "merge first: "+mergeCause[w.name], machinev1.GateWaitCause_GATE_WAIT_CAUSE_MERGE_FIRST
		case heavy != nil:
			blocker[w] = heavy
			base = "heavy commands go one at a time: " + heavy.who + " runs one"
			why = fmt.Sprintf("%s, for %s", base, time.Since(heavy.since).Round(time.Second))
			cause, kind = "heavy: "+heavy.who, machinev1.GateWaitCause_GATE_WAIT_CAUSE_HEAVY
		case w.heavy && !w.first && merges[heavyTurn] > 0:
			blocker[w] = mergeHead[heavyTurn]
			why = "a merge or a push goes first: " + mergeWhy[heavyTurn]
			base, cause, kind = "a merge or a push goes first: "+mergeBase[heavyTurn], "merge first: "+mergeCause[heavyTurn], machinev1.GateWaitCause_GATE_WAIT_CAUSE_MERGE_FIRST
		default:
			if why = g.room(w, w.heavy, snap, policy, held); why != "" {
				base, cause, kind = why, "memory", machinev1.GateWaitCause_GATE_WAIT_CAUSE_MEMORY
				break
			}
			held += w.peak
			g.grant(w)
			continue
		}
		if w.first {
			turns := []string{w.name}
			if w.heavy {
				turns = append(turns, heavyTurn)
			}
			for _, turn := range turns {
				if merges[turn] == 0 {
					mergeWhy[turn], mergeBase[turn], mergeCause[turn] = why, base, cause
					mergeHead[turn] = w
				}
				merges[turn]++
			}
			why = "a merge or a push, served before the workers: " + why
			base = "a merge or a push, served before the workers: " + base
		}
		if w.label != "" {
			why = w.label + ": " + why // The worker reads which gate, of which project, declared where.
		}
		waits = append(waits, waitNow{w: w, why: why, base: base, cause: cause, kind: kind})
	}
	// A request that would wait for its own task passes or is refused first: it is not told it waits. One that passes
	// still waits for the machine, as any other: under pressure, or for the memory; heavy, for the heavy command of
	// another task.
	machineWait := func(w *waiter, heavy bool) (waitNow, bool) {
		n := waitNow{w: w}
		var other *waiter
		if heavy {
			other = g.heavyHolder(w)
		}
		switch {
		case pressure != "":
			n.why = "the machine is under pressure: " + pressure
			n.cause, n.kind = n.why, machinev1.GateWaitCause_GATE_WAIT_CAUSE_PRESSURE
		case other != nil:
			n.why = "heavy commands go one at a time: " + other.who + " runs one"
			n.cause, n.kind = "heavy: "+other.who, machinev1.GateWaitCause_GATE_WAIT_CAUSE_HEAVY
			n.base = n.why
			n.why = fmt.Sprintf("%s, for %s", n.why, time.Since(other.since).Round(time.Second))
		default:
			if n.why = g.room(w, heavy, snap, policy, held); n.why == "" {
				held += w.peak
				return n, false
			}
			n.cause, n.kind = "memory", machinev1.GateWaitCause_GATE_WAIT_CAUSE_MEMORY
		}
		if n.base == "" {
			n.base = n.why
		}
		if w.label != "" {
			n.why = w.label + ": " + n.why
		}
		return n, true
	}
	instead := g.selfWaits(queue, blocker, machineWait)
	for _, n := range waits {
		w := n.w
		if !slices.Contains(g.queue, w) {
			continue
		}
		if o, ok := instead[w]; ok {
			n = o
		}
		// The holder's time and the memory free change every second: tell the waiter only when the cause changes.
		w.waitCause = n.kind
		if n.cause != w.cause {
			w.why, w.cause = n.why, n.cause
			w.wait(n.base, n.kind)
			select {
			case w.changed <- struct{}{}:
			default:
			}
		}
	}
}

// waitNow is what a waiter waits for in a pass: why it is told, base kept for Waited, the cause that changes the
// reason told, and its kind.
type waitNow struct {
	w                *waiter
	why, base, cause string
	kind             machinev1.GateWaitCause
}

// room says why w, heavy or not, waits for the memory now, under policy and snap with held bytes held; "" when it
// goes, forced past g.memWait. The caller holds g.mu.
func (g *Gates) room(w *waiter, heavy bool, snap machine.Snapshot, policy machine.Policy, held uint64) string {
	why := policy.Room(snap, w.what, w.peak, held)
	if why == "" && heavy {
		why = policy.Warned(snap, w.what, held)
	}
	if why == "" {
		return ""
	}
	if w.memory.IsZero() {
		w.memory = time.Now()
	}
	if time.Since(w.memory) < g.memWait {
		return why
	}
	params := map[string]string{"wait": g.memWait.String(), "why": why}
	w.forced = locales.T(locales.Source, "gate.note_admitted_memory", params)
	w.forcedNote = locales.T(g.lang, "gate.note_admitted_memory", params)
	return ""
}

// grant gives w its gate now. The caller holds g.mu.
func (g *Gates) grant(w *waiter) {
	w.since = time.Now()
	if g.granted != nil {
		w.since = g.granted()
	}
	w.until = w.latest()
	if w.shared {
		g.shared[w] = true
	} else {
		g.held[w.name] = w
	}
	g.queue = slices.DeleteFunc(g.queue, func(o *waiter) bool { return o == w })
	close(w.granted)
}

// selfWaits ends the wait of each worker's request in queue that waits for a gate its own task holds, as blocker says
// what each waits for in this pass, through the waiters ahead of it (Q684: W1093's film.sh waited behind W1101, which
// waited for W1093's own heavy turbo run dev, run in the background). It passes under that hold when it is the same
// gate, its heavy turn kept by the hold, or when the hold runs it (a go tool task check that runs djinn gate run);
// otherwise it is refused at once, saying which hold and what to do. Djinn's merges and pushes are left to wait: a task's
// worker is done when its work merges. One that passes still waits for the machine, as machineWait says, and a heavy
// one whose heavy turn the hold does not keep, for another task's heavy command: what it waits for instead is returned. The caller holds g.mu.
func (g *Gates) selfWaits(queue []*waiter, blocker map[*waiter]*waiter,
	machineWait func(w *waiter, heavy bool) (waitNow, bool)) map[*waiter]waitNow {
	instead := map[*waiter]waitNow{}
	for _, w := range queue {
		if w.taskID == "" || w.first || !slices.Contains(g.queue, w) {
			continue
		}
		own, between := g.ownHold(w, blocker)
		if own == nil {
			continue
		}
		switch {
		case own.name == w.name:
			// Under the same gate: shared with the hold, never holding the heavy turn again. A heavy request under a
			// light hold takes the turn, as any heavy command: it waits for another task's.
			heavy := w.heavy && !own.heavy
			if n, wait := machineWait(w, heavy); wait {
				instead[w] = n
				continue
			}
			w.shared, w.exclusive, w.heavy = true, false, heavy
			w.under = own.who + " holds " + own.name
			w.underNote = locales.T(g.lang, "gate.note_under", map[string]string{"holder": own.who, "name": own.name})
			g.grant(w)
		case g.within != nil && g.within(w.caller, own.pid):
			if n, wait := machineWait(w, w.heavy); wait {
				instead[w] = n
				continue
			}
			w.under = own.who + " holds " + own.name + " and runs this request"
			w.underNote = locales.T(g.lang, "gate.note_under_runs", map[string]string{"holder": own.who, "name": own.name})
			g.grant(w)
		default:
			w.refusal = refusal(w, own, between)
			g.queue = slices.DeleteFunc(g.queue, func(o *waiter) bool { return o == w })
			close(w.refused)
		}
	}
	return instead
}

// ownHold is the hold of w's own task that w waits for, through the waiters between them, the first of another task
// among them returned too; nil when w waits for none of its task's holds. The caller holds g.mu.
func (g *Gates) ownHold(w *waiter, blocker map[*waiter]*waiter) (own, between *waiter) {
	cur := blocker[w]
	for range len(blocker) + 1 {
		switch {
		case cur == nil || cur == w:
			return nil, nil
		case g.holds(cur):
			if cur.taskID != w.taskID {
				return nil, nil
			}
			return cur, between
		case between == nil && cur.taskID != w.taskID:
			between = cur
		}
		cur = blocker[cur]
	}
	return nil, nil
}

// refusal says why w is refused rather than wait for own, its task's hold, the waiter between them, of another task,
// named when there is one: the hold, the command that holds it, and what to do.
func refusal(w, own, between *waiter) string {
	held := own.name
	if own.heavy {
		held += ", heavy,"
	}
	text := fmt.Sprintf("refused rather than wait for its own task: %s holds %s for %s", own.who, held,
		time.Since(own.since).Round(time.Second))
	if between != nil {
		text += ", and " + between.who + " waits for it before this request"
	}
	// Run under one gate, the second runs under the first's hold and passes: the named gate, of either.
	one := own.name
	if one == Commands {
		one = w.name
	}
	one, _, _ = strings.Cut(one, "@")
	text += ". Stop that command first (one left running in the background keeps its gate until it ends), " +
		"or run both in one command under one gate: djinn gate run " + one + " -- a script that starts the first, " +
		"runs the second, then stops the first"
	if w.label != "" {
		text = w.label + ": " + text
	}
	return text
}

// wait keeps the reason text, of kind, that w waits for from now, for Waited: the pressure and the memory, whose
// figures change as it waits, keep the stint they started and the last figures. The caller holds g.mu.
func (w *waiter) wait(text string, kind machinev1.GateWaitCause) {
	if n := len(w.stints); n > 0 {
		last := &w.stints[n-1]
		if last.text == text || last.kind == kind && (kind == machinev1.GateWaitCause_GATE_WAIT_CAUSE_PRESSURE ||
			kind == machinev1.GateWaitCause_GATE_WAIT_CAUSE_MEMORY) {
			last.text = text
			return
		}
	}
	w.stints = append(w.stints, stint{text: text, kind: kind, from: time.Now()})
}

// heavyHolder is the heavy command w waits for, when w is heavy: one of another task, or of no task, that holds its
// gate or its admission; nil when none does. A task's own heavy commands never wait for each other: one of them may
// run the other (a worker's go tool task check that runs djinn gate run). The caller holds g.mu.
func (g *Gates) heavyHolder(w *waiter) *waiter {
	if !w.heavy {
		return nil
	}
	var found *waiter
	look := func(h *waiter) {
		if h.heavy && (w.taskID == "" || h.taskID != w.taskID) && (found == nil || granted(h, found)) {
			found = h
		}
	}
	for _, h := range g.held {
		look(h)
	}
	for h := range g.shared {
		look(h)
	}
	return found
}

// granted says a was granted before b: two granted within one clock tick (~0.5 to 16 ms on Windows) by their order, or
// the one a holder is named by would depend on a map's order.
func granted(a, b *waiter) bool {
	return a.since.Before(b.since) || a.since.Equal(b.since) && a.seq < b.seq
}

// sharer is the first granted of those that share the declared gate w waits to hold alone, leaving out w's own task's
// and the holds shared past AloneLimit (demote), which would keep it waiting as long as they held it alone:
// one of its commands may run the other (a beside command whose script runs djinn gate run with the gate), and would
// wait for itself. nil when none does. The caller holds g.mu.
func (g *Gates) sharer(w *waiter) *waiter {
	var found *waiter
	for h := range g.shared {
		if h.name == w.name && h.demoted.IsZero() && (w.taskID == "" || h.taskID != w.taskID) &&
			(found == nil || granted(h, found)) {
			found = h
		}
	}
	return found
}

// opened is the hold of the gate name that djinn gate share made shared (Share), and not demoted since: past AloneLimit
// it no longer keeps one that would hold the gate alone waiting (demote, PR #74); nil when none. The caller holds g.mu.
func (g *Gates) opened(name string) *waiter {
	for h := range g.shared {
		if h.name == name && !h.opened.IsZero() && h.demoted.IsZero() {
			return h
		}
	}
	return nil
}

// Share makes the hold of the gate name that the process pid runs under, held by pid itself or one of its ancestors,
// shared without giving it back: djinn gate share, called by a script that djinn gate run holds the gate alone for once
// it has set up what the gate guards (L126, Q788 B). The commands that share the gate pass at once, even past one that
// waits to hold it alone, which stays behind it until it is given back: the hold keeps its place, where giving it back
// and asking it again shared would let that one pass first. name is the gate as djinn gate run was given it, stack for
// stack@dolmen; taskID, when not empty, the task the hold must be of. Of several holds of the gate that run pid, stack
// of two projects one run by the other, the nearest ancestor's is the one: the hold of the command djinn gate share runs
// in. unverified says pid is the one the call named, which the caller could not check (a call over TCP): the hold is
// shared all the same, and marked (Sharer.Unverified) and logged. It returns the hold's full name and who holds it, and
// already when an earlier call shared it. A *RefusedError says why when no hold of the gate alone runs pid.
func (g *Gates) Share(ctx context.Context, taskID, name string, pid int, unverified bool) (full, who string, already bool, err error) {
	name = Name(name)
	for {
		g.mu.Lock()
		own, other := g.sharing(taskID, name, pid)
		switch {
		case own != nil && own.shared && !own.opened.IsZero():
			full, who = own.name, own.who
			g.mu.Unlock()
			return full, who, true, nil
		case own != nil && own.shared:
			why := locales.T(g.lang, "gate.share_shared", map[string]string{"gate": own.name, "holder": own.who})
			g.mu.Unlock()
			return "", "", false, &RefusedError{Reason: why}
		case own == nil:
			params := map[string]string{"gate": name, "pid": strconv.Itoa(pid), "name": name}
			key := "gate.share_none"
			if other != nil {
				key, params["gate"], params["holder"] = "gate.share_other", other.name, other.who
			}
			why := locales.T(g.lang, key, params)
			g.mu.Unlock()
			return "", "", false, &RefusedError{Reason: why}
		}
		g.mu.Unlock()
		// Whether its task runs is read without g.mu, as give does: the tasks' lock is taken before g.mu where the
		// scheduler asks what a task holds (Held), and taking it under g.mu would freeze both.
		outside := g.outside(own.taskID)
		g.mu.Lock()
		if g.held[own.name] != own || own.leaving {
			g.mu.Unlock()
			continue // Given back, or shared by another call, meanwhile: look again.
		}
		// Its time alone is kept now, as a hold given back; the rest, shared, once it is (interval).
		alone := g.interval(own, outside)
		now := time.Now()
		alone.ReleaseTime = timestamppb.New(now)
		delete(g.held, own.name)
		own.shared, own.exclusive, own.opened, own.unverified = true, false, now, unverified
		g.shared[own] = true
		full, who = own.name, own.who
		g.mu.Unlock()
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		g.log.Add(lctx, alone)
		cancel()
		// The task's events show in the window: the note is in the developer's language, as the refusals (PR #57).
		key := "gate.share_noted"
		if unverified {
			// Over TCP the system does not tell the calling process: the one the call named is taken on its word (Q857 A).
			logx.L().Warn("a gate shared on a pid not verified", "gate", full, "holder", who, "pid", pid)
			key = "gate.share_noted_unverified"
		}
		g.note(own, locales.T(g.lang, key, map[string]string{"pid": strconv.Itoa(pid)}))
		g.pass(context.WithoutCancel(ctx))
		if g.freed != nil {
			g.freed()
		}
		return full, who, false, nil
	}
}

// sharing is the hold of the gate name, of the task taskID when not empty, that Share would share for pid: of those
// that run pid, alone or shared, the one nearest to it; other is one held alone that does not, to say who holds the
// gate when none does. The caller holds g.mu.
func (g *Gates) sharing(taskID, name string, pid int) (own, other *waiter) {
	match := func(h *waiter) bool {
		short, _, _ := strings.Cut(h.name, "@")
		return h.name != Commands && (h.name == name || short == name) && (taskID == "" || h.taskID == taskID)
	}
	runs := func(h *waiter) bool {
		return pid > 0 && h.pid > 0 && (h.pid == pid || g.within != nil && g.within(pid, h.pid))
	}
	consider := func(h *waiter) {
		switch {
		case !match(h):
		case !runs(h):
			if !h.shared && (other == nil || granted(h, other)) {
				other = h
			}
		case own == nil || g.nearer(h, own):
			own = h
		}
	}
	for _, h := range g.held {
		consider(h)
	}
	for h := range g.shared {
		consider(h)
	}
	return own, other
}

// nearer says a's process is a nearer ancestor than b's of a process both run: run by b's, or the same process and
// granted after it, as a hold taken within the other's command is.
func (g *Gates) nearer(a, b *waiter) bool {
	if a.pid != b.pid && g.within != nil {
		switch {
		case g.within(a.pid, b.pid):
			return true
		case g.within(b.pid, a.pid):
			return false
		}
	}
	return granted(b, a)
}

// note tells the waiter's task, if any, what happens to its gate.
func (g *Gates) note(w *waiter, text string) {
	if w.taskID == "" || g.tasks == nil {
		return
	}
	g.tasks.Note(w.taskID, harness.Event{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_GATE, Text: "gate " + w.name + ": " + text})
}

// Held gives the names of the gates the task holds now, alone or shared, in order, Commands among them while one of its
// commands is admitted: its worker is neither paused, nor stopped for a slot, nor judged silent meanwhile.
func (g *Gates) Held(taskID string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for name, h := range g.held {
		if taskID != "" && h.taskID == taskID {
			out = append(out, name)
		}
	}
	for h := range g.shared {
		if taskID != "" && h.taskID == taskID && !slices.Contains(out, h.name) {
			out = append(out, h.name)
		}
	}
	slices.Sort(out)
	return out
}

// Waiting gives the names of the gates the task waits for now, in order, Commands among them while one of its commands
// waits for its admission.
func (g *Gates) Waiting(taskID string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for _, w := range g.queue {
		if taskID != "" && w.taskID == taskID && !slices.Contains(out, w.name) {
			out = append(out, w.name)
		}
	}
	slices.Sort(out)
	return out
}

// IfritWaits names, by the task of each lit ifrit, who waits for a gate it holds, the first come first: "W15 (Its
// title): go tool task e2e, for stack". The lead's brief says it, to offer the developer to end the ifrit.
func (g *Gates) IfritWaits() map[string][]string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := map[string][]string{}
	for _, w := range g.queue {
		if h := g.held[w.name]; h != nil && h.ifrit {
			out[h.taskID] = append(out[h.taskID], w.who+", for "+w.name)
		}
	}
	return out
}

// State is a gate held or waited for.
type State struct {
	Name, Holder, HolderTaskID string
	Project                    string            // the holder's project, by name; "" when none
	Since, Until               time.Time         // Until: when it is taken back at the latest; zero when not known
	Waiters                    []Waiter          // the commands that wait for it, the next one first
	TakesSlot                  bool              // held alone outside a running worker
	Sharers                    []Sharer          // the light commands that share it, the first granted first; Holder is the first unless one holds it alone
	Ifrit                      bool              // held by a lit ifrit, until it goes out or ends
	Use                        *planv1.Resources // what the holder's process uses; nil when not read
}

// Sharer is a command that holds a gate shared with others.
type Sharer struct {
	Who     string // who it is, with what it runs
	TaskID  string // its task; "" outside any task
	Project string // its project, by name; "" outside any
	// Unverified: a hold alone that djinn gate share made shared on the pid its call named, which Djinn could not check.
	Unverified bool
}

// Waiter is a command that waits for a gate.
type Waiter struct {
	Who     string // who it is, with what it runs
	TaskID  string // its task; "" outside any task
	Project string // its project, by name; "" outside any
}

// List gives the gates held or waited for, by name, alone or shared; the admissions are not listed.
func (g *Gates) List() []State {
	g.mu.Lock()
	byName := map[string]*State{}
	get := func(name string) *State {
		if byName[name] == nil {
			byName[name] = &State{Name: name}
		}
		return byName[name]
	}
	for name, h := range g.held {
		s := get(name)
		s.Holder, s.HolderTaskID, s.Project, s.Since, s.Until, s.Use, s.Ifrit = h.who, h.taskID, h.project, h.since, h.until, h.use, h.ifrit
	}
	alone := map[string]bool{}
	for name := range g.held {
		alone[name] = true
	}
	// Each name's light commands, the first granted first; equal grant times (a coarse clock, Windows) go by arrival.
	sharers := map[string][]*waiter{}
	for h := range g.shared {
		if h.name != Commands {
			sharers[h.name] = append(sharers[h.name], h)
		}
	}
	for name, hs := range sharers {
		slices.SortFunc(hs, func(a, b *waiter) int {
			if c := a.since.Compare(b.since); c != 0 {
				return c
			}
			return cmp.Compare(a.seq, b.seq)
		})
		s := get(name)
		for _, h := range hs {
			s.Sharers = append(s.Sharers, Sharer{Who: h.who, TaskID: h.taskID, Project: h.project, Unverified: h.unverified})
		}
		if h := hs[0]; !alone[name] {
			s.Holder, s.HolderTaskID, s.Project, s.Since, s.Until, s.Use = h.who, h.taskID, h.project, h.since, h.until, h.use
		}
	}
	for _, w := range g.queue {
		if w.name == Commands {
			continue // An admission is no gate to list: Held and Waiting tell its task's.
		}
		s := get(w.name)
		s.Waiters = append(s.Waiters, Waiter{Who: w.who, TaskID: w.taskID, Project: w.project})
	}
	g.mu.Unlock()
	out := make([]State, 0, len(byName))
	for _, s := range byName {
		s.TakesSlot = alone[s.Name] && g.outside(s.HolderTaskID)
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b State) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Intervals gives the intervals of the gates released after cutoff, the first released first, then those held now:
// all of them when all is true, else those Shown says.
func (g *Gates) Intervals(cutoff time.Time, all bool) []*machinev1.GateInterval {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out []*machinev1.GateInterval
	for _, iv := range g.log.Since(ctx, cutoff) {
		if all || Shown(iv) {
			out = append(out, iv)
		}
	}
	g.mu.Lock()
	holders := slices.Collect(maps.Values(g.held))
	for h := range g.shared {
		holders = append(holders, h)
	}
	g.mu.Unlock()
	outside := make([]bool, len(holders))
	for i, h := range holders {
		outside[i] = g.outside(h.taskID)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for i, h := range holders {
		if h.since.IsZero() || !g.holds(h) {
			continue
		}
		if iv := g.interval(h, outside[i]); all || Shown(iv) {
			out = append(out, iv)
		}
	}
	return out
}
