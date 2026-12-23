package harness

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	machinev1 "github.com/empowill/djinn/gen/go/machine/v1"
	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/logx"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/store"
)

// Djinn frees by itself the worktrees and scratch of finished tasks, by the rules of Q75 and Q957 (Task.freed):
//   - a task done whose work is settled: merged, with nothing to merge (an investigation, a mockup, a worker that
//     committed nothing of its own), or closed by hand, its work dropped: at once (Q957, which ends Q81's 30 days, for
//     508 such worktrees held ~150 GB); its branch stays. Merged, its worktree went with its merge already
//     (dropWorktree): the pass takes the rest. A task cancelled lost its worktree when it was cancelled (Cancel);
//   - a task of an azima validated, its request merged (Azima.merged, its pull request merged) or closed as done by the
//     developer or the lead: at once, its local branch too;
//   - a task of a wish granted, which validates all its azimas: the same, at once, in cascade; the worktree of a task
//     done or cancelled goes even when it holds changes not committed (Q957).
// Otherwise never lose work: a worktree holding changes not committed, or commits found neither in the integration
// branch nor on the remote, stays, and so do its scratch and its branch; a local branch with such commits stays. Each
// is logged with why, on the task and on its azima. A remote branch is never touched. A task freed resumes by a fork
// (forkInstead). djinn task clean-finished does the same for every finished task of every wish, on request
// (CleanFinished).

// freeEvery is how often the freeing pass runs without being kicked: the age of a task passes without telling anyone.
const freeEvery = 10 * time.Minute

// freeKeptAgain is how long a task the pass kept something of waits before the pass looks at it again: its changes are
// not committed by themselves, and its log line is not written every pass.
const freeKeptAgain = 6 * time.Hour

// freeWalk is how long the pass measures a folder before removing it: past it, the bytes freed are a floor.
const freeWalk = 30 * time.Second

// freeing is the pass that frees the folders of finished tasks: its loop, and how far its last pass went.
type freeing struct {
	every time.Duration // 0: no loop (WithFreeEvery)
	kick  chan struct{} // asks for a pass at once: an azima validated, a wish granted
	done  chan struct{} // closed when the loop has stopped; nil until Schedule starts it

	// pass is held by a freeing pass, and by djinn task clean-finished applied: one frees at a time.
	pass sync.Mutex

	mu     sync.Mutex
	last   *machinev1.DiskFreeing // the last pass that found something to do; guarded by mu
	looked map[string]freeLook    // by task identifier: what the pass did of it last; guarded by mu
}

// freeLook is what a pass did of a task: by which rule, when, and whether it kept something of it.
type freeLook struct {
	rule planv1.FreeRule
	at   time.Time
	kept bool
}

// WithFreeEvery sets how often the freeing pass runs without being kicked; 0 runs none, kicked or not.
func WithFreeEvery(d time.Duration) Option { return func(h *Harness) { h.free.every = d } }

// Free asks for a freeing pass at once: an azima was validated, a wish granted.
func (h *Harness) Free() {
	select {
	case h.free.kick <- struct{}{}:
	default:
	}
}

// startFree starts the freeing loop, from Schedule.
func (h *Harness) startFree() {
	if h.free.every <= 0 {
		return
	}
	h.free.done = make(chan struct{})
	go h.freeLoop()
}

func (h *Harness) freeLoop() {
	defer logx.Crash("free")
	defer close(h.free.done)
	tick := time.NewTicker(h.free.every)
	defer tick.Stop()
	for {
		select {
		case <-h.ctx.Done():
			return
		case <-h.free.kick:
		case <-tick.C:
		}
		h.freePass(h.ctx)
	}
}

// Freeing is how far the last freeing pass that found something to do is, nil before the first: a window bar follows it.
func (h *Harness) Freeing() *machinev1.DiskFreeing {
	h.free.mu.Lock()
	defer h.free.mu.Unlock()
	if h.free.last == nil {
		return nil
	}
	return proto.CloneOf(h.free.last)
}

// freeJob is a task the pass frees, by rule, with its project (nil outside any) and its nearest azima (nil for none).
// force removes its worktree though it holds changes not committed (forceFree).
type freeJob struct {
	task    *planv1.Task
	rule    planv1.FreeRule
	project *planv1.Project
	azima   *planv1.Task
	force   bool
}

// forceFree tells whether the pass removes t's worktree by rule though it holds work: a task done or cancelled of a wish
// granted (Q957). A failed or stopped one may be continued: never.
func forceFree(t *planv1.Task, rule planv1.FreeRule) bool {
	switch t.GetStatus() {
	case planv1.TaskStatus_TASK_STATUS_DONE, planv1.TaskStatus_TASK_STATUS_CANCELLED:
		return rule == planv1.FreeRule_FREE_RULE_GRANT
	}
	return false
}

