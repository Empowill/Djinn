package harness

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	machinev1 "github.com/empowill/djinn/gen/go/machine/v1"
	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/store"
)

// djinn task clean-finished (Q957): the worktrees and scratch of the finished tasks of every wish, done with their work
// settled or cancelled, removed on request, through the freeing pass's own door (freeTask): their teardown runs, their
// branches stay, and a worktree holding changes not committed stays unless forced. The window's hourglass calls it too.

// cleanMeasure is how long a dry run measures the folders it would remove, all told: past it, the bytes are a floor.
const cleanMeasure = 30 * time.Second

// cleanable tells a finished task djinn task clean-finished cleans: done with its work settled (freeSettled), or
// cancelled. Never an azima, nor a task whose work waits, merges or failed to merge, nor one failed, stopped, planned,
// paused or running: those may still be continued.
func cleanable(t *planv1.Task) bool {
	if plan.IsAzima(t) {
		return false
	}
	return freeSettled(t) || t.GetStatus() == planv1.TaskStatus_TASK_STATUS_CANCELLED
}

// cleanJobs are the finished tasks of every wish that hold a worktree or a scratch folder on disk, by code, none a
// worker runs in now.
func (h *Harness) cleanJobs(ctx context.Context, force bool) ([]freeJob, error) {
	tasks, err := store.List[*planv1.Task](ctx, h.store, nil)
	if err != nil {
		return nil, err
	}
	projects, err := store.List[*planv1.Project](ctx, h.store, nil)
	if err != nil {
		return nil, err
	}
	byProject := map[string]*planv1.Project{}
	for _, p := range projects {
		byProject[p.GetId()] = p
	}
	inUse := map[string]bool{} // A review worker works in the worktree of the task it reviews.
	for _, t := range tasks {
		if t.GetWorktree() != "" && h.running(t.GetId()) {
			inUse[filepath.Clean(t.GetWorktree())] = true
		}
	}
	var jobs []freeJob
	for _, t := range tasks {
		if !cleanable(t) || h.running(t.GetId()) {
			continue
		}
		trees := h.freeWorktrees(t)
		if slices.ContainsFunc(trees, func(p string) bool { return inUse[p] }) {
			continue
		}
		if len(trees) == 0 && len(h.freeScratch(t)) == 0 {
			continue
		}
		jobs = append(jobs, freeJob{task: t, rule: planv1.FreeRule_FREE_RULE_CLEAN, project: byProject[t.GetProjectId()], force: force})
	}
	slices.SortStableFunc(jobs, func(a, b freeJob) int {
		return cmp.Or(strings.Compare(a.task.GetWishId(), b.task.GetWishId()), plan.CompareCodes(a.task.GetCode(), b.task.GetCode()))
	})
	return jobs, nil
}

// CleanFinished removes the worktrees and scratch of the finished tasks of every wish (cleanable), or, without yes, says
// how many and how much it would: the worktrees that would stay, and why, each counted as freeTask judges them.
func (h *Harness) CleanFinished(ctx context.Context, _ string, req *planv1.TaskServiceCleanFinishedRequest) (*planv1.TaskServiceCleanFinishedResponse, error) {
	ctx = context.WithoutCancel(ctx) // Begun, a removal goes to its end though the caller leaves.
	if req.GetYes() {
		h.free.pass.Lock()
		defer h.free.pass.Unlock()
	}
	jobs, err := h.cleanJobs(ctx, req.GetForce())
	if err != nil {
		return nil, plan.Status(err)
	}
	resp := &planv1.TaskServiceCleanFinishedResponse{DryRun: !req.GetYes(), Found: int32(len(jobs))}
	floor := false
	if req.GetYes() {
		h.cleanApply(ctx, jobs, resp)
	} else {
		floor = h.cleanDryRun(ctx, jobs, resp)
	}
	resp.Text = cleanText(resp, floor, req.GetForce())
	return resp, nil
}

// cleanDryRun counts what jobs would free into resp, measuring their folders for cleanMeasure at most, and whether the
// bytes are a floor.
func (h *Harness) cleanDryRun(ctx context.Context, jobs []freeJob, resp *planv1.TaskServiceCleanFinishedResponse) bool {
	deadline := time.Now().Add(cleanMeasure)
	floor := false
	for _, j := range jobs {
		trees := h.freeWorktrees(j.task)
		if k := h.cleanKeeps(ctx, j, trees); k != nil {
			resp.Kept = append(resp.Kept, k)
			continue
		}
		resp.Cleaned++
		for _, p := range slices.Concat(trees, h.freeScratch(j.task)) {
			left := time.Until(deadline)
			if left <= 0 {
				floor = true
				break
			}
			w := walk(ctx, p, min(left, freeWalk), nil, false)
			floor = floor || w.partial
			resp.FreedBytes += w.bytes
		}
	}
	return floor
}

