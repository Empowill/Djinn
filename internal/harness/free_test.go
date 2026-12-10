package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	machinev1 "github.com/empowill/djinn/gen/go/machine/v1"
	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/gitx"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/store"
)

// freeing is a harness without a scheduler on a project in a Git repository, its clock the test's, to free by hand.
type freeEnv struct {
	h       *Harness
	db      *store.Store
	home    string
	repo    string
	clock   *fakeClock
	wish    *planv1.Wish
	project *planv1.Project
	heads   map[string]string // branch -> the commit task made on it
}

func newFreeEnv(t *testing.T, state planv1.WishState) *freeEnv {
	t.Helper()
	home := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(home, store.File), plan.Entities()...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	clock := &fakeClock{at: time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)}
	h := New(db, home, testProviders(), WithClock(clock.now), WithFreeEvery(0))
	t.Cleanup(h.Close)
	e := &freeEnv{h: h, db: db, home: home, repo: gitRepo(t), clock: clock, heads: map[string]string{}}
	e.project = &planv1.Project{Id: store.NewID(), Name: "app", Directory: e.repo, Git: true}
	e.wish = &planv1.Wish{Id: store.NewID(), Title: "Payroll", State: state, ProjectIds: []string{e.project.GetId()}}
	if err := db.Tx(t.Context(), func(tx *store.Tx) error {
		if err := tx.Journal("test", "put", e.wish); err != nil {
			return err
		}
		if err := tx.Put(e.project); err != nil {
			return err
		}
		return tx.Put(e.wish)
	}); err != nil {
		t.Fatal(err)
	}
	return e
}

// task puts a finished task of the wish, ended ago, with a worktree on its branch holding one commit, and a scratch
// folder holding a file; mod changes it before it is stored.
func (e *freeEnv) task(t *testing.T, code string, status planv1.TaskStatus, ago time.Duration, mod func(*planv1.Task)) *planv1.Task {
	t.Helper()
	return e.put(t, code, status, ago, true, mod)
}

// emptyTask is task, its branch holding no commit of its own: its worker ended with nothing committed.
func (e *freeEnv) emptyTask(t *testing.T, code string, status planv1.TaskStatus, ago time.Duration, mod func(*planv1.Task)) *planv1.Task {
	t.Helper()
	return e.put(t, code, status, ago, false, mod)
}

// put is task, its branch holding one commit when commit is set. Each git costs 0.1 to 0.4 s on the Windows runner
// (W523, W1672): the commit is made by one git fast-import, on the branch the worktree is then added on, the file
// written in it there by its checkout, instead of a worktree add, a git add and a git commit.
func (e *freeEnv) put(t *testing.T, code string, status planv1.TaskStatus, ago time.Duration, commit bool, mod func(*planv1.Task)) *planv1.Task {
	t.Helper()
	id := store.NewID()
	branch := strings.ToLower(code) + "-" + id[len(id)-8:]
	wt := worktreeDir(e.home, e.project.GetId(), id)
	if err := os.MkdirAll(filepath.Dir(wt), 0o700); err != nil {
		t.Fatal(err)
	}
	args := []string{"worktree", "add", "--quiet", "-b", branch, wt, "HEAD"}
	if commit {
		e.heads[branch] = e.commit(t, branch, code)
		args = []string{"worktree", "add", "--quiet", wt, branch}
	}
	if _, err := git(t.Context(), e.repo, args...); err != nil {
		t.Fatal(err)
	}
	scratch := workScratchDir(e.home, e.project.GetId(), id)
	writeFile(t, scratch, "notes.txt", "scratch of "+code)
	task := &planv1.Task{
		Id: id, Code: code, Title: code, WishId: e.wish.GetId(), ProjectId: e.project.GetId(), Status: status,
		Worktree: wt, Scratch: scratch, Branch: branch, Scheduled: true,
		EndTime: timestamppb.New(e.clock.now().Add(-ago)),
	}
	if status == planv1.TaskStatus_TASK_STATUS_CANCELLED {
		task.Cancelled = &planv1.Cancellation{Actor: planv1.Closer_CLOSER_LEAD, CreateTime: task.GetEndTime()}
	}
	if mod != nil {
		mod(task)
	}
	putTaskInDB(t, e.db, task)
	return task
}

