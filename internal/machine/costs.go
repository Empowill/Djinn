package machine

import (
	"cmp"
	"context"
	"errors"
	"math"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	machinev1 "github.com/empowill/djinn/gen/go/machine/v1"
	"github.com/empowill/djinn/gen/go/machine/v1/machinev1connect"
	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/logx"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/store"
)

// CostsHandler returns the Connect handler of CommandService on the store, and its path prefix: what the commands
// of each project cost, as djinn gate run measures them.
func CostsHandler(db *store.Store) (string, http.Handler) {
	c := &costs{db: db}
	c.stale.Store(true)
	db.OnCommit(c.committed)
	return machinev1connect.NewCommandServiceHandler(c, connect.WithInterceptors(plan.Validate))
}

type costs struct {
	machinev1connect.UnimplementedCommandServiceHandler
	db *store.Store

	// The commands as List last read them, kept until a command or a project changes (listed.go).
	mu     sync.Mutex
	stale  atomic.Bool
	listed *listed
}

func (c *costs) Record(
	ctx context.Context, req *connect.Request[machinev1.CommandServiceRecordRequest],
) (*connect.Response[machinev1.CommandServiceRecordResponse], error) {
	in := req.Msg
	projectID, err := c.project(ctx, in.GetTaskId(), in.GetDirectory())
	if err != nil || projectID == "" {
		return connect.NewResponse(&machinev1.CommandServiceRecordResponse{}), plan.Status(err)
	}
	var out *machinev1.CommandCost
	key := Key(in.GetCommand(), in.GetDirectory())
	err = c.db.Tx(ctx, func(tx *store.Tx) error {
		all, err := store.List[*machinev1.CommandCost](ctx, tx, store.Where{"project_id": projectID})
		if err != nil {
			return err
		}
		if out = find(all, key); out == nil {
			out = &machinev1.CommandCost{Id: store.NewID(), ProjectId: projectID}
		}
		if !strings.EqualFold(out.GetCommand(), key) {
			out.Command = key
		}
		Add(out, in)
		if err := tx.Journal("local", machinev1connect.CommandServiceRecordProcedure, in); err != nil {
			return err
		}
		return tx.Put(out)
	})
	if err != nil {
		return nil, plan.Status(err)
	}
	return connect.NewResponse(&machinev1.CommandServiceRecordResponse{Cost: out}), nil
}

// Forget deletes what the commands of a project were measured to cost: the one of a key, those whose key starts with
// some words, or all of them. The forgetting is journaled, even of nothing, with who asked it.
func (c *costs) Forget(
	ctx context.Context, req *connect.Request[machinev1.CommandServiceForgetRequest],
) (*connect.Response[machinev1.CommandServiceForgetResponse], error) {
	in := req.Msg
	p, err := plan.ProjectNamed(ctx, c.db, in.GetProject())
	if err != nil {
		return nil, plan.Status(err)
	}
	out := &machinev1.CommandServiceForgetResponse{}
	err = c.db.Tx(ctx, func(tx *store.Tx) error {
		all, err := store.List[*machinev1.CommandCost](ctx, tx, store.Where{"project_id": p.GetId()})
		if err != nil {
			return err
		}
		if err := tx.Journal(plan.CallerActor(ctx), machinev1connect.CommandServiceForgetProcedure, in); err != nil {
			return err
		}
		for _, o := range all {
			if !forgets(in, o.GetCommand()) {
				continue
			}
			if err := tx.Delete(o); err != nil {
				return err
			}
			out.Commands = append(out.Commands, o.GetCommand())
		}
		return nil
	})
	if err != nil {
		return nil, plan.Status(err)
	}
	slices.Sort(out.Commands)
	logx.L().Info("command costs forgotten", "project", p.GetName(), "command", in.GetCommand(), "head", in.GetHead(),
		"all", in.GetAll(), "forgotten", len(out.Commands), "by", plan.CallerActor(ctx))
	return connect.NewResponse(out), nil
}