// freed is what the pass did of one task: the bytes it freed, what it removed, and why it kept the rest.
type freed struct {
	bytes                        uint64
	worktree, scratch, branchCut bool
	// unqueued: a worktree went, but its teardown could not be recorded: the task keeps its path, for the next djinn
	// up to queue it (recoverTeardowns).
	unqueued bool
	kept     []kept
	// inMain: a worktree or a branch went though its commits are found nowhere else, its content already in main
	// (contentInMain).
	inMain bool
	// gone tells, for work committed, whether its integration branch is gone, here and on the remotes; nil when the
	// pass did not look.
	gone *bool
}

// kept is a part of a task the pass kept, and why: the window's band reads the part and the reason, the log the text.
type kept struct {
	part   machinev1.DiskFreeingPart
	why    keepWhy
	branch string // for a branch part, its name
}

// keepWhy is why work stays (holdsWork, unsaved); its zero value holds none.
type keepWhy struct {
	reason  machinev1.DiskFreeingReason
	commits int
	detail  string // the error, or the folder holding changes
}

func (w keepWhy) none() bool {
	return w.reason == machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNSPECIFIED
}

// keepErr is why work stays when err stopped the pass from looking.
func keepErr(what string, err error) keepWhy {
	return keepWhy{reason: machinev1.DiskFreeingReason_DISK_FREEING_REASON_ERROR, detail: what + err.Error()}
}

// String says why, as the log and the task's event read it.
func (w keepWhy) String() string {
	switch w.reason {
	case machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNCOMMITTED:
		return "it holds changes not committed, " + w.detail
	case machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNPUSHED:
		return fmt.Sprintf("%d commits found neither in %s nor on the remote", w.commits, w.detail)
	case machinev1.DiskFreeingReason_DISK_FREEING_REASON_RUNNING:
		return "it runs again"
	case machinev1.DiskFreeingReason_DISK_FREEING_REASON_NO_PROJECT:
		return fmt.Sprintf("the project's folder %q is not on this machine", w.detail)
	}
	return w.detail
}

// String says what stayed and why, as the log and the task's event read it.
func (k kept) String() string {
	switch k.part {
	case machinev1.DiskFreeingPart_DISK_FREEING_PART_WORKTREE:
		return "worktree kept: " + k.why.String()
	case machinev1.DiskFreeingPart_DISK_FREEING_PART_SCRATCH:
		return "scratch kept: " + k.why.String()
	case machinev1.DiskFreeingPart_DISK_FREEING_PART_BRANCH:
		return "branch " + k.branch + " kept: " + k.why.String()
	}
	return k.why.String()
}

// proto is k for the window, of task id.
func (k kept) proto(id string) *machinev1.DiskFreeingKept {
	return &machinev1.DiskFreeingKept{TaskId: id, Part: k.part, Reason: k.why.reason, Commits: int32(k.why.commits),
		Detail: k.why.String()}
}

// keptTexts is ks as the log reads them, joined.
func keptTexts(ks []kept) string {
	texts := make([]string, len(ks))
	for i, k := range ks {
		texts[i] = k.String()
	}
	return strings.Join(texts, "; ")
}

// freePass frees what the rules of Q75 free now, the azimas validated and wishes granted first, and records how far it
// is in h.free.last as it goes.
func (h *Harness) freePass(ctx context.Context) {
	if h.home == "" {
		return
	}
	ctx = context.WithoutCancel(ctx)
	h.free.pass.Lock()
	defer h.free.pass.Unlock()
	jobs, err := h.freeJobs(ctx)
	if err != nil {
		logx.L().Error("read what to free", "loop", "free", "err", err)
		return
	}
	if len(jobs) == 0 {
		return
	}
	start := h.now()
	progress := &machinev1.DiskFreeing{Total: int32(len(jobs)), StartTime: timestamppb.New(start)}
	byAzima := map[string]*machinev1.DiskFreeingAzima{}
	for _, j := range jobs {
		if j.rule == planv1.FreeRule_FREE_RULE_GRANT && !slices.Contains(progress.WishIds, j.task.GetWishId()) {
			progress.WishIds = append(progress.WishIds, j.task.GetWishId())
		}
		key, ok := cascadeKey(j)
		if !ok {
			continue
		}
		a := byAzima[key]
		if a == nil {
			a = &machinev1.DiskFreeingAzima{AzimaId: j.azima.GetId(), WishId: j.task.GetWishId()}
			byAzima[key] = a
			progress.Azimas = append(progress.Azimas, a)
		}
		a.Total++
	}
	h.setFreeing(progress)
	for _, j := range jobs {
		if h.ctx.Err() != nil {
			break
		}
		got := h.freeTask(ctx, j)
		h.free.mu.Lock()
		progress.Done++
		progress.FreedBytes += got.bytes
		var a *machinev1.DiskFreeingAzima
		if key, ok := cascadeKey(j); ok {
			a = byAzima[key]
		}
		if a != nil {
			a.Done++
			a.FreedBytes += got.bytes
			for _, k := range got.kept {
				a.KeptItems = append(a.KeptItems, k.proto(j.task.GetId()))
			}
		}
		if len(got.kept) > 0 {
			progress.Kept++
			if a != nil {
				a.Kept++
			}
		}
		h.free.looked[j.task.GetId()] = freeLook{rule: j.rule, at: h.now(), kept: len(got.kept) > 0}
		var line string
		if a != nil && j.azima != nil {
			line = azimaFreeLine(a, j.task, got)
		}
		h.free.mu.Unlock()
		h.recordFreed(ctx, j, got, line)
	}
	h.free.mu.Lock()
	progress.EndTime = timestamppb.New(h.now())
	h.free.mu.Unlock()
	logx.L().Info("free the folders of finished tasks", "loop", "free", "tasks", progress.GetDone(),
		"kept", progress.GetKept(), "freed", gbText(progress.GetFreedBytes()), "took", h.now().Sub(start).Round(time.Millisecond))
	h.notify()
}