// commit makes, by one git fast-import, a commit on a new branch from HEAD holding a file code.txt, and returns it.
func (e *freeEnv) commit(t *testing.T, branch, code string) string {
	t.Helper()
	marks := filepath.Join(t.TempDir(), "marks")
	data := func(s string) string { return fmt.Sprintf("data %d\n%s\n", len(s), s) }
	in := fmt.Sprintf("commit refs/heads/%s\nmark :1\ncommitter Test <test@example.com> %d +0000\n%sfrom HEAD^0\nM 644 inline %s.txt\n%s",
		branch, e.clock.now().Unix(), data(code), code, data(code))
	cmd, cancel := gitx.Command(t.Context(), e.repo, "-c", "fastimport.unpackLimit=0", "fast-import", "--quiet", "--export-marks="+filepath.ToSlash(marks))
	defer cancel()
	cmd.Stdin = strings.NewReader(in)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git fast-import: %v: %s", err, out)
	}
	b, err := os.ReadFile(marks)
	if err != nil {
		t.Fatal(err)
	}
	sha, ok := strings.CutPrefix(strings.TrimSpace(string(b)), ":1 ")
	if !ok {
		t.Fatalf("marks of git fast-import: %q", b)
	}
	return sha
}

// azima puts an azima of the wish; mod changes it before it is stored.
func (e *freeEnv) azima(t *testing.T, code string, mod func(*planv1.Task)) *planv1.Task {
	t.Helper()
	a := &planv1.Task{
		Id: store.NewID(), Code: code, Title: code, WishId: e.wish.GetId(), ProjectId: e.project.GetId(),
		Kind: planv1.TaskKind_TASK_KIND_AZIMA, Status: planv1.TaskStatus_TASK_STATUS_PENDING, Azima: &planv1.Azima{},
	}
	if mod != nil {
		mod(a)
	}
	putTaskInDB(t, e.db, a)
	return a
}