// forgets says whether in forgets the cost kept under command: all of them, the one of its key (Key, case ignored),
// or those whose key starts with its head's words.
func forgets(in *machinev1.CommandServiceForgetRequest, command string) bool {
	switch {
	case in.GetAll():
		return true
	case in.GetCommand() != "":
		key := Key(in.GetCommand())
		return strings.EqualFold(command, key) || strings.EqualFold(Key(command), key) ||
			strings.EqualFold(command, in.GetCommand())
	case in.GetHead() != "":
		head := strings.ToLower(strings.Join(strings.Fields(in.GetHead()), " "))
		key := strings.ToLower(command)
		return key == head || strings.HasPrefix(key, head+" ")
	}
	return false
}

// PeakRuns is how many of a command's latest measured runs give the peak the gates hold it to (Peak).
const PeakRuns = 20

// OutlierRuns and OutlierFactor say when a peak measured wrong is left out of a command's cost (Peak): from
// OutlierRuns measured runs on, the one peak above OutlierFactor times the median of the others (W197).
const (
	OutlierRuns   = 3
	OutlierFactor = 4
)

// recentPeaks is the peaks of the latest PeakRuns measured runs of c, the last first; none when it kept no run.
func recentPeaks(c *machinev1.CommandCost) []float64 {
	var peaks []float64
	for _, r := range slices.Backward(c.GetRecentRuns()) {
		if r.GetPeakMemoryBytes() > 0 {
			peaks = append(peaks, float64(r.GetPeakMemoryBytes()))
		}
		if len(peaks) == PeakRuns {
			break
		}
	}
	return peaks
}

// withoutOutlier is peaks without a lone peak far above the others: from OutlierRuns peaks on, the highest when it
// is above OutlierFactor times the median of the others and the second highest is not. Two such peaks are no
// outlier: the command may cost that much.
func withoutOutlier(peaks []float64) []float64 {
	if len(peaks) < OutlierRuns {
		return peaks
	}
	sorted := slices.Sorted(slices.Values(peaks))
	rest := sorted[:len(sorted)-1]
	limit := OutlierFactor * percentile(rest, 0.5)
	if sorted[len(sorted)-1] > limit && rest[len(rest)-1] <= limit {
		return rest
	}
	return peaks
}

// Peak is the peak memory the gates hold the command c to: the 95th percentile of the peaks of its latest PeakRuns
// measured runs, a lone peak far above the others left out (withoutOutlier), so that a run measured wrong, a tree gone
// astray, stops counting once two other runs were measured, not after PeakRuns (W139, W197); its highest peak when it
// kept no run.
func Peak(c *machinev1.CommandCost) uint64 {
	peaks := recentPeaks(c)
	if len(peaks) == 0 {
		return c.GetPeakMemoryBytes()
	}
	return uint64(percentile(withoutOutlier(peaks), 0.95))
}

// medianPeak is the median of the peaks of the latest PeakRuns measured runs of c, what it lends to the others of its
// head (byHead): one high peak cannot lend itself, even when no run comes to dilute it (W197); its highest peak when
// it kept no run.
func medianPeak(c *machinev1.CommandCost) uint64 {
	peaks := recentPeaks(c)
	if len(peaks) == 0 {
		return c.GetPeakMemoryBytes()
	}
	return uint64(percentile(peaks, 0.5))
}

// find is the cost of the command whose key is key among all, case ignored: the one kept under key, else one kept
// under a command of that key, from before the keys were normalized (it then takes key, once counted again); nil when
// there is none.
func find(all []*machinev1.CommandCost, key string) *machinev1.CommandCost {
	if i := slices.IndexFunc(all, func(o *machinev1.CommandCost) bool { return strings.EqualFold(o.GetCommand(), key) }); i >= 0 {
		return all[i]
	}
	if i := slices.IndexFunc(all, func(o *machinev1.CommandCost) bool { return strings.EqualFold(Key(o.GetCommand()), key) }); i >= 0 {
		return all[i]
	}
	return nil
}

// byHead is what the commands of all with the head of key cost, key's own left out: the median of their peaks, each
// its runs' median (medianPeak), and of their CPU times, with how many they are; zero when there is none. A key no
// command makes any more, its runs polluted, lends no more than its usual run (W197).
func byHead(all []*machinev1.CommandCost, key string) (Cost, int) {
	head := Head(key)
	if head == "" {
		return Cost{}, 0
	}
	var peaks, cpus []float64
	for _, o := range all {
		if o.GetRuns() == 0 || strings.EqualFold(o.GetCommand(), key) {
			continue
		}
		if h := Head(Key(o.GetCommand())); !strings.EqualFold(h, head) {
			continue
		}
		peaks = append(peaks, float64(medianPeak(o)))
		cpus = append(cpus, max(o.GetCpuSeconds(), o.GetLastCpuSeconds()))
	}
	if len(peaks) == 0 {
		return Cost{}, 0
	}
	return Cost{
		Peak: uint64(percentile(peaks, 0.5)), CPU: time.Duration(percentile(cpus, 0.5) * float64(time.Second)), Head: head,
	}, len(peaks)
}