// cascadeKey is the entry of DiskFreeing.azimas j counts in, false for none: its azima's, or for a task of a wish
// granted part of no azima, its wish's. A task freed by its age is part of no cascade.
func cascadeKey(j freeJob) (string, bool) {
	switch {
	case !cascade(j.rule):
		return "", false
	case j.azima != nil:
		return j.azima.GetId(), true
	case j.rule == planv1.FreeRule_FREE_RULE_GRANT:
		return "wish:" + j.task.GetWishId(), true
	}
	return "", false
}

// setFreeing makes p the pass the window follows.
func (h *Harness) setFreeing(p *machinev1.DiskFreeing) {
	h.free.mu.Lock()
	h.free.last = p
	h.free.mu.Unlock()
}

// freeJobs are the tasks the rules of Q75 free now: those of the wishes granted and the azimas validated first, then
// those done with their work settled (Q957); each with something on disk, or a local branch to look at, and not looked
// at lately by the same rule, or a weaker one.
func (h *Harness) freeJobs(ctx context.Context) ([]freeJob, error) {
	tasks, err := store.List[*planv1.Task](ctx, h.store, nil)
	if err != nil {
		return nil, err
	}
	wishes, err := store.List[*planv1.Wish](ctx, h.store, nil)
	if err != nil {
		return nil, err
	}
	projects, err := store.List[*planv1.Project](ctx, h.store, nil)
	if err != nil {
		return nil, err
	}
	granted := map[string]bool{}
	for _, w := range wishes {
		granted[w.GetId()] = w.GetState() == planv1.WishState_WISH_STATE_GRANTED
	}
	byProject := map[string]*planv1.Project{}
	for _, p := range projects {
		byProject[p.GetId()] = p
	}
	byID := make(map[string]*planv1.Task, len(tasks))
	for _, t := range tasks {
		byID[t.GetId()] = t
	}
	now := h.now()
	inUse := map[string]bool{} // The worktrees workers run in: a review worker's is the task's it reviews.
	for _, t := range tasks {
		if t.GetWorktree() != "" && h.running(t.GetId()) {
			inUse[filepath.Clean(t.GetWorktree())] = true
		}
	}
	var jobs []freeJob
	for _, t := range tasks {
		if plan.IsAzima(t) || h.running(t.GetId()) ||
			slices.ContainsFunc(h.freeWorktrees(t), func(p string) bool { return inUse[p] }) {
			continue
		}
		var azima *planv1.Task
		if a := byID[t.GetPartOf()]; a != nil && plan.IsAzima(a) {
			azima = a
		}
		rule := freeRuleOf(t, granted[t.GetWishId()], byID)
		if rule == planv1.FreeRule_FREE_RULE_UNSPECIFIED {
			continue
		}
		h.free.mu.Lock()
		if h.free.looked == nil {
			h.free.looked = map[string]freeLook{}
		}
		look, seen := h.free.looked[t.GetId()]
		h.free.mu.Unlock()
		if seen && freeRank(look.rule) >= freeRank(rule) && (!look.kept || now.Sub(look.at) < freeKeptAgain) {
			continue
		}
		project := byProject[t.GetProjectId()]
		if len(h.freeWorktrees(t)) == 0 && len(h.freeScratch(t)) == 0 && !hasBranch(ctx, rule, t, project) {
			h.free.mu.Lock()
			h.free.looked[t.GetId()] = freeLook{rule: rule, at: now} // Nothing left of it: not looked at again.
			h.free.mu.Unlock()
			continue
		}
		jobs = append(jobs, freeJob{task: t, rule: rule, project: project, azima: azima, force: forceFree(t, rule)})
	}
	// The cascades of a grant and of an azima validated go first, by azima, then the old tasks; each by code.
	slices.SortStableFunc(jobs, func(a, b freeJob) int {
		return cmp.Or(
			cmp.Compare(freeOrder(a.rule), freeOrder(b.rule)),
			strings.Compare(a.task.GetWishId(), b.task.GetWishId()),
			plan.CompareCodes(a.azima.GetCode(), b.azima.GetCode()),
			plan.CompareCodes(a.task.GetCode(), b.task.GetCode()))
	})
	return jobs, nil
}