// integrate makes branch integration point at task's branch: its work merged there.
func (e *freeEnv) integrate(t *testing.T, integration string, tasks ...*planv1.Task) {
	t.Helper()
	for _, task := range tasks {
		if _, err := git(t.Context(), e.repo, "branch", "-f", integration, task.GetBranch()); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *freeEnv) get(t *testing.T, task *planv1.Task) *planv1.Task {
	t.Helper()
	got, err := store.Get[*planv1.Task](t.Context(), e.db, task.GetId())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (e *freeEnv) hasBranch(t *testing.T, branch string) bool {
	t.Helper()
	return e.branches(t)[branch]
}

// branches are the local branches of the repository, read by one git.
func (e *freeEnv) branches(t *testing.T) map[string]bool {
	t.Helper()
	out, err := git(t.Context(), e.repo, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		t.Fatal(err)
	}
	has := map[string]bool{}
	for _, b := range strings.Fields(out) {
		has[b] = true
	}
	return has
}

// statusTexts are the texts of the status events of task.
func (e *freeEnv) statusTexts(t *testing.T, task *planv1.Task) []string {
	t.Helper()
	events, err := store.List[*planv1.TaskEvent](t.Context(), e.db, store.Where{"task_id": task.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ev := range events {
		if ev.GetKind() == planv1.TaskEventKind_TASK_EVENT_KIND_STATUS {
			out = append(out, ev.GetText())
		}
	}
	return out
}

// committed marks a task done with its work committed into the integration branch.
func committed(task *planv1.Task) {
	task.Integration = &planv1.TaskIntegration{State: planv1.IntegrationState_INTEGRATION_STATE_COMMITTED, Branch: "djinn/payroll"}
}

// dropped marks a task done with its work dropped (done --drop): no integration left, closed with why.
func dropped(task *planv1.Task) {
	task.Closed = &planv1.Closure{Actor: planv1.Closer_CLOSER_LEAD, CreateTime: task.GetEndTime(), Note: "not needed"}
}

// TestFreeDone (Q957): a task done with its work integrated loses its worktree and scratch at the first pass, a minute
// after its end, its branch kept: no 30 days wait any more (Q81), which left 508 worktrees on the disk.
func TestFreeDone(t *testing.T) {
	t.Parallel()
	e := newFreeEnv(t, planv1.WishState_WISH_STATE_ACTIVE)
	task := e.task(t, "W2", planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, committed)

	e.h.freePass(t.Context())

	if exists(task.GetWorktree()) || exists(task.GetScratch()) {
		t.Error("W2 keeps its folders")
	}
	if !e.hasBranch(t, task.GetBranch()) {
		t.Error("W2 lost its branch")
	}
	got := e.get(t, task)
	if got.GetWorktree() != "" || got.GetScratch() != "" {
		t.Errorf("W2 still records worktree %q, scratch %q", got.GetWorktree(), got.GetScratch())
	}
	if f := got.GetFreed(); f.GetRule() != planv1.FreeRule_FREE_RULE_DONE || f.GetBranchDeleted() {
		t.Errorf("W2 freed = %v, want as done, branch kept", f)
	}
	texts := e.statusTexts(t, task)
	if len(texts) == 0 || !strings.Contains(texts[len(texts)-1],
		"worktree and scratch freed; branch "+task.GetBranch()+" kept (it ended done, its work integrated)") {
		t.Errorf("W2 events = %q", texts)
	}
	p := e.h.Freeing()
	if p.GetTotal() != 1 || p.GetDone() != 1 || p.GetKept() != 0 || p.GetFreedBytes() == 0 || p.GetEndTime() == nil {
		t.Errorf("progress = %v, want 1 of 1 done, bytes freed, ended", p)
	}
}

// TestFreeDoneOneStatus (Q81 A, Q957): a task cancelled, done with its work not merged (red), failed or stopped is not
// freed as done: it keeps its folders a year after, and each is freed once its azima is validated. A task failed or
// stopped may be continued; a cancelled one lost its worktree when it was cancelled (Cancel).
func TestFreeDoneOneStatus(t *testing.T) {
	t.Parallel()
	day := 24 * time.Hour
	for _, c := range []struct {
		name   string
		status planv1.TaskStatus
		mod    func(*planv1.Task)
	}{
		{"cancelled", planv1.TaskStatus_TASK_STATUS_CANCELLED, nil},
		{"cancelled integrated", planv1.TaskStatus_TASK_STATUS_CANCELLED, committed},
		{"done red", planv1.TaskStatus_TASK_STATUS_DONE, func(task *planv1.Task) {
			task.Integration = &planv1.TaskIntegration{State: planv1.IntegrationState_INTEGRATION_STATE_RED, Branch: "djinn/payroll"}
		}},
		{"done merging", planv1.TaskStatus_TASK_STATUS_DONE, func(task *planv1.Task) {
			task.Integration = &planv1.TaskIntegration{State: planv1.IntegrationState_INTEGRATION_STATE_PENDING}
		}},
		{"failed", planv1.TaskStatus_TASK_STATUS_FAILED, nil},
		{"stopped", planv1.TaskStatus_TASK_STATUS_STOPPED, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newFreeEnv(t, planv1.WishState_WISH_STATE_ACTIVE)
			a := e.azima(t, "T1", func(a *planv1.Task) { a.Azima.Branch = "djinn/payroll" })
			task := e.task(t, "W1", c.status, time.Minute, func(task *planv1.Task) {
				task.PartOf = a.GetId()
				if c.mod != nil {
					c.mod(task)
				}
			})
			e.integrate(t, "djinn/payroll", task) // Its commits are in its azima's branch: only the rule keeps it.

			e.h.freePass(t.Context())
			e.clock.set(e.clock.now().Add(365 * day))
			e.h.freePass(t.Context())

			if !exists(task.GetWorktree()) || !exists(task.GetScratch()) || !e.hasBranch(t, task.GetBranch()) {
				t.Fatalf("%s freed as done", c.name)
			}
			if got := e.get(t, task); got.GetFreed() != nil {
				t.Fatalf("%s recorded freed: %v", c.name, got.GetFreed())
			}
			if c.name == "done merging" {
				return // Its work merging, no cascade frees it either.
			}

			a.Azima.Merged = &planv1.AzimaMerged{Time: timestamppb.New(e.clock.now()), MainBranch: "main"}
			putTaskInDB(t, e.db, a)
			e.h.freePass(t.Context())

			if exists(task.GetWorktree()) || exists(task.GetScratch()) || e.hasBranch(t, task.GetBranch()) {
				t.Errorf("%s of a validated azima keeps its worktree, scratch or branch", c.name)
			}
			if f := e.get(t, task).GetFreed(); f.GetRule() != planv1.FreeRule_FREE_RULE_AZIMA || !f.GetBranchDeleted() {
				t.Errorf("%s freed = %v, want by its azima, branch deleted", c.name, f)
			}
		})
	}
}

// TestFreeDoneNothingToMerge (Q957, the cause of Q957's 508 worktrees): a task done with no integration record, its
// worker ended done with no commit of its own, an investigation whose commits are never merged, a task done with its
// work dropped (done --drop), closed by hand, or done with problems, is settled: its worktree and scratch go at the
// first pass, its branch stays. Before, it waited 30 days, or its wish's grant, which a long wish never has.
func TestFreeDoneNothingToMerge(t *testing.T) {
	t.Parallel()
	e := newFreeEnv(t, planv1.WishState_WISH_STATE_ACTIVE)
	empty := e.emptyTask(t, "W1", planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, nil)
	investigation := e.task(t, "W3", planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, func(task *planv1.Task) {
		task.Kind = planv1.TaskKind_TASK_KIND_INVESTIGATION
	})
	drop := e.task(t, "W5", planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, dropped)
	byHand := e.emptyTask(t, "W6", planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, func(task *planv1.Task) {
		task.Closed = &planv1.Closure{Actor: planv1.Closer_CLOSER_DEVELOPER, CreateTime: task.GetEndTime()}
	})
	problems := e.emptyTask(t, "W7", planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, func(task *planv1.Task) {
		task.Refused = &planv1.TaskRefusals{Count: 1}
	})
	dirty := e.emptyTask(t, "W8", planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, nil)
	writeFile(t, dirty.GetWorktree(), "draft.txt", "not committed")

	e.h.freePass(t.Context())

	has := e.branches(t)
	for _, task := range []*planv1.Task{empty, investigation, drop, byHand, problems} {
		if exists(task.GetWorktree()) || exists(task.GetScratch()) {
			t.Errorf("%s keeps its folders", task.GetCode())
		}
		if !has[task.GetBranch()] {
			t.Errorf("%s lost its branch", task.GetCode())
		}
		if f := e.get(t, task).GetFreed(); f.GetRule() != planv1.FreeRule_FREE_RULE_DONE || f.GetBranchDeleted() {
			t.Errorf("%s freed = %v, want as done, branch kept", task.GetCode(), f)
		}
	}
	for task, want := range map[*planv1.Task]string{
		empty: "(it ended done, nothing to merge)", drop: "(it was closed as done, nothing to merge)",
	} {
		texts := e.statusTexts(t, task)
		if len(texts) == 0 || !strings.Contains(texts[len(texts)-1], want) {
			t.Errorf("%s events = %q, want %q", task.GetCode(), texts, want)
		}
	}
	if !exists(dirty.GetWorktree()) || !has[dirty.GetBranch()] {
		t.Error("W8 lost its changes not committed: only a grant or clean-finished --force removes them")
	}
	if texts := e.statusTexts(t, dirty); len(texts) != 1 || !strings.Contains(texts[0], "worktree kept: it holds changes not committed") {
		t.Errorf("W8 events = %q", texts)
	}
}

// TestFreeAzimaValidated (Q75): the parts of an azima merged, or closed as done by the developer, lose their worktree,
// scratch and local branch at once; a branch with commits found neither in the integration branch nor on the remote
// stays, with its worktree, and the azima's events say so; a branch on the remote goes locally only.
func TestFreeAzimaValidated(t *testing.T) {
	t.Parallel()
	e := newFreeEnv(t, planv1.WishState_WISH_STATE_ACTIVE)
	// The remote is a bare repository sharing the project's objects: W3's push is two refs, not a git push and the
	// four processes it starts (W1672). Its configuration is written, not set by git remote add.
	bare := filepath.Join(t.TempDir(), "origin.git")
	if _, err := git(t.Context(), e.repo, "init", "--quiet", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	writeFile(t, bare, "objects/info/alternates", filepath.ToSlash(filepath.Join(e.repo, ".git", "objects"))+"\n")
	// Quoted and escaped: a temporary folder may hold a quote or a backslash.
	url := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(filepath.ToSlash(bare))
	appendFile(t, filepath.Join(e.repo, ".git", "config"), "[remote \"origin\"]\n\turl = \""+url+
		"\"\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n")
	merged := e.azima(t, "T1", func(a *planv1.Task) {
		a.Azima.Merged = &planv1.AzimaMerged{Time: timestamppb.New(e.clock.now()), MainBranch: "main"}
	})
	closed := e.azima(t, "T2", func(a *planv1.Task) {
		a.Status = planv1.TaskStatus_TASK_STATUS_DONE
		a.Closed = &planv1.Closure{Actor: planv1.Closer_CLOSER_DEVELOPER, CreateTime: timestamppb.New(e.clock.now())}
	})
	open := e.azima(t, "T3", nil)
	part := func(code string, a *planv1.Task) *planv1.Task {
		return e.task(t, code, planv1.TaskStatus_TASK_STATUS_DONE, time.Hour, func(task *planv1.Task) {
			task.PartOf = a.GetId()
			task.Integration = &planv1.TaskIntegration{State: planv1.IntegrationState_INTEGRATION_STATE_COMMITTED, Branch: "djinn/payroll"}
		})
	}
	w1 := part("W1", merged)
	w2 := part("W2", merged) // Never merged nor pushed: kept.
	w3 := part("W3", closed) // Pushed, not merged: its local branch goes, the remote's stays.
	w4 := part("W4", open)
	e.integrate(t, "djinn/payroll", w1)
	pushed := e.heads[w3.GetBranch()]
	if _, err := git(t.Context(), bare, "update-ref", "refs/heads/"+w3.GetBranch(), pushed); err != nil {
		t.Fatal(err)
	}
	if _, err := git(t.Context(), e.repo, "update-ref", "refs/remotes/origin/"+w3.GetBranch(), pushed); err != nil {
		t.Fatal(err)
	}

	e.h.freePass(t.Context())

	has := e.branches(t)
	for _, gone := range []*planv1.Task{w1, w3} {
		if exists(gone.GetWorktree()) || exists(gone.GetScratch()) || has[gone.GetBranch()] {
			t.Errorf("%s keeps its worktree, scratch or branch", gone.GetCode())
		}
		if f := e.get(t, gone).GetFreed(); f.GetRule() != planv1.FreeRule_FREE_RULE_AZIMA || !f.GetBranchDeleted() {
			t.Errorf("%s freed = %v, want by its azima, branch deleted", gone.GetCode(), f)
		}
	}
	if out, _ := git(t.Context(), bare, "branch", "--list", w3.GetBranch()); out == "" {
		t.Error("the remote's branch of W3 was deleted")
	}
	if !exists(w2.GetWorktree()) || !exists(w2.GetScratch()) || !has[w2.GetBranch()] {
		t.Error("W2 lost work: its worktree, scratch or branch is gone")
	}
	if e.get(t, w2).GetFreed() != nil {
		t.Error("W2 recorded freed")
	}
	// W4, of an open azima, is done with its work integrated: its worktree goes, its branch stays (Q957).
	if exists(w4.GetWorktree()) || !has[w4.GetBranch()] {
		t.Error("W4, of an open azima, keeps its worktree or lost its branch")
	}
	if f := e.get(t, w4).GetFreed(); f.GetRule() != planv1.FreeRule_FREE_RULE_DONE || f.GetBranchDeleted() {
		t.Errorf("W4 freed = %v, want as done, branch kept", f)
	}
	texts := e.statusTexts(t, merged)
	want := []string{"freeing its tasks' folders: 1/2", "freeing its tasks' folders: 2/2"}
	if len(texts) != 2 || !strings.HasPrefix(texts[0], want[0]) || !strings.HasPrefix(texts[1], want[1]) {
		t.Fatalf("T1 events = %q, want two progress lines", texts)
	}
	if !strings.Contains(texts[0], "W1 freed") || !strings.Contains(texts[1], "1 kept; W2 worktree kept: 1 commits found neither in djinn/payroll nor on the remote") {
		t.Errorf("T1 events = %q", texts)
	}
	p := e.h.Freeing()
	if len(p.GetAzimas()) != 2 || p.GetAzimas()[0].GetAzimaId() != merged.GetId() || p.GetAzimas()[0].GetKept() != 1 ||
		p.GetAzimas()[1].GetDone() != 1 || p.GetKept() != 1 {
		t.Errorf("progress = %v", p)
	}
	wantKept := &machinev1.DiskFreeingKept{TaskId: w2.GetId(), Part: machinev1.DiskFreeingPart_DISK_FREEING_PART_WORKTREE,
		Reason: machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNPUSHED, Commits: 1,
		Detail: "1 commits found neither in djinn/payroll nor on the remote"}
	if k := p.GetAzimas()[0].GetKeptItems(); len(k) != 1 || !proto.Equal(k[0], wantKept) {
		t.Errorf("T1 kept = %v, want W2's worktree, 1 commit not pushed", k)
	}
	if k := p.GetAzimas()[1].GetKeptItems(); len(k) != 0 {
		t.Errorf("T2 kept = %v, want none", k)
	}

	// A pass right after looks at nothing again: W2 waits freeKeptAgain.
	e.h.freePass(t.Context())
	if got := e.statusTexts(t, merged); len(got) != 2 {
		t.Errorf("a second pass wrote again on T1: %q", got)
	}
}

// TestFreeGrantCascade (Q75): a wish granted frees every task of it at once, azima validated or not, and the progress
// names the wish; a worktree with changes not committed stays, with its scratch and branch, said.
func TestFreeGrantCascade(t *testing.T) {
	t.Parallel()
	e := newFreeEnv(t, planv1.WishState_WISH_STATE_GRANTED)
	a1, a2 := e.azima(t, "T1", nil), e.azima(t, "T2", nil)
	var tasks []*planv1.Task
	for i, a := range []*planv1.Task{a1, a1, a2} {
		tasks = append(tasks, e.task(t, "W"+string(rune('1'+i)), planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, func(task *planv1.Task) {
			task.PartOf = a.GetId()
			task.Integration = &planv1.TaskIntegration{State: planv1.IntegrationState_INTEGRATION_STATE_COMMITTED, Branch: "djinn/payroll"}
		}))
	}
	dirty := e.task(t, "W9", planv1.TaskStatus_TASK_STATUS_STOPPED, time.Minute, func(task *planv1.Task) { task.PartOf = a2.GetId() })
	writeFile(t, dirty.GetWorktree(), "draft.txt", "not committed")
	// W8 is part of no azima, its worktree gone already: its scratch goes, its branch, never pushed, stays.
	unpushed := e.task(t, "W8", planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, nil)
	if err := removeWorktree(t.Context(), e.repo, unpushed.GetWorktree(), false); err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks { // Merged into the project's main: none holds work any more.
		if _, err := git(t.Context(), e.repo, "merge", "--quiet", "--no-ff", "--no-edit", task.GetBranch()); err != nil {
			t.Fatal(err)
		}
	}
	e.h.Free() // The grant's kick: no loop here, the pass runs by hand.
	e.h.freePass(t.Context())

	for _, gone := range tasks {
		if exists(gone.GetWorktree()) || exists(gone.GetScratch()) || e.hasBranch(t, gone.GetBranch()) {
			t.Errorf("%s keeps its worktree, scratch or branch", gone.GetCode())
		}
		if f := e.get(t, gone).GetFreed(); f.GetRule() != planv1.FreeRule_FREE_RULE_GRANT || !f.GetBranchDeleted() {
			t.Errorf("%s freed = %v, want by the grant", gone.GetCode(), f)
		}
	}
	if !exists(dirty.GetWorktree()) || !exists(dirty.GetScratch()) || !e.hasBranch(t, dirty.GetBranch()) {
		t.Error("W9 lost its changes not committed")
	}
	if texts := e.statusTexts(t, dirty); len(texts) != 1 || !strings.Contains(texts[0], "worktree kept: it holds changes not committed") {
		t.Errorf("W9 events = %q", texts)
	}
	if exists(unpushed.GetScratch()) || !e.hasBranch(t, unpushed.GetBranch()) {
		t.Error("W8 keeps its scratch, or lost its branch not pushed")
	}
	p := e.h.Freeing()
	if p.GetTotal() != 5 || p.GetDone() != 5 || p.GetKept() != 2 || len(p.GetWishIds()) != 1 || p.GetWishIds()[0] != e.wish.GetId() {
		t.Errorf("progress = %v, want 5 done, 2 kept, the wish named", p)
	}
	a := p.GetAzimas()
	if len(a) != 3 || a[0].GetAzimaId() != "" || a[0].GetWishId() != e.wish.GetId() || a[0].GetTotal() != 1 ||
		a[1].GetAzimaId() != a1.GetId() || a[1].GetTotal() != 2 || a[2].GetTotal() != 2 || a[2].GetKept() != 1 {
		t.Fatalf("progress by azima = %v, want the tasks of no azima first, then T1 and T2", a)
	}
	if a[0].GetFreedBytes() == 0 || a[1].GetFreedBytes() == 0 {
		t.Errorf("freed bytes = %d, %d, want some", a[0].GetFreedBytes(), a[1].GetFreedBytes())
	}
	if k := a[0].GetKeptItems(); len(k) != 1 || k[0].GetTaskId() != unpushed.GetId() ||
		k[0].GetPart() != machinev1.DiskFreeingPart_DISK_FREEING_PART_BRANCH ||
		k[0].GetReason() != machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNPUSHED || k[0].GetCommits() != 1 {
		t.Errorf("W8 kept = %v, want its branch, 1 commit not pushed", k)
	}
	if k := a[2].GetKeptItems(); len(k) != 1 || k[0].GetTaskId() != dirty.GetId() ||
		k[0].GetPart() != machinev1.DiskFreeingPart_DISK_FREEING_PART_WORKTREE ||
		k[0].GetReason() != machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNCOMMITTED {
		t.Errorf("W9 kept = %v, want its worktree, changes not committed", k)
	}
}

// TestUnsavedMissingTips (W201): a safe tip that is not there saves nothing, and the count goes on without it; a tip
// to count that is not there is an error, never a count of 0 that would free its branch.
func TestUnsavedMissingTips(t *testing.T) {
	t.Parallel()
	repo := gitRepo(t)
	head, err := git(t.Context(), repo, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	work, err := git(t.Context(), repo, "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "work") // On no branch.
	if err != nil {
		t.Fatal(err)
	}
	safe := []string{"HEAD=HEAD^{commit}", "djinn/gone=refs/heads/djinn/gone^{commit}"}
	if why := unsaved(t.Context(), repo, work, safe); why.reason != machinev1.DiskFreeingReason_DISK_FREEING_REASON_UNPUSHED ||
		why.commits != 1 || why.detail != "djinn/gone" {
		t.Errorf("a commit on no branch = %+v, want 1 commit not found in djinn/gone", why)
	}
	if why := unsaved(t.Context(), repo, head, safe); !why.none() {
		t.Errorf("HEAD = %+v, want saved", why)
	}
	gone := strings.Repeat("1", len(head))
	if why := unsaved(t.Context(), repo, gone, safe); why.reason != machinev1.DiskFreeingReason_DISK_FREEING_REASON_ERROR {
		t.Errorf("a tip not there = %+v, want an error", why)
	}
}

// TestFreedContinueSaysFork (Q75): continuing a task Djinn freed is refused with the reason and the fork to run.
func TestFreedContinueSaysFork(t *testing.T) {
	t.Parallel()
	e := newFreeEnv(t, planv1.WishState_WISH_STATE_ACTIVE)
	task := e.task(t, "W1", planv1.TaskStatus_TASK_STATUS_DONE, time.Minute, committed)
	e.h.freePass(t.Context())
	got := e.get(t, task)
	gone := connect.NewError(connect.CodeFailedPrecondition, &worktreeGoneError{task: got, why: "has no worktree any more"})
	err := e.h.forkInstead(t.Context(), gone, got, "")
	for _, want := range []string{"Djinn freed it once the task was finished, its work settled", "--fork W1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal = %q, want %q", err, want)
		}
	}
}

// TestFreeOnGrant (Q75): granting a wish kicks the freeing loop, which frees its tasks at once, without its tick.
func TestFreeOnGrant(t *testing.T) {
	t.Parallel()
	repo := gitRepo(t)
	e := up(t, t.TempDir(), WithFreeEvery(time.Hour))
	wishID, projectID := e.wish(t, repo)
	id := store.NewID()
	wt := worktreeDir(e.home, projectID, id)
	if _, err := addWorktreeFrom(t.Context(), repo, wt, "w1-"+id[len(id)-8:], "HEAD"); err != nil {
		t.Fatal(err)
	}
	putTaskInDB(t, e.db, &planv1.Task{
		Id: id, Code: "W1", Title: "W1", WishId: wishID, ProjectId: projectID, Status: planv1.TaskStatus_TASK_STATUS_DONE,
		Worktree: wt, Branch: "w1-" + id[len(id)-8:], Scheduled: true, EndTime: timestamppb.Now(),
	})
	if _, err := e.wishes.Grant(t.Context(), connect.NewRequest(&planv1.WishServiceGrantRequest{WishId: wishID})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "W1's worktree freed", func() bool { return !exists(wt) })
	waitFor(t, "W1 recorded freed", func() bool {
		got, err := store.Get[*planv1.Task](t.Context(), e.db, id)
		return err == nil && got.GetFreed().GetRule() == planv1.FreeRule_FREE_RULE_GRANT && got.GetFreed().GetBranchDeleted()
	})
}
