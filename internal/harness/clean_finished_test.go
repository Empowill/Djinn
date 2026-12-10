package harness

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/store"
)

// TestFreeDoneAtWorkerEnd (Q957, the cause of its 508 worktrees): a worker that ends done with nothing to merge, no
// commit of its own, gets no integration record, so no merge removes its worktree (dropWorktree); it waited 30 days for
// the freeing pass. Now its end kicks the pass, which removes it at once, its branch kept.
func TestFreeDoneAtWorkerEnd(t *testing.T) {
	t.Parallel()
	e := up(t, t.TempDir(), WithFreeEvery(time.Hour)) // The tick never comes: only the end's kick frees it.
	repo := gitRepo(t)
	wishID, projectID := e.wish(t, repo)
	res, err := e.tasks.Spawn(t.Context(), connect.NewRequest(&planv1.TaskServiceSpawnRequest{
		WishId: wishID, ProjectId: projectID, Title: "Read the payroll", Prompt: "text Nothing to change.",
		Provider: planv1.Provider_PROVIDER_FAKE,
	}))
	if err != nil {
		t.Fatal(err)
	}
	task := res.Msg.GetTask()
	e.watch(t.Context(), t, task.GetId(), 0)
	ended, err := store.Get[*planv1.Task](t.Context(), e.db, task.GetId())
	if err != nil {
		t.Fatal(err)
	}
	wt := ended.GetWorktree()
	if ended.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE || ended.GetIntegration() != nil {
		t.Fatalf("task %v, integration %v: want done, nothing to merge", ended.GetStatus(), ended.GetIntegration())
	}
	waitFor(t, "its worktree freed", func() bool {
		got, err := store.Get[*planv1.Task](t.Context(), e.db, task.GetId())
		return err == nil && got.GetFreed().GetRule() == planv1.FreeRule_FREE_RULE_DONE && got.GetWorktree() == ""
	})
	if wt != "" && exists(wt) {
		t.Errorf("its worktree %s is still on disk", wt)
	}
	if b, _ := git(t.Context(), repo, "branch", "--list", ended.GetBranch()); b == "" {
		t.Errorf("its branch %s is gone", ended.GetBranch())
	}
}