// freeOrder puts the cascades, which the developer waits for, before the tasks done.
func freeOrder(r planv1.FreeRule) int {
	if cascade(r) {
		return 0
	}
	return 1
}

// cascade tells a rule that frees the tasks of an azima validated or a wish granted: their local branches too.
func cascade(r planv1.FreeRule) bool {
	return r == planv1.FreeRule_FREE_RULE_AZIMA || r == planv1.FreeRule_FREE_RULE_GRANT
}

// freeRank orders the rules by what they free: a task looked at by one is looked at again by a stronger one at once.
func freeRank(r planv1.FreeRule) int {
	switch r {
	case planv1.FreeRule_FREE_RULE_GRANT:
		return 3
	case planv1.FreeRule_FREE_RULE_AZIMA:
		return 2
	case planv1.FreeRule_FREE_RULE_UNSPECIFIED:
		return 0
	}
	return 1
}

// freeRuleOf is the rule that frees t now, unspecified for none: its wish granted, an azima it is part of validated
// (Q75), or done with its work settled (Q957: freeSettled). A cascade frees only a task finished whose work is not
// merging.
func freeRuleOf(t *planv1.Task, granted bool, byID map[string]*planv1.Task) planv1.FreeRule {
	finished := freeFinished(t)
	if finished && granted {
		return planv1.FreeRule_FREE_RULE_GRANT
	}
	if finished && validatedAzima(t, byID) != nil {
		return planv1.FreeRule_FREE_RULE_AZIMA
	}
	if freeSettled(t) {
		return planv1.FreeRule_FREE_RULE_DONE
	}
	return planv1.FreeRule_FREE_RULE_UNSPECIFIED
}

// freeSettled tells a task done whose work is settled (Q957): in its integration branch (merged, or committed into it),
// or with no integration record: nothing to merge (an investigation, a mockup, a worker that ended done with no commit
// of its own), its work dropped (done --drop) or the task closed by hand with no work to merge. Its worktree serves no
// one any more: a continue forks it. Its work waiting, merging or failed to merge is not settled.
func freeSettled(t *planv1.Task) bool {
	if t.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE || plan.IsAzima(t) {
		return false
	}
	switch t.GetIntegration().GetState() {
	case planv1.IntegrationState_INTEGRATION_STATE_COMMITTED, planv1.IntegrationState_INTEGRATION_STATE_UNSPECIFIED:
		return true
	}
	return false
}

// freeFinished tells a task no worker runs nor will run without a person, whose work is not merging: finished, or
// failed.
func freeFinished(t *planv1.Task) bool {
	switch t.GetIntegration().GetState() {
	case planv1.IntegrationState_INTEGRATION_STATE_PENDING, planv1.IntegrationState_INTEGRATION_STATE_INTEGRATING:
		return false
	}
	return plan.Finished(t) || t.GetStatus() == planv1.TaskStatus_TASK_STATUS_FAILED
}

// stillUnder tells whether t, as stored now, still falls under rule: done with its work settled for the rule of a task
// done, also cancelled for a clean (cleanable); any finished task for a cascade, judged by freeFinished.
func stillUnder(t *planv1.Task, rule planv1.FreeRule) bool {
	switch rule {
	case planv1.FreeRule_FREE_RULE_DONE:
		return freeSettled(t)
	case planv1.FreeRule_FREE_RULE_CLEAN:
		return cleanable(t)
	}
	return true
}

// validatedAzima is the azima t is part of, or one that azima is part of, that is validated; nil for none.
func validatedAzima(t *planv1.Task, byID map[string]*planv1.Task) *planv1.Task {
	seen := map[string]bool{}
	for a := byID[t.GetPartOf()]; a != nil && plan.IsAzima(a) && !seen[a.GetId()]; a = byID[a.GetPartOf()] {
		seen[a.GetId()] = true
		if azimaValidated(a) {
			return a
		}
	}
	return nil
}

// azimaValidated tells an azima whose work is validated (Q75): all in main (Azima.merged), its pull request merged, or
// marked done by the developer or the lead.
func azimaValidated(a *planv1.Task) bool {
	if a.GetDraft() {
		return false
	}
	if a.GetAzima().GetMerged() != nil || a.GetAzima().GetPr().GetState() == planv1.AzimaPrState_AZIMA_PR_STATE_MERGED {
		return true
	}
	if a.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE {
		return false
	}
	switch a.GetClosed().GetActor() {
	case planv1.Closer_CLOSER_DEVELOPER, planv1.Closer_CLOSER_LEAD:
		return true
	}
	return false
}

// freeBranchRule tells whether rule frees t's local branch too, and whether there may be one to look at: a branch named
// in a Git project, not deleted by an earlier pass.
func freeBranchRule(rule planv1.FreeRule, t *planv1.Task, project *planv1.Project) bool {
	return cascade(rule) && t.GetBranch() != "" && project.GetGit() &&
		!t.GetFreed().GetBranchDeleted() && t.GetReview() == nil
}