// byParts is what a command of several commands (a ; b, a && b, a | b) costs when it was never measured as a whole.
// Each part costs its own measured cost, else what the others of its head cost (byHead). The parts of a pipe run at
// once: their peaks and CPU times add up; the pipes of a ; or a && run one after the other: the chain costs its
// heaviest step, the highest peak and the highest CPU time, each kept on its own so that a step heavy in CPU only still
// counts. What a & puts in the background, its heaviest pipe, runs beside every step after it, past the ; and && that
// follow, until a wait outside a pipe: two scripts of 1 200 MiB in python3 gen.py & cd sub && python3 import.py cost 2 400 (PR 53).
// Head names the heaviest part of the step of the highest peak (else CPU time), its head, else its key, as Head
// gives it. The parts come from command itself, not its key, which a long chain cuts before its last parts; the ones
// its key leaves out (cd, printf, a filter) cost nothing but keep their operators. Zero when command is one command,
// or none of its parts has a cost: the gates admitted a chain ending in a jest measured at 9 GiB at no cost (W1271,
// Q756 A).
func byParts(all []*machinev1.CommandCost, command, dir string) Cost {
	parts := shellParts(command, []string{dir}, 0)
	if kept := slices.DeleteFunc(slices.Clone(parts), func(p part) bool { return p.dropped }); len(kept) < 2 {
		return Cost{}
	}
	idx := newCostIndex(all)
	known := map[string]Cost{}
	// back is what runs in the background, list the heaviest pipe of the list running now (up to its ; or &), pipe the
	// pipe running now; each with its heaviest part.
	var out, back, list, pipe load
	endPipe := func() {
		step := back.plus(pipe)
		if heavier(step.Cost, out.Cost) {
			out.Peak, out.top, out.head = step.Peak, step.top, step.head
		}
		out.CPU = max(out.CPU, step.CPU)
		list = list.or(pipe)
		pipe = load{}
	}
	endList := func(background bool) {
		if background {
			back = back.plus(list)
		}
		list = load{}
	}
	for i, p := range parts {
		switch {
		case i == 0 || p.op == "|":
		case p.op == "&&" || p.op == "||":
			endPipe()
		default:
			endPipe()
			endList(p.op == "&")
		}
		// A wait in a pipe runs in a subshell, which has no job to wait for: it returns at once (PR 53).
		if path.Base(p.words[0]) == "wait" && len(p.words) == 1 {
			if p.op != "|" && (i+1 == len(parts) || parts[i+1].op != "|") {
				back = load{}
			}
			continue
		}
		if p.dropped {
			continue
		}
		words := make([]string, len(p.words))
		for i, w := range p.words {
			words[i] = quote(w)
		}
		key := cut(strings.Join(words, " "))
		c, ok := known[strings.ToLower(key)]
		if !ok {
			if found := idx.find(key); found.GetRuns() > 0 {
				c = Cost{Peak: Peak(found), CPU: time.Duration(max(found.GetCpuSeconds(), found.GetLastCpuSeconds()) * float64(time.Second))}
			} else {
				c = idx.byHead(key)
			}
			known[strings.ToLower(key)] = c
		}
		if c == (Cost{}) {
			continue
		}
		pipe = pipe.plus(load{Cost: c, top: c, head: cmp.Or(Head(key), key)})
	}
	endPipe()
	if out.Peak == 0 && out.CPU == 0 {
		return Cost{}
	}
	return Cost{Peak: out.Peak, CPU: out.CPU, Head: out.head}
}

// load is what parts running at once cost, for byParts: their peaks and CPU times added up, and their heaviest part,
// its cost (top) and its head.
type load struct {
	Cost
	top  Cost
	head string
}