// TestFreeDoneDropped (Q957): a task closed with djinn task done --drop loses its worktree at once, its branch and its
// commits kept; before, it waited for its azima or its wish (Q81 A).
func TestFreeDoneDropped(t *testing.T) {
	t.Parallel()
	repo := gitRepo(t)
	e := up(t, t.TempDir(), WithFreeEvery(time.Hour))
	wishID, projectID := e.wish(t, repo)
	id := store.NewID()
	branch := "w1-" + id[len(id)-8:]
	wt := worktreeDir(e.home, projectID, id)
	if _, err := addWorktreeFrom(t.Context(), repo, wt, branch, "HEAD"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, wt, "app/experiment.txt", "tried\n")
	if _, err := git(t.Context(), wt, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := git(t.Context(), wt, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-q", "-m", "try"); err != nil {
		t.Fatal(err)
	}
	putTaskInDB(t, e.db, &planv1.Task{
		Id: id, Code: "W1", Title: "W1", WishId: wishID, ProjectId: projectID, Status: planv1.TaskStatus_TASK_STATUS_STOPPED,
		Worktree: wt, Branch: branch, Scheduled: true, EndTime: timestamppb.Now(),
	})
	drop := true
	if _, err := e.tasks.Done(t.Context(), connect.NewRequest(&planv1.TaskServiceDoneRequest{
		TaskId: id, Drop: &drop, Note: "obsolete experiment",
	})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "W1's worktree freed", func() bool { return !exists(wt) })
	waitFor(t, "W1 recorded freed", func() bool {
		got, err := store.Get[*planv1.Task](t.Context(), e.db, id)
		return err == nil && got.GetFreed().GetRule() == planv1.FreeRule_FREE_RULE_DONE && !got.GetFreed().GetBranchDeleted()
	})
	if b, _ := git(t.Context(), repo, "branch", "--list", branch); b == "" {
		t.Error("W1's branch, holding its dropped commit, is gone")
	}
}

// TestFreeGrantForcesDone (Q957): a wish granted removes the worktree of its tasks done or cancelled though it holds
// changes not committed, never one holding commits off its branch saved nowhere else (a detached head); a failed,
// stopped or running task's stays, with its changes: it may still be continued.
func TestFreeGrantForcesDone(t *testing.T) {
	t.Parallel()
	e := newFreeEnv(t, planv1.WishState_WISH_STATE_GRANTED)
	dirty := func(code string, status planv1.TaskStatus, mod func(*planv1.Task)) *planv1.Task {
		task := e.emptyTask(t, code, status, time.Minute, mod)
		writeFile(t, task.GetWorktree(), "draft.txt", "not committed")
		return task
	}
	done := dirty("W1", planv1.TaskStatus_TASK_STATUS_DONE, committed)
	cancelled := dirty("W2", planv1.TaskStatus_TASK_STATUS_CANCELLED, nil)
	failed := dirty("W3", planv1.TaskStatus_TASK_STATUS_FAILED, nil)
	stopped := dirty("W4", planv1.TaskStatus_TASK_STATUS_STOPPED, nil)
	running := dirty("W5", planv1.TaskStatus_TASK_STATUS_RUNNING, nil)
	detached := dirty("W6", planv1.TaskStatus_TASK_STATUS_DONE, nil)
	if _, err := git(t.Context(), detached.GetWorktree(), "checkout", "--quiet", "--detach"); err != nil {
		t.Fatal(err)
	}
	if _, err := git(t.Context(), detached.GetWorktree(), "-c", "user.name=T", "-c", "user.email=t@example.com",
		"commit", "--quiet", "--allow-empty", "-m", "only here"); err != nil {
		t.Fatal(err)
	}

	e.h.freePass(t.Context())

	for _, gone := range []*planv1.Task{done, cancelled} {
		if exists(gone.GetWorktree()) || exists(gone.GetScratch()) {
			t.Errorf("%s keeps its worktree or scratch", gone.GetCode())
		}
		if f := e.get(t, gone).GetFreed(); f.GetRule() != planv1.FreeRule_FREE_RULE_GRANT {
			t.Errorf("%s freed = %v, want by the grant", gone.GetCode(), f)
		}
	}
	for _, kept := range []*planv1.Task{failed, stopped, running, detached} {
		if !exists(kept.GetWorktree()) || !exists(kept.GetWorktree()+"/draft.txt") {
			t.Errorf("%s lost its worktree or its changes", kept.GetCode())
		}
	}
	if e.get(t, running).GetFreed() != nil {
		t.Error("W5, running, recorded freed")
	}
}

// TestCleanFinished (Q957): djinn task clean-finished goes through every wish. A dry run removes nothing and says how
// many and how much; --yes removes the folders of the tasks done with their work settled and cancelled, their branches
// kept, a worktree holding changes kept and said; --force removes that one too. A task failed, stopped, running, planned
// or whose work merges is never touched.
func TestCleanFinished(t *testing.T) {
	t.Parallel()
	e := newFreeEnv(t, planv1.WishState_WISH_STATE_ACTIVE)
	other := &planv1.Wish{Id: store.NewID(), Title: "Billing", State: planv1.WishState_WISH_STATE_ACTIVE, ProjectIds: []string{e.project.GetId()}}
	if err := e.db.Tx(t.Context(), func(tx *store.Tx) error {
		if err := tx.Journal("test", "put", other); err != nil {
			return err
		}
		return tx.Put(other)
	}); err != nil {
		t.Fatal(err)
	}
	inOther := func(task *planv1.Task) { task.WishId = other.GetId() }
	// The freeing pass would take the done ones by itself: they are put after it looked, as a pass kept them.
	done := e.task(t, "W1", planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, committed)
	cancelled := e.emptyTask(t, "W2", planv1.TaskStatus_TASK_STATUS_CANCELLED, time.Minute, inOther)
	dirty := e.emptyTask(t, "W3", planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, inOther)
	writeFile(t, dirty.GetWorktree(), "draft.txt", "not committed")
	var untouched []*planv1.Task
	for i, status := range []planv1.TaskStatus{
		planv1.TaskStatus_TASK_STATUS_FAILED, planv1.TaskStatus_TASK_STATUS_STOPPED, planv1.TaskStatus_TASK_STATUS_RUNNING,
		planv1.TaskStatus_TASK_STATUS_PENDING, planv1.TaskStatus_TASK_STATUS_PAUSED,
	} {
		untouched = append(untouched, e.emptyTask(t, "W"+string(rune('4'+i)), status, time.Minute, nil))
	}
	untouched = append(untouched, e.task(t, "W9", planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, func(task *planv1.Task) {
		task.Integration = &planv1.TaskIntegration{State: planv1.IntegrationState_INTEGRATION_STATE_PENDING}
	}))

	clean := func(yes, force bool) *planv1.TaskServiceCleanFinishedResponse {
		t.Helper()
		resp, err := e.h.CleanFinished(t.Context(), "", &planv1.TaskServiceCleanFinishedRequest{Yes: yes, Force: force})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	dry := clean(false, false)
	if !dry.GetDryRun() || dry.GetFound() != 3 || dry.GetCleaned() != 2 || dry.GetFreedBytes() == 0 ||
		len(dry.GetKept()) != 1 || dry.GetKept()[0].GetTaskCode() != "W3" || !dry.GetKept()[0].GetChanged() {
		t.Fatalf("dry run = %v; want 3 found, 2 to clean, W3 kept for its changes", dry)
	}
	for _, want := range []string{"3 finished tasks hold folders: 2 would be cleaned", "W3 keeps", "--force", "--yes"} {
		if !strings.Contains(dry.GetText(), want) {
			t.Errorf("dry run text %q does not say %q", dry.GetText(), want)
		}
	}
	if !exists(done.GetWorktree()) || !exists(cancelled.GetScratch()) {
		t.Fatal("the dry run removed something")
	}

	got := clean(true, false)
	if got.GetDryRun() || got.GetCleaned() != 2 || got.GetFreedBytes() == 0 || len(got.GetKept()) != 1 {
		t.Errorf("clean = %v; want 2 cleaned, bytes freed, W3 kept", got)
	}
	for _, gone := range []*planv1.Task{done, cancelled} {
		if exists(gone.GetWorktree()) || exists(gone.GetScratch()) {
			t.Errorf("%s keeps its folders", gone.GetCode())
		}
		if f := e.get(t, gone).GetFreed(); f.GetRule() != planv1.FreeRule_FREE_RULE_CLEAN || f.GetBranchDeleted() {
			t.Errorf("%s freed = %v, want cleaned, branch kept", gone.GetCode(), f)
		}
		if !e.hasBranch(t, gone.GetBranch()) {
			t.Errorf("%s lost its branch", gone.GetCode())
		}
	}
	if !exists(dirty.GetWorktree() + "/draft.txt") {
		t.Fatal("W3 lost its changes without --force")
	}

	forced := clean(true, true)
	if forced.GetFound() != 1 || forced.GetCleaned() != 1 || len(forced.GetKept()) != 0 || exists(dirty.GetWorktree()) {
		t.Errorf("forced = %v; want W3 cleaned", forced)
	}
	for _, task := range untouched {
		if !exists(task.GetWorktree()) || !exists(task.GetScratch()) || e.get(t, task).GetFreed() != nil {
			t.Errorf("%s (%v) was touched", task.GetCode(), task.GetStatus())
		}
	}
	if none := clean(false, false); none.GetFound() != 0 || none.GetText() != "No finished task holds a worktree or a scratch folder." {
		t.Errorf("after = %v; want nothing left", none)
	}
}