// hasBranch tells whether rule frees t's local branch and it is there, in its project's repository.
func hasBranch(ctx context.Context, rule planv1.FreeRule, t *planv1.Task, project *planv1.Project) bool {
	if !freeBranchRule(rule, t, project) || !isDir(project.GetDirectory()) {
		return false
	}
	sha, err := git(ctx, project.GetDirectory(), "rev-parse", "--verify", "--quiet", "refs/heads/"+t.GetBranch()+"^{commit}")
	return err == nil && sha != ""
}

// freeWorktrees is t's own worktree when it is on disk: the folder named after it in the data folder, or the one it
// records. A review worker works in the worktree of the task it reviews, which is that task's: never its own.
func (h *Harness) freeWorktrees(t *planv1.Task) []string {
	if t.GetProjectId() == "" {
		return nil
	}
	return onDiskPaths(t.GetId(), worktreeDir(h.home, t.GetProjectId(), t.GetId()), t.GetWorktree())
}

// freeScratch is t's scratch folders on disk, in Djinn's data folder only.
func (h *Harness) freeScratch(t *planv1.Task) []string {
	var paths []string
	if t.GetProjectId() != "" {
		paths = append(paths, workScratchDir(h.home, t.GetProjectId(), t.GetId()))
	}
	if s := t.GetScratch(); s != "" && isSubfolder(filepath.Clean(s), filepath.Clean(h.home)) {
		paths = append(paths, s)
	}
	return onDiskPaths(t.GetId(), paths...)
}