// heavier says whether a part costing a weighs more than one costing b: a higher peak, else, when neither has one,
// more CPU time.
func heavier(a, b Cost) bool {
	return a.Peak > b.Peak || a.Peak == b.Peak && b.Peak == 0 && a.CPU > b.CPU
}

// plus is l and o running at once.
func (l load) plus(o load) load {
	sum := l
	if sum.head == "" || o.head != "" && heavier(o.top, l.top) {
		sum.top, sum.head = o.top, o.head
	}
	sum.Peak += o.Peak
	sum.CPU += o.CPU
	return sum
}

// or is l and o running one after the other: the highest peak and the highest CPU time, the heaviest part of the
// heavier one.
func (l load) or(o load) load {
	out := l
	if out.head == "" || o.head != "" && heavier(o.Cost, l.Cost) {
		out.top, out.head = o.top, o.head
	}
	out.Peak = max(l.Peak, o.Peak)
	out.CPU = max(l.CPU, o.CPU)
	return out
}

// costIndex is a project's costs read once by command, by key and by head, for byParts: each part of a chain is then
// a lookup, not a parse of the whole table, which no cap bounds. A chain of 2 000 parts over a table of thousands of
// commands cost minutes of CPU in djinn up otherwise (PR 53).
type costIndex struct {
	byCommand, byKey map[string]*machinev1.CommandCost
	heads            map[string][]*machinev1.CommandCost
	// inHead is the commands of each head, lowercased; costs is each head's cost, its commands all counted.
	inHead map[string]map[string]bool
	costs  map[string]Cost
}

// newCostIndex reads all once: each command's key and head are parsed once. The first of all wins a command or a
// key, as in find; a head keeps the measured commands only, as byHead counts.
func newCostIndex(all []*machinev1.CommandCost) costIndex {
	idx := costIndex{
		byCommand: map[string]*machinev1.CommandCost{}, byKey: map[string]*machinev1.CommandCost{},
		heads: map[string][]*machinev1.CommandCost{}, inHead: map[string]map[string]bool{}, costs: map[string]Cost{},
	}
	for _, o := range all {
		command := strings.ToLower(o.GetCommand())
		if _, ok := idx.byCommand[command]; !ok {
			idx.byCommand[command] = o
		}
		key := Key(o.GetCommand())
		if _, ok := idx.byKey[strings.ToLower(key)]; !ok {
			idx.byKey[strings.ToLower(key)] = o
		}
		if o.GetRuns() == 0 {
			continue
		}
		if h := strings.ToLower(Head(key)); h != "" {
			idx.heads[h] = append(idx.heads[h], o)
			if idx.inHead[h] == nil {
				idx.inHead[h] = map[string]bool{}
			}
			idx.inHead[h][command] = true
		}
	}
	return idx
}

// find is find(all, key), by lookups.
func (idx costIndex) find(key string) *machinev1.CommandCost {
	if o, ok := idx.byCommand[strings.ToLower(key)]; ok {
		return o
	}
	return idx.byKey[strings.ToLower(key)]
}

// byHead is byHead(all, key), by lookups: what the measured commands of key's head cost, key's own left out. A head
// none of whose commands is key's costs the same to each of its parts: it is counted once.
func (idx costIndex) byHead(key string) Cost {
	head := Head(key)
	if head == "" {
		return Cost{}
	}
	h := strings.ToLower(head)
	own := idx.inHead[h][strings.ToLower(key)]
	if c, ok := idx.costs[h]; ok && !own {
		return c
	}
	var peaks, cpus []float64
	for _, o := range idx.heads[h] {
		if strings.EqualFold(o.GetCommand(), key) {
			continue
		}
		peaks = append(peaks, float64(medianPeak(o)))
		cpus = append(cpus, max(o.GetCpuSeconds(), o.GetLastCpuSeconds()))
	}
	var c Cost
	if len(peaks) > 0 {
		c = Cost{Peak: uint64(percentile(peaks, 0.5)), CPU: time.Duration(percentile(cpus, 0.5) * float64(time.Second)), Head: head}
	}
	if !own {
		idx.costs[h] = c
	}
	return c
}

// Peaks reads what each command was measured to cost, for the gates.
type Peaks struct{ db *store.Store }

// NewPeaks reads the costs in the store.
func NewPeaks(db *store.Store) *Peaks { return &Peaks{db: db} }