// cleanKeeps is why freeTask would keep j's worktree, nil when it would remove it: changes not committed (unless
// forced), or commits saved nowhere else, or a project folder not on this machine.
func (h *Harness) cleanKeeps(ctx context.Context, j freeJob, trees []string) *planv1.KeptWorktree {
	dir := j.project.GetDirectory()
	for _, wt := range trees {
		k := &planv1.KeptWorktree{TaskCode: j.task.GetCode(), Worktree: wt, Branch: j.task.GetBranch()}
		if dir == "" || !isDir(dir) {
			k.Error = keepWhy{reason: machinev1.DiskFreeingReason_DISK_FREEING_REASON_NO_PROJECT, detail: dir}.String()
			return k
		}
		why, head := holdsWork(ctx, dir, wt, h.safeTips(ctx, j.task, true), j.force)
		if why.none() || (j.force && onBranch(ctx, dir, head, j.task.GetBranch())) {
			continue
		}
		return keptWorktree(k, why)
	}
	return nil
}

// keptWorktree fills k with why its worktree stays.
func keptWorktree(k *planv1.KeptWorktree, why keepWhy) *planv1.KeptWorktree {
	switch why.reason {
	case machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNCOMMITTED:
		k.Changed = true
	case machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNPUSHED:
		k.Commits = int32(why.commits)
	default:
		k.Error = why.String()
	}
	return k
}

// cleanApply frees jobs one by one through freeTask, records each on its task, and counts into resp; the window follows
// it as a freeing pass (Freeing).
func (h *Harness) cleanApply(ctx context.Context, jobs []freeJob, resp *planv1.TaskServiceCleanFinishedResponse) {
	progress := &machinev1.DiskFreeing{Total: int32(len(jobs)), StartTime: timestamppb.New(h.now())}
	if len(jobs) > 0 {
		h.setFreeing(progress)
	}
	for _, j := range jobs {
		got := h.freeTask(ctx, j)
		h.free.mu.Lock()
		progress.Done++
		progress.FreedBytes += got.bytes
		if len(got.kept) > 0 {
			progress.Kept++
		}
		h.free.mu.Unlock()
		h.recordFreed(ctx, j, got, "")
		resp.FreedBytes += got.bytes
		if got.worktree || got.scratch {
			resp.Cleaned++
		}
		for _, k := range got.kept {
			if k.part != machinev1.DiskFreeingPart_DISK_FREEING_PART_WORKTREE {
				continue
			}
			resp.Kept = append(resp.Kept, keptWorktree(&planv1.KeptWorktree{
				TaskCode: j.task.GetCode(), Worktree: j.task.GetWorktree(), Branch: j.task.GetBranch(),
			}, k.why))
		}
	}
	if len(jobs) > 0 {
		h.free.mu.Lock()
		progress.EndTime = timestamppb.New(h.now())
		h.free.mu.Unlock()
		h.notify()
	}
}

// cleanText says resp in a few lines: how many, how much, what stayed and why, and the flag that goes on.
func cleanText(resp *planv1.TaskServiceCleanFinishedResponse, floor, force bool) string {
	if resp.GetFound() == 0 {
		return "No finished task holds a worktree or a scratch folder."
	}
	size := gbText(resp.GetFreedBytes())
	if floor {
		size = "at least " + size
	}
	var b strings.Builder
	if resp.GetDryRun() {
		fmt.Fprintf(&b, "%d finished tasks hold folders: %d would be cleaned, %s.", resp.GetFound(), resp.GetCleaned(), size)
	} else {
		fmt.Fprintf(&b, "%d of %d finished tasks cleaned: %s freed.", resp.GetCleaned(), resp.GetFound(), size)
	}
	changed := 0
	for _, k := range resp.GetKept() {
		fmt.Fprintf(&b, "\n%s keeps %s: %s", k.GetTaskCode(), k.GetWorktree(), keptReason(k))
		if k.GetChanged() {
			changed++
		}
	}
	if changed > 0 && !force {
		fmt.Fprintf(&b, "\n--force removes the %d holding changes not committed too: those changes are lost.", changed)
	}
	if resp.GetDryRun() && resp.GetCleaned() > 0 {
		b.WriteString("\nPass --yes to remove them; their branches stay.")
	}
	return b.String()
}

// keptReason says why a worktree stays, in a few words.
func keptReason(k *planv1.KeptWorktree) string {
	switch {
	case k.GetChanged():
		return "changes not committed"
	case k.GetCommits() > 0:
		return fmt.Sprintf("%d commits found neither in its branch nor on the remote", k.GetCommits())
	}
	return k.GetError()
}