// onDiskPaths is paths, cleaned, without the empty, the doubles, those not on disk, and those not named after the task
// id.
func onDiskPaths(id string, paths ...string) []string {
	var out []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if filepath.Base(p) != id || slices.Contains(out, p) {
			continue
		}
		if _, err := os.Lstat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// freeTask frees what the rule of j frees of its task, under the scheduler's lock so that no continue starts it
// meanwhile, and says what it freed and why it kept the rest.
func (h *Harness) freeTask(ctx context.Context, j freeJob) freed {
	var got freed
	trees, scratch := h.freeWorktrees(j.task), h.freeScratch(j.task)
	sizes := map[string]uint64{}
	for _, p := range slices.Concat(trees, scratch) {
		sizes[p] = walk(ctx, p, freeWalk, nil, false).bytes
	}
	logx.Lock(&h.sched, "scheduler")
	defer h.sched.Unlock()
	t, err := store.Get[*planv1.Task](ctx, h.store, j.task.GetId())
	if err != nil {
		got.kept = append(got.kept, kept{part: machinev1.DiskFreeingPart_DISK_FREEING_PART_TASK,
			why: keepErr("its task could not be read: ", err)})
		return got
	}
	if h.running(t.GetId()) || !freeFinished(t) || !stillUnder(t, j.rule) {
		got.kept = append(got.kept, kept{part: machinev1.DiskFreeingPart_DISK_FREEING_PART_TASK,
			why: keepWhy{reason: machinev1.DiskFreeingReason_DISK_FREEING_REASON_RUNNING}})
		return got
	}
	dir := j.project.GetDirectory()
	branchCut := freeBranchRule(j.rule, t, j.project)
	if len(trees) > 0 && (dir == "" || !isDir(dir)) {
		got.kept = append(got.kept, kept{part: machinev1.DiskFreeingPart_DISK_FREEING_PART_WORKTREE,
			why: keepWhy{reason: machinev1.DiskFreeingReason_DISK_FREEING_REASON_NO_PROJECT, detail: dir}})
	}
	safe := h.safeTips(ctx, t, !branchCut)
	inMain := h.contentInMain(ctx, j, t)
	if t.GetIntegration().GetState() == planv1.IntegrationState_INTEGRATION_STATE_COMMITTED && isDir(dir) {
		gone := branchGone(ctx, dir, t.GetIntegration().GetBranch())
		got.gone = &gone
	}
	treeKept := len(got.kept) > 0
	var saved []string // The heads of the worktrees removed, none of their commits unsaved.
	// Forced by a grant, it is forced still as stored now; djinn task clean-finished --force forces any it cleans.
	force := j.force && (j.rule == planv1.FreeRule_FREE_RULE_CLEAN || forceFree(t, j.rule))
	for _, wt := range trees {
		if treeKept {
			break
		}
		why, head := holdsWork(ctx, dir, wt, safe, force)
		if why.reason == machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNPUSHED && onBranch(ctx, dir, head, t.GetBranch()) && inMain(head) {
			// On its branch only: a detached head's commits are named by no branch, and stay (Q957).
			why, got.inMain = keepWhy{}, true
		}
		if !why.none() && !(force && onBranch(ctx, dir, head, t.GetBranch())) {
			got.kept, treeKept = append(got.kept, kept{part: machinev1.DiskFreeingPart_DISK_FREEING_PART_WORKTREE, why: why}), true
			break
		}
		if !why.none() {
			head = "" // Forced, on its branch: its commits are counted again before its branch goes, if it goes.
		}
		left, err := h.leaveWorktree(ctx, j.project, t, wt, force, teardownFreed)
		if err != nil {
			got.kept, treeKept = append(got.kept, kept{part: machinev1.DiskFreeingPart_DISK_FREEING_PART_WORKTREE,
				why: keepErr("", err)}), true
			break
		}
		got.worktree, got.bytes = true, got.bytes+sizes[wt]
		got.unqueued = got.unqueued || left != ""
		if head != "" {
			saved = append(saved, head)
		}
	}
	if treeKept {
		return got // Its scratch and its branch stay with it.
	}
	for _, s := range scratch {
		if err := os.RemoveAll(s); err != nil {
			got.kept = append(got.kept, kept{part: machinev1.DiskFreeingPart_DISK_FREEING_PART_SCRATCH, why: keepErr("", err)})
			continue
		}
		got.scratch, got.bytes = true, got.bytes+sizes[s]
	}
	if !branchCut {
		return got
	}
	ref := "refs/heads/" + t.GetBranch()
	tip, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil || tip == "" {
		return got // Gone already.
	}
	branch := func(why keepWhy) kept {
		return kept{part: machinev1.DiskFreeingPart_DISK_FREEING_PART_BRANCH, why: why, branch: t.GetBranch()}
	}
	// Its worktree's head was counted against the same safe tips a moment ago: no need to count it again.
	if !slices.Contains(saved, tip) {
		why := unsaved(ctx, dir, tip, safe)
		if why.reason == machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNPUSHED && inMain(tip) {
			why, got.inMain = keepWhy{}, true
		}
		if !why.none() {
			got.kept = append(got.kept, branch(why))
			return got
		}
	}
	if _, err := git(ctx, dir, "branch", "-D", t.GetBranch()); err != nil {
		got.kept = append(got.kept, branch(keepErr("", err)))
		return got
	}
	got.branchCut = true
	return got
}

// contentInMain is how the pass tells, for task t of job j, a commit whose content is in main already: replayed on
// the project's main, as the remote holds it, it gives main's tree again (git merge-tree --write-tree). Work merged by
// a squash is in main though none of its commits is (L173, A5: W13, W82 and W116 of wish Dew, their azima validated,
// kept for good, an event at each pass). Only for a task whose azima is validated or whose wish is granted, and only
// once its commits were counted unsaved: it says false for any other, and whenever git cannot tell.
func (h *Harness) contentInMain(ctx context.Context, j freeJob, t *planv1.Task) func(tip string) bool {
	if !cascade(j.rule) || !j.project.GetGit() {
		return func(string) bool { return false }
	}
	dir := j.project.GetDirectory()
	var ref string
	looked := false
	return func(tip string) bool {
		if tip == "" {
			return false
		}
		if !looked {
			looked = true
			settings, err := plan.LoadSettings(h.home, j.project)
			if err != nil {
				settings = plan.ResolveSettings(nil, nil)
			}
			if _, r, err := mainRef(ctx, dir, settings.MainBranch); err == nil && commitOf(ctx, dir, r) != "" {
				ref = r
			}
		}
		if ref == "" {
			return false
		}
		merged, err := git(ctx, dir, "merge-tree", "--write-tree", ref, tip)
		if err != nil {
			return false // A conflict, or a git older than 2.38: its work is not known to be in main.
		}
		tree, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", ref+"^{tree}")
		first, _, _ := strings.Cut(strings.TrimSpace(merged), "\n")
		in := err == nil && tree != "" && first == tree
		if in {
			logx.L().Info("work found in main by its content", "loop", "free", "task", t.GetCode(), "tip", short8(tip), "main", ref)
		}
		return in
	}
}

// branchGone tells whether branch is found neither in the repository of dir nor on any of its remotes: the branch a
// task's work was committed into, rebased, squashed and deleted since (L173: ET-3510-old-role-types of wish Dew).
func branchGone(ctx context.Context, dir, branch string) bool {
	if branch == "" {
		return false
	}
	out, err := git(ctx, dir, "for-each-ref", "--count=1", "--format=%(refname)", "refs/heads/"+branch, "refs/remotes/*/"+branch)
	return err == nil && strings.TrimSpace(out) == ""
}

// safeTips are the commits whose history holds work safely: the integration branch t merged into, the branches of its
// azimas, the project's current commit, and t's own branch when it stays. Each is name=revision, the revision left for
// unsaved to resolve in the command that counts: a git process per tip and per look cost Windows 0.1 s each (W201).
func (h *Harness) safeTips(ctx context.Context, t *planv1.Task, keepBranch bool) []string {
	names := []string{t.GetIntegration().GetBranch()}
	if keepBranch {
		names = append(names, t.GetBranch())
	}
	seen := map[string]bool{}
	for id := t.GetPartOf(); id != "" && !seen[id]; {
		seen[id] = true
		a, err := store.Get[*planv1.Task](ctx, h.store, id)
		if err != nil || !plan.IsAzima(a) {
			break
		}
		names = append(names, a.GetAzima().GetBranch())
		id = a.GetPartOf()
	}
	tips := []string{"HEAD=HEAD^{commit}"}
	for _, n := range names {
		if n != "" && !slices.Contains(tips, n+"=refs/heads/"+n+"^{commit}") {
			tips = append(tips, n+"=refs/heads/"+n+"^{commit}")
		}
	}
	return tips
}

// holdsWork says why the worktree wt holds work, none when it holds none: changes not committed, unless forced, or a
// HEAD with commits found neither in the safe tips (safeTips) nor on the remote; and its head, "" for none. Forced, it
// still counts the commits: a grant or --force gives up changes not committed, never commits.
func holdsWork(ctx context.Context, dir, wt string, safe []string, force bool) (keepWhy, string) {
	status, err := gitRaw(ctx, wt, "status", "--porcelain")
	if err != nil {
		return keepErr("its status could not be read: ", err), ""
	}
	if strings.TrimSpace(status) != "" && !force {
		return keepWhy{reason: machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNCOMMITTED, detail: wt}, ""
	}
	head, err := git(ctx, wt, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil || head == "" {
		return keepWhy{}, "" // A worktree without a commit holds none.
	}
	return unsaved(ctx, dir, head, safe), head
}

// onBranch tells whether head, a worktree's commit, is on the task's branch: its commits stay as long as the branch
// does, and the branch goes only once they are saved elsewhere (unsaved). A detached head, or one on another branch,
// is not.
func onBranch(ctx context.Context, dir, head, branch string) bool {
	if head == "" || branch == "" {
		return false
	}
	_, err := git(ctx, dir, "merge-base", "--is-ancestor", head, "refs/heads/"+branch)
	return err == nil
}

// unsaved says how many commits of tip are found neither in the safe tips nor on any remote of the repository of dir,
// none for none. A safe tip that is not there (a branch never made, or deleted) is left out by --ignore-missing: it
// saves nothing, so the count only grows. The flag comes after tip, which it would leave out too, counting 0.
func unsaved(ctx context.Context, dir, tip string, safe []string) keepWhy {
	args := []string{"rev-list", "--count", tip, "--ignore-missing", "--not", "--remotes"}
	var names []string
	for _, s := range safe {
		name, rev, _ := strings.Cut(s, "=")
		args = append(args, rev)
		if name != "HEAD" {
			names = append(names, name)
		}
	}
	out, err := git(ctx, dir, append(args, "--")...)
	if err != nil {
		return keepErr("its commits could not be counted: ", err)
	}
	n, err := strconv.Atoi(out)
	if err != nil {
		return keepWhy{reason: machinev1.DiskFreeingReason_DISK_FREEING_REASON_ERROR,
			detail: fmt.Sprintf("git rev-list: %q is not a count", out)}
	}
	if n == 0 {
		return keepWhy{}
	}
	where := "the integration branch"
	if len(names) > 0 {
		where = strings.Join(names, ", ")
	}
	return keepWhy{reason: machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNPUSHED, commits: n, detail: where}
}

// freeWhy says the rule that freed a task, for its event.
func freeWhy(j freeJob) string {
	switch j.rule {
	case planv1.FreeRule_FREE_RULE_GRANT:
		return "its wish was granted"
	case planv1.FreeRule_FREE_RULE_AZIMA:
		if j.azima != nil {
			return "its azima " + j.azima.GetCode() + " was validated"
		}
		return "its azima was validated"
	}
	if j.rule == planv1.FreeRule_FREE_RULE_CLEAN {
		return "the finished tasks were cleaned"
	}
	switch {
	case j.task.GetIntegration().GetState() == planv1.IntegrationState_INTEGRATION_STATE_COMMITTED:
		return "it ended done, its work integrated"
	case j.task.GetClosed() != nil:
		return "it was closed as done, nothing to merge"
	}
	return "it ended done, nothing to merge"
}

// freeText is the event of the task j freed: what went and what stayed, and why.
func freeText(j freeJob, got freed) string {
	var parts []string
	switch {
	case got.worktree && got.scratch:
		parts = append(parts, "worktree and scratch freed")
	case got.worktree:
		parts = append(parts, "worktree freed")
	case got.scratch:
		parts = append(parts, "scratch freed")
	}
	if b := j.task.GetBranch(); b != "" && (got.worktree || got.scratch || got.branchCut) {
		switch {
		case got.branchCut:
			parts = append(parts, "local branch "+b+" deleted, the remote's untouched")
		case !freeBranchRule(j.rule, j.task, j.project):
			parts = append(parts, "branch "+b+" kept")
		}
	}
	if got.inMain {
		parts = append(parts, "its commits are found nowhere else, but its work is in main by its content")
	}
	for _, k := range got.kept {
		parts = append(parts, k.String())
	}
	if len(parts) == 0 {
		return ""
	}
	text := strings.Join(parts, "; ") + " (" + freeWhy(j) + ")"
	if got.bytes > 0 {
		text += ": " + gbText(got.bytes) + " freed"
	}
	if got.worktree {
		text += ". It resumes by a fork: djinn task spawn --fork " + j.task.GetCode()
	}
	return text
}

// azimaFreeLine is the event of azima a for task t of its cascade: how far it is, and what went of t or stayed, and why.
func azimaFreeLine(a *machinev1.DiskFreeingAzima, t *planv1.Task, got freed) string {
	what := t.GetCode() + " freed"
	if len(got.kept) > 0 {
		what = t.GetCode() + " " + keptTexts(got.kept)
	}
	return fmt.Sprintf("freeing its tasks' folders: %d/%d, %s freed, %d kept; %s", a.GetDone(), a.GetTotal(),
		gbText(a.GetFreedBytes()), a.GetKept(), what)
}

// recordFreed records on j's task what went (Task.freed, its worktree and scratch cleared) and its event, and on its
// azima the cascade's line; a kept task is logged with why.
func (h *Harness) recordFreed(ctx context.Context, j freeJob, got freed, azimaLine string) {
	text := freeText(j, got)
	gone := got.gone != nil && *got.gone != j.task.GetIntegration().GetBranchGone()
	if text == "" && azimaLine == "" && !gone {
		return
	}
	if len(got.kept) > 0 {
		logx.L().Warn("kept a finished task's folders", "loop", "free", "task", j.task.GetCode(), "why", keptTexts(got.kept))
	} else {
		logx.L().Info("freed a finished task's folders", "loop", "free", "task", j.task.GetCode(), "rule", j.rule.String(),
			"freed", gbText(got.bytes), "branch_deleted", got.branchCut)
	}
	err := h.store.Tx(ctx, func(tx *store.Tx) error {
		t, err := store.Get[*planv1.Task](ctx, tx, j.task.GetId())
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		changed := false
		if got.worktree && !got.unqueued && t.GetWorktree() != "" && len(h.freeWorktrees(t)) == 0 {
			t.Worktree, changed = "", true
		}
		if got.scratch && t.GetScratch() != "" && len(h.freeScratch(t)) == 0 {
			t.Scratch, changed = "", true
		}
		if in := t.GetIntegration(); got.gone != nil && in.GetState() == planv1.IntegrationState_INTEGRATION_STATE_COMMITTED &&
			in.GetBranchGone() != *got.gone {
			t.Integration = proto.CloneOf(in)
			t.Integration.BranchGone, changed = *got.gone, true
		}
		if got.worktree || got.scratch || got.branchCut {
			f := proto.CloneOf(t.GetFreed())
			if f == nil || got.worktree || got.scratch {
				f = &planv1.Freed{Time: timestamppb.New(h.now()), BranchDeleted: f.GetBranchDeleted()}
			}
			f.Rule = max(f.GetRule(), j.rule)
			f.BranchDeleted = f.GetBranchDeleted() || got.branchCut
			if !proto.Equal(f, t.GetFreed()) {
				t.Freed, changed = f, true
			}
		}
		if err := tx.Journal(actorHarness, methodFree, t); err != nil {
			return err
		}
		if changed {
			if err := tx.Put(t); err != nil {
				return err
			}
		}
		// Kept again for the same reason, nothing freed: said already, on the task and its azima.
		again := text != "" && len(got.kept) > 0 && !got.worktree && !got.scratch && !got.branchCut && saidLast(ctx, tx, t.GetId(), text)
		if text != "" && !again {
			if err := putEvents(ctx, tx, newEvent(t.GetId(), Event{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_STATUS, Text: text})); err != nil {
				return err
			}
		}
		if azimaLine != "" && j.azima != nil && !again {
			return putEvents(ctx, tx, newEvent(j.azima.GetId(), Event{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_STATUS, Text: azimaLine}))
		}
		return nil
	})
	if err != nil {
		logx.L().Error("record a finished task's folders freed", "loop", "free", "task", j.task.GetCode(), "err", err)
	}
}

// saidLast tells whether text is the last status event of the task id: the pass that keeps the same thing for the same
// reason does not write it again, nor its azima's line (L173: "branch w13-… kept: 2 commits found neither in … nor on the remote", once every
// pass for weeks).
func saidLast(ctx context.Context, r store.Reader, id, text string) bool {
	said := false
	_ = store.Latest(ctx, r, store.Where{"task_id": id}, func(e *planv1.TaskEvent) bool {
		if e.GetKind() != planv1.TaskEventKind_TASK_EVENT_KIND_STATUS {
			return true
		}
		said = e.GetText() == text
		return false
	})
	return said
}

// methodFree journals what the freeing pass changes of a task.
const methodFree = "harness/free"

// isDir tells whether path is a folder on this machine.
func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// freedWhy says the rule that freed a task's worktree, for the refusal to continue it.
func freedWhy(r planv1.FreeRule) string {
	switch r {
	case planv1.FreeRule_FREE_RULE_GRANT:
		return "its wish being granted"
	case planv1.FreeRule_FREE_RULE_AZIMA:
		return "its azima being validated"
	case planv1.FreeRule_FREE_RULE_AGE:
		return "30 days after it ended"
	case planv1.FreeRule_FREE_RULE_CLEAN:
		return "with the other finished tasks"
	}
	return "its work settled"
}