// Cost is what a command was measured to cost: its peak memory, in bytes (Peak), and its CPU time, user and system,
// the higher of its mean and its last run's; how long it usually holds its gate, the 95th percentile of its last runs.
// A command never measured is given the cost of the others of its head in its project (Head), their median; a command
// of several commands, what its parts cost (byParts): Head then names what it borrows from, and Held is zero.
type Cost struct {
	Peak uint64
	CPU  time.Duration
	Held time.Duration
	Head string
}

// Cost is what the command was measured to cost in its project: the task's, else the one holding dir, found by its key
// (Key); never measured, what the others of its head cost, or for a command of several commands what its parts
// costs. It is zero when none of them was measured, or outside any project.
func (p *Peaks) Cost(ctx context.Context, taskID, dir, command string) Cost {
	c := &costs{db: p.db}
	projectID, err := c.project(ctx, taskID, dir)
	if err != nil || projectID == "" {
		return Cost{}
	}
	all, err := store.List[*machinev1.CommandCost](ctx, p.db, store.Where{"project_id": projectID})
	if err != nil {
		return Cost{}
	}
	key := Key(command, dir)
	found := find(all, key)
	if found.GetRuns() == 0 {
		// A chain borrows from its parts, never from the head of its key: a first part longer than a key leaves a key
		// of one command, whose head would lend its own small cost and hide a heavy part after it.
		if len(keyParts(command, []string{dir}, 0)) > 1 {
			return byParts(all, command, dir)
		}
		guess, _ := byHead(all, key)
		return guess
	}
	cpu := max(found.GetCpuSeconds(), found.GetLastCpuSeconds())
	return Cost{
		Peak: Peak(found), CPU: time.Duration(cpu * float64(time.Second)),
		Held: time.Duration(found.GetP95HeldSeconds() * float64(time.Second)),
	}
}

// Record counts a run of a command that Djinn measured itself, as djinn gate run would send it: a worker's command
// admitted by the gates (djinn gate hook). Nothing is counted outside any project; a failure is logged.
func (p *Peaks) Record(ctx context.Context, run *machinev1.CommandServiceRecordRequest) {
	if _, err := (&costs{db: p.db}).Record(ctx, connect.NewRequest(run)); err != nil {
		logx.L().Warn("record an admitted command", "task", run.GetTaskId(), "command", logx.Cut(run.GetCommand(), 80), "err", err)
	}
}

// Ask counts a run asked of the command in its project: the task's, else the one holding dir; the hold of gate asked
// is journaled. Nothing is counted outside any project, nor when the store fails: the gate is granted all the same.
func (p *Peaks) Ask(ctx context.Context, gate, taskID, dir, command string) {
	c := &costs{db: p.db}
	projectID, err := c.project(ctx, taskID, dir)
	if err != nil || projectID == "" {
		return
	}
	if err := p.db.Tx(ctx, func(tx *store.Tx) error {
		all, err := store.List[*machinev1.CommandCost](ctx, tx, store.Where{"project_id": projectID})
		if err != nil {
			return err
		}
		key := Key(command, dir)
		out := find(all, key)
		if out == nil {
			out = &machinev1.CommandCost{Id: store.NewID(), ProjectId: projectID}
		}
		if !strings.EqualFold(out.GetCommand(), key) {
			out.Command = key
		}
		out.Asked = max(out.GetAsked(), out.GetRuns()) + 1
		hold := &machinev1.GateServiceHoldRequest{Name: gate, TaskId: taskID, What: command, Directory: dir}
		if err := tx.Journal("local", machinev1connect.GateServiceHoldProcedure, hold); err != nil {
			return err
		}
		return tx.Put(out)
	}); err != nil {
		logx.L().Warn("journal a gate hold", "gate", gate, "task", taskID, "command", logx.Cut(command, 80), "err", err)
	}
}

// percentile calculates the p-th percentile (0.0 to 1.0) using linear interpolation.
func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	sorted := slices.Clone(vals)
	slices.Sort(sorted)
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := p * float64(len(sorted)-1)
	low := int(math.Floor(idx))
	high := int(math.Ceil(idx))
	if low == high {
		return sorted[low]
	}
	weight := idx - float64(low)
	return sorted[low]*(1-weight) + sorted[high]*weight
}

// Add counts a run in what the command costs: the means move, the peak keeps the highest,
// wait and held times are tracked, percentiles computed, and recent runs recorded (up to 200).
func Add(c *machinev1.CommandCost, run *machinev1.CommandServiceRecordRequest) {
	c.Runs++
	// A cost from before runs were counted as asked: its runs were asked too.
	c.Asked = max(c.GetAsked(), c.GetRuns())
	n := float64(c.GetRuns())
	c.CpuSeconds += (run.GetCpuSeconds() - c.GetCpuSeconds()) / n
	c.Seconds += (run.GetSeconds() - c.GetSeconds()) / n
	c.PeakMemoryBytes = max(c.GetPeakMemoryBytes(), run.GetPeakMemoryBytes())
	c.LastCpuSeconds, c.LastSeconds, c.LastPeakMemoryBytes = run.GetCpuSeconds(), run.GetSeconds(), run.GetPeakMemoryBytes()
	c.LastExitCode, c.LastTime = run.GetExitCode(), timestamppb.Now()

	if run.GetGate() != "" {
		c.Gate = run.GetGate()
	}
	c.LastWaitSeconds = run.GetWaitSeconds()
	c.LastHeldSeconds = run.GetHeldSeconds()

	c.RecentRuns = append(c.RecentRuns, &machinev1.CommandRun{
		Time:            timestamppb.Now(),
		Seconds:         run.GetSeconds(),
		CpuSeconds:      run.GetCpuSeconds(),
		PeakMemoryBytes: run.GetPeakMemoryBytes(),
		ExitCode:        run.GetExitCode(),
		WaitSeconds:     run.GetWaitSeconds(),
		HeldSeconds:     run.GetHeldSeconds(),
		Gate:            run.GetGate(),
		TaskId:          run.GetTaskId(),
		Tree:            run.GetTree(),
	})
	const maxRecent = 200
	if len(c.RecentRuns) > maxRecent {
		c.RecentRuns = c.RecentRuns[len(c.RecentRuns)-maxRecent:]
	}

	recentHeld := make([]float64, len(c.RecentRuns))
	heldVals := make([]float64, len(c.RecentRuns))
	waitVals := make([]float64, len(c.RecentRuns))
	for i, r := range c.RecentRuns {
		recentHeld[i] = r.GetHeldSeconds()
		heldVals[i] = r.GetHeldSeconds()
		waitVals[i] = r.GetWaitSeconds()
	}
	c.RecentHeldSeconds = recentHeld

	c.P50HeldSeconds = percentile(heldVals, 0.50)
	c.P95HeldSeconds = percentile(heldVals, 0.95)
	c.P50WaitSeconds = percentile(waitVals, 0.50)
	c.P95WaitSeconds = percentile(waitVals, 0.95)
}

// Project gives the ID and name of the project the command ran in: the task's, or the one whose folder holds
// dir, the deepest first; "", "" outside any project.
func Project(ctx context.Context, db *store.Store, taskID, dir string) (id, name string, err error) {
	if db == nil {
		return "", "", nil
	}
	if taskID != "" {
		t, err := store.Get[*planv1.Task](ctx, db, taskID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return "", "", err
		}
		if pid := t.GetProjectId(); pid != "" {
			p, err := store.Get[*planv1.Project](ctx, db, pid)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return pid, "", err
			}
			if p != nil {
				return pid, p.GetName(), nil
			}
			return pid, "", nil
		}
	}
	if dir == "" || !filepath.IsAbs(dir) {
		return "", "", nil
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	projects, err := store.List[*planv1.Project](ctx, db, nil)
	if err != nil {
		return "", "", err
	}
	var best *planv1.Project
	depth := -1
	for _, p := range projects {
		if p.GetDirectory() == "" {
			continue
		}
		rel, err := filepath.Rel(p.GetDirectory(), dir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if d := len(p.GetDirectory()); d > depth {
			best, depth = p, d
		}
	}
	if best != nil {
		return best.GetId(), best.GetName(), nil
	}
	return "", "", nil
}

// project is the project the command ran in: the task's, or the one whose folder holds dir, the deepest first; ""
// outside any project.
func (c *costs) project(ctx context.Context, taskID, dir string) (string, error) {
	id, _, err := Project(ctx, c.db, taskID, dir)
	return id, err
}
