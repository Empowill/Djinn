package harness

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/store"
)

// teardownTest skips on Windows: the teardowns of these tests are sh scripts (cmd /C runs them there).
func teardownTest(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the teardowns of these tests are sh scripts")
	}
	t.Parallel()
}

// teardownSays is a teardown that writes, in out, a line per run to runs.txt: the reason and the task's code, then
// "exists" when the worktree is still there; and the DJINN_ variables it gets and the folder it runs in, to
// env-<code>.txt.
func teardownSays(out string) string {
	return `echo "$DJINN_TEARDOWN_REASON $DJINN_TASK_CODE" >> '` + out + `/runs.txt'; ` +
		`if test -e "$DJINN_WORKTREE"; then echo exists >> '` + out + `/runs.txt'; fi; ` +
		`{ env | grep '^DJINN_' | sort; echo "PWD=$(pwd)"; } > '` + out + `/env-'"$DJINN_TASK_CODE"'.txt'`
}

// withTeardown sets the project's teardown to command, in the developer's file of the integration test.
func (in *integration) withTeardown(t *testing.T, command string) {
	t.Helper()
	writeFile(t, in.home, filepath.Join("projects", in.projectID, "settings.txtpb"),
		"generated: \"gen/**\"\ngenerate: \"gen\"\ntest: \"test\"\nmerge_main: MERGE_MAIN_OFF\nteardown: "+
			strconv.Quote(command)+"\n")
}

// teardownsIdle waits until the project has no teardown queued nor running: a record whose worktree is on disk waits,
// and counts for none.
func teardownsIdle(t *testing.T, h *Harness, projectID string) {
	t.Helper()
	dir := teardownDir(h.home, projectID)
	waitFor(t, "the teardowns to end", func() bool {
		h.teardowns.mu.Lock()
		busy := h.teardowns.busy[projectID]
		h.teardowns.mu.Unlock()
		_, _, queued := nextTeardown(dir)
		return !busy && !queued
	})
}

// teardownRuns are the lines the teardown wrote to runs.txt in out.
func teardownRuns(t *testing.T, out string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(out, "runs.txt"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(b)), " ", "_"))
}

// teardownEvents are the task's events about its teardown.
func (in *integration) teardownEvents(t *testing.T, task *planv1.Task) []string {
	t.Helper()
	var out []string
	for _, text := range eventTexts(in.events(t, task)) {
		if strings.HasPrefix(text, "teardown: ") {
			out = append(out, text)
		}
	}
	return out
}

// TestTeardownDoors (L154, Q875 A): the project's teardown runs once for each door a worktree leaves by (merged,
// cleaned, cancelled, wish deleted), after it is gone, outside it, with what it is told; a worktree git keeps
// runs nothing; a second pass runs nothing again.
func TestTeardownDoors(t *testing.T) {
	teardownTest(t)
	in := integrating(t)
	out := t.TempDir()
	in.withTeardown(t, teardownSays(out))

	// Merged: its worktree leaves with the integration.
	w1 := in.finished(t, "W1", map[string]string{"app/src/a.txt": "a\n"})
	// Kept: a change not committed keeps the worktree, and the teardown waits for another door.
	w2 := in.finished(t, "W2", map[string]string{"app/src/b.txt": "b\n"})
	in.mu.Lock()
	in.afterTest = func() { writeFile(t, w2.GetWorktree(), "app/late.txt", "late\n") }
	in.mu.Unlock()
	in.pass(t, 0)
	teardownsIdle(t, in.h, in.projectID)
	if got := in.states(t, w1, w2); got != "W1 COMMITTED, W2 COMMITTED" {
		t.Fatalf("states %s", got)
	}
	if got := teardownRuns(t, out); !slices.Equal(got, []string{"integrated_W1"}) {
		t.Errorf("after the merge, runs %q; want W1's alone, its worktree gone", got)
	}
	if got := in.teardownEvents(t, w1); len(got) != 1 || !strings.HasPrefix(got[0], "teardown: done in ") {
		t.Errorf("W1's teardown events %q", got)
	}
	if exists(filepath.Join(teardownDir(in.home, in.projectID), w2.GetId()+".log")) {
		t.Error("W2's worktree, kept, ran a teardown")
	}

	// What the command is told: the worktree's path, gone; and it runs in the project's teardown folder.
	env, err := os.ReadFile(filepath.Join(out, "env-W1.txt"))
	if err != nil {
		t.Fatal(err)
	}
	project, err := store.Get[*planv1.Project](t.Context(), in.db, in.projectID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"DJINN_WORKTREE=" + w1.GetWorktree(), "DJINN_TASK_ID=" + w1.GetId(), "DJINN_TASK_CODE=W1",
		"DJINN_WISH_ID=" + in.wishID, "DJINN_BRANCH=" + w1.GetBranch(), "DJINN_PROJECT_DIR=" + project.GetDirectory(),
		"DJINN_LOOPBACK=", "DJINN_CONFIG_REF=HEAD", "DJINN_TEARDOWN_REASON=integrated",
		"PWD=" + teardownDir(in.home, in.projectID),
	} {
		if !slices.Contains(strings.Split(string(env), "\n"), want) {
			t.Errorf("the command is not told %s:\n%s", want, env)
		}
	}
	if !slices.ContainsFunc(strings.Split(string(env), "\n"), func(l string) bool { return strings.HasPrefix(l, markVar+"=") }) {
		t.Errorf("the command carries no %s: it would not stop with Djinn", markVar)
	}

	// A second pass removes nothing more: nothing runs again.
	in.pass(t, 0)
	teardownsIdle(t, in.h, in.projectID)

	// djinn task clean, then a cancellation.
	w3 := in.finished(t, "W3", nil, func(task *planv1.Task) {
		task.Status, task.Integration = planv1.TaskStatus_TASK_STATUS_FAILED, nil
	})
	if _, err := in.tasks.Clean(t.Context(), connect.NewRequest(&planv1.TaskServiceCleanRequest{TaskId: w3.GetId()})); err != nil {
		t.Fatal(err)
	}
	w4 := in.finished(t, "W4", nil, func(task *planv1.Task) {
		task.Status, task.Integration = planv1.TaskStatus_TASK_STATUS_STOPPED, nil
	})
	if _, err := in.tasks.Cancel(t.Context(), connect.NewRequest(&planv1.TaskServiceCancelRequest{TaskId: w4.GetId()})); err != nil {
		t.Fatal(err)
	}
	teardownsIdle(t, in.h, in.projectID)

	// The wish deleted: W5's worktree goes with it; W2's, kept with its change, stays and runs nothing.
	in.finished(t, "W5", nil, func(task *planv1.Task) {
		task.Status, task.Integration = planv1.TaskStatus_TASK_STATUS_FAILED, nil
	})
	if _, err := in.wishes.Delete(t.Context(), connect.NewRequest(&planv1.WishServiceDeleteRequest{WishId: in.wishID})); err != nil {
		t.Fatal(err)
	}
	teardownsIdle(t, in.h, in.projectID)
	if got := teardownRuns(t, out); !slices.Equal(got, []string{"integrated_W1", "cleaned_W3", "cancelled_W4", "wish-deleted_W5"}) {
		t.Errorf("runs %q; want one per door, each worktree gone", got)
	}
	if !exists(w2.GetWorktree()) {
		t.Error("W2's worktree, holding a change, was removed")
	}

	// W2's task went with the wish: its record waits for its worktree, which the developer removes by hand; the next
	// djinn up runs it, told it was gone.
	if !exists(filepath.Join(teardownDir(in.home, in.projectID), w2.GetId()+".json")) {
		t.Fatal("W2's worktree, kept with its deleted wish, has no teardown waiting")
	}
	in.down()
	if err := os.RemoveAll(w2.GetWorktree()); err != nil {
		t.Fatal(err)
	}
	in.restart(t)
	teardownsIdle(t, in.h, in.projectID)
	if got := teardownRuns(t, out); !slices.Equal(got[len(got)-1:], []string{"gone_W2"}) {
		t.Errorf("runs %q; want W2's last, gone", got)
	}
}

// TestTeardownFreed (L154): freeing the disk of an old task's worktree runs the teardown, told it was freed.
func TestTeardownFreed(t *testing.T) {
	teardownTest(t)
	e := newFreeEnv(t, planv1.WishState_WISH_STATE_ACTIVE)
	out := t.TempDir()
	writeFile(t, e.home, filepath.Join("projects", e.project.GetId(), "settings.txtpb"),
		"teardown: "+strconv.Quote(teardownSays(out))+"\n")
	old := e.task(t, "W2", planv1.TaskStatus_TASK_STATUS_DONE, 31*24*time.Hour, committed)
	e.h.freePass(t.Context())
	if exists(old.GetWorktree()) {
		t.Fatal("W2 keeps its worktree")
	}
	teardownsIdle(t, e.h, e.project.GetId())
	if got := teardownRuns(t, out); !slices.Equal(got, []string{"freed_W2"}) {
		t.Errorf("runs %q; want W2 freed", got)
	}
}

// TestTeardownGone (L154): a worktree removed while Djinn was stopped runs its teardown at the next djinn up, told it
// was gone, whether its task was cancelled, failed, stopped or interrupted, or left running or paused by a crash
// (Greptile, PR #70: Recover interrupts it first); the next start runs nothing again. Its name stays short: a test's
// folder with a long one reads as a key in the settings file (secretIn).
func TestTeardownGone(t *testing.T) {
	teardownTest(t)
	in := integrating(t)
	out := t.TempDir()
	in.withTeardown(t, teardownSays(out))
	var gone []*planv1.Task
	for i, status := range []planv1.TaskStatus{
		planv1.TaskStatus_TASK_STATUS_CANCELLED, planv1.TaskStatus_TASK_STATUS_FAILED,
		planv1.TaskStatus_TASK_STATUS_STOPPED, planv1.TaskStatus_TASK_STATUS_INTERRUPTED,
		planv1.TaskStatus_TASK_STATUS_STOPPED, planv1.TaskStatus_TASK_STATUS_STOPPED, // Running and paused at the crash.
	} {
		gone = append(gone, in.finished(t, "W"+strconv.Itoa(i+1), nil, func(task *planv1.Task) {
			task.Status, task.Integration = status, nil
		}))
	}
	in.down()
	// Djinn crashed while W5's worker ran and W6's was paused: their tasks say so, and no djinn up saw them since.
	for task, status := range map[*planv1.Task]planv1.TaskStatus{
		gone[4]: planv1.TaskStatus_TASK_STATUS_RUNNING, gone[5]: planv1.TaskStatus_TASK_STATUS_PAUSED,
	} {
		task.Status, task.EndTime = status, nil
		putStored(t, in.home, task, "work")
	}
	for _, task := range gone {
		if err := os.RemoveAll(task.GetWorktree()); err != nil {
			t.Fatal(err)
		}
	}
	in.restart(t)
	teardownsIdle(t, in.h, in.projectID)
	got := teardownRuns(t, out)
	slices.Sort(got)
	if want := []string{"gone_W1", "gone_W2", "gone_W3", "gone_W4", "gone_W5", "gone_W6"}; !slices.Equal(got, want) {
		t.Errorf("runs %q; want %q, run at the start", got, want)
	}
	in.restart(t)
	teardownsIdle(t, in.h, in.projectID)
	if got := teardownRuns(t, out); len(got) != len(gone) {
		t.Errorf("runs %q after a second start; want %d", got, len(gone))
	}
}

// TestTeardownOnce (Greptile, PR #70): doors that queue one worktree's teardown at once, while it runs and after it
// ended, run it once.
func TestTeardownOnce(t *testing.T) {
	teardownTest(t)
	in := integrating(t)
	out := t.TempDir()
	in.withTeardown(t, teardownSays(out))
	w1 := in.finished(t, "W1", nil, func(task *planv1.Task) {
		task.Status, task.Integration = planv1.TaskStatus_TASK_STATUS_CANCELLED, nil
	})
	if err := os.RemoveAll(w1.GetWorktree()); err != nil {
		t.Fatal(err)
	}
	project, err := store.Get[*planv1.Project](t.Context(), in.db, in.projectID)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() { in.h.WorktreeLeft(project, w1, teardownGone) })
		}
		wg.Wait()
		teardownsIdle(t, in.h, in.projectID)
	}
	if got := teardownRuns(t, out); !slices.Equal(got, []string{"gone_W1"}) {
		t.Errorf("runs %q; want one", got)
	}
}

// TestTeardownLost (Greptile, PR #70): a worktree removed while its teardown's record cannot be written keeps
// its path in its task, and the next djinn up queues the teardown, told the worktree was gone.
func TestTeardownLost(t *testing.T) {
	teardownTest(t)
	in := integrating(t)
	out := t.TempDir()
	in.withTeardown(t, teardownSays(out))
	dir := teardownDir(in.home, in.projectID)
	writeFile(t, in.home, filepath.Join("projects", in.projectID, "teardown"), "a file, not a folder\n")
	w1 := in.finished(t, "W1", nil, func(task *planv1.Task) {
		task.Status, task.Integration = planv1.TaskStatus_TASK_STATUS_FAILED, nil
	})
	if _, err := in.tasks.Clean(t.Context(), connect.NewRequest(&planv1.TaskServiceCleanRequest{TaskId: w1.GetId()})); err != nil {
		t.Fatal(err)
	}
	if exists(w1.GetWorktree()) {
		t.Fatal("W1's worktree stays")
	}
	task, err := store.Get[*planv1.Task](t.Context(), in.db, w1.GetId())
	if err != nil {
		t.Fatal(err)
	}
	if task.GetWorktree() != w1.GetWorktree() {
		t.Fatalf("W1 keeps the worktree %q; want its path, for the next djinn up", task.GetWorktree())
	}
	in.down()
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	in.restart(t)
	teardownsIdle(t, in.h, in.projectID)
	if got := teardownRuns(t, out); !slices.Equal(got, []string{"gone_W1"}) {
		t.Errorf("runs %q; want W1 gone, run at the start", got)
	}
}

// TestTeardownUnread (Greptile, PR #70): settings that do not read, as a worktree leaves, queue nothing and
// keep its path on the task; fixed, the next djinn up runs the teardown.
func TestTeardownUnread(t *testing.T) {
	teardownTest(t)
	in := integrating(t)
	out := t.TempDir()
	settings := filepath.Join("projects", in.projectID, "settings.txtpb")
	writeFile(t, in.home, settings, "teardown: \"unclosed\n")
	w1 := in.finished(t, "W1", nil, func(task *planv1.Task) {
		task.Status, task.Integration = planv1.TaskStatus_TASK_STATUS_FAILED, nil
	})
	if _, err := in.tasks.Clean(t.Context(), connect.NewRequest(&planv1.TaskServiceCleanRequest{TaskId: w1.GetId()})); err != nil {
		t.Fatal(err)
	}
	if exists(w1.GetWorktree()) {
		t.Fatal("W1's worktree stays")
	}
	task, err := store.Get[*planv1.Task](t.Context(), in.db, w1.GetId())
	if err != nil {
		t.Fatal(err)
	}
	if task.GetWorktree() != w1.GetWorktree() {
		t.Fatalf("W1 keeps the worktree %q; want its path, for the next djinn up", task.GetWorktree())
	}
	in.down()
	in.withTeardown(t, teardownSays(out))
	in.restart(t)
	teardownsIdle(t, in.h, in.projectID)
	if got := teardownRuns(t, out); !slices.Equal(got, []string{"gone_W1"}) {
		t.Errorf("runs %q; want W1 gone, run at the start", got)
	}
}

// TestTeardownLive (Greptile, PR #70): a teardown queued runs the command the settings say when its turn comes, as
// setup and the checks do: changed, the new one; turned off, none, and its task's events say so.
func TestTeardownLive(t *testing.T) {
	teardownTest(t)
	in := integrating(t)
	out := t.TempDir()
	// blocking holds the queue on the task code, until release exists; then each run says its command and its task.
	blocking := func(name, code string) string {
		return `if test "$DJINN_TASK_CODE" = ` + code + `; then touch '` + out + `/started-` + code + `'; ` +
			`while ! test -e '` + out + `/release-` + code + `'; do sleep 0.05; done; fi; ` +
			`echo "` + name + ` $DJINN_TASK_CODE" >> '` + out + `/runs.txt'`
	}
	cancel := func(code string) *planv1.Task {
		t.Helper()
		task := in.finished(t, code, nil, func(task *planv1.Task) {
			task.Status, task.Integration = planv1.TaskStatus_TASK_STATUS_STOPPED, nil
		})
		if _, err := in.tasks.Cancel(t.Context(), connect.NewRequest(&planv1.TaskServiceCancelRequest{TaskId: task.GetId()})); err != nil {
			t.Fatal(err)
		}
		return task
	}
	held := func(code, then string) *planv1.Task {
		t.Helper()
		waitFor(t, code+"'s teardown to start", func() bool { return exists(filepath.Join(out, "started-"+code)) })
		return cancel(then)
	}

	// Changed while W2 waits: W2 runs the new command.
	in.withTeardown(t, blocking("old", "W1"))
	cancel("W1")
	held("W1", "W2")
	in.withTeardown(t, `echo "new $DJINN_TASK_CODE" >> '`+out+`/runs.txt'`)
	writeFile(t, out, "release-W1", "")
	teardownsIdle(t, in.h, in.projectID)

	// Turned off while W4 waits: W4 runs nothing.
	in.withTeardown(t, blocking("old", "W3"))
	cancel("W3")
	w4 := held("W3", "W4")
	in.withTeardown(t, "")
	writeFile(t, out, "release-W3", "")
	teardownsIdle(t, in.h, in.projectID)

	if got, want := teardownRuns(t, out), []string{"old_W1", "new_W2", "old_W3"}; !slices.Equal(got, want) {
		t.Errorf("runs %q; want %q", got, want)
	}
	if got := in.teardownEvents(t, w4); !slices.Equal(got, []string{"teardown: not run: settings.teardown is not set any more"}) {
		t.Errorf("W4's teardown events %q", got)
	}
}

// TestTeardownReplayed (L154): a teardown that Djinn's stop cuts short runs again at the next djinn up, from its
// record; it never held the cancellation up.
func TestTeardownReplayed(t *testing.T) {
	teardownTest(t)
	in := integrating(t)
	out := t.TempDir()
	first := filepath.Join(out, "first")
	in.withTeardown(t, `if test -e '`+first+`'; then echo again >> '`+out+`/runs.txt'; else touch '`+first+`'; sleep 60; fi`)
	w1 := in.finished(t, "W1", nil, func(task *planv1.Task) {
		task.Status, task.Integration = planv1.TaskStatus_TASK_STATUS_STOPPED, nil
	})
	if _, err := in.tasks.Cancel(t.Context(), connect.NewRequest(&planv1.TaskServiceCancelRequest{TaskId: w1.GetId()})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the teardown to start", func() bool { return exists(first) })
	record := filepath.Join(teardownDir(in.home, in.projectID), w1.GetId()+".json")
	stopped := time.Now()
	in.down()
	if took := time.Since(stopped); took > 20*time.Second {
		t.Errorf("the stop waited %s for the teardown", took)
	}
	if !exists(record) {
		t.Fatal("the record of the teardown cut short is gone")
	}
	in.restart(t)
	teardownsIdle(t, in.h, in.projectID)
	if got := teardownRuns(t, out); !slices.Equal(got, []string{"again"}) {
		t.Errorf("runs %q; want it run again", got)
	}
	if got := in.teardownEvents(t, w1); len(got) != 1 || !strings.HasPrefix(got[0], "teardown: done in ") {
		t.Errorf("W1's teardown events %q", got)
	}
}

// TestTeardownFails (L154): a teardown that fails says so in one line of its task's events, with its log; the work was
// merged all the same, and the next teardown of the queue runs. It keeps the real limit: a failing teardown must never
// be cut short on a loaded machine (W1820: 300 ms cut it at load 60).
func TestTeardownFails(t *testing.T) {
	teardownTest(t)
	in := integrating(t)
	in.withTeardown(t, `echo "broken $DJINN_TASK_CODE"; exit 3`)
	w1 := in.finished(t, "W1", map[string]string{"app/src/a.txt": "a\n"})
	w2 := in.finished(t, "W2", map[string]string{"app/src/b.txt": "b\n"})
	in.pass(t, 0)
	if got := in.states(t, w1, w2); got != "W1 COMMITTED, W2 COMMITTED" {
		t.Fatalf("states %s", got)
	}
	teardownsIdle(t, in.h, in.projectID)
	dir := teardownDir(in.home, in.projectID)
	for _, w := range []*planv1.Task{w1, w2} {
		log := filepath.Join(dir, w.GetId()+".log")
		if got := in.teardownEvents(t, w); !slices.Equal(got, []string{"teardown: exit 3, see " + log}) {
			t.Errorf("%s's teardown events %q", w.GetCode(), got)
		}
		if b, err := os.ReadFile(log); err != nil || !strings.Contains(string(b), "broken "+w.GetCode()+"\n") {
			t.Errorf("%s's log %q, %v; want its output", w.GetCode(), b, err)
		}
	}
}

// TestTeardownTimesOut (L154): a teardown that runs past its limit is stopped, and says so in one line of its task's
// events, with its log. The limit is short: the teardown sleeps far past it, so a loaded machine cuts it all the same.
func TestTeardownTimesOut(t *testing.T) {
	teardownTest(t)
	in := integrating(t, func(h *Harness) { h.teardowns.limit = 200 * time.Millisecond })
	in.withTeardown(t, `sleep 30`)
	w1 := in.finished(t, "W1", map[string]string{"app/src/a.txt": "a\n"})
	in.pass(t, 0)
	if got := in.states(t, w1); got != "W1 COMMITTED" {
		t.Fatalf("states %s", got)
	}
	teardownsIdle(t, in.h, in.projectID)
	if got := in.teardownEvents(t, w1); !slices.Equal(got, []string{"teardown: stopped after 200ms, see " +
		filepath.Join(teardownDir(in.home, in.projectID), w1.GetId()+".log")}) {
		t.Errorf("W1's teardown events %q", got)
	}
}

// TestTeardownScript (Q875): the form the documentation recommends runs a script of the repository as committed where
// Djinn read the configuration, never the copy in the project's folder.
func TestTeardownScript(t *testing.T) {
	teardownTest(t)
	in := integrating(t)
	out := t.TempDir()
	writeFile(t, in.repo, "down.sh", "echo committed \"$1\" >> '"+out+"/runs.txt'\n")
	in.git(t, in.repo, "add", "down.sh")
	in.git(t, in.repo, "commit", "--quiet", "-m", "down")
	writeFile(t, in.repo, "down.sh", "echo copy >> '"+out+"/runs.txt'\n") // changed, not committed: never run
	in.withTeardown(t, `git -C "$DJINN_PROJECT_DIR" show "$DJINN_CONFIG_REF:down.sh" | sh -s -- "$DJINN_TASK_CODE"`)
	w1 := in.finished(t, "W1", nil, func(task *planv1.Task) {
		task.Status, task.Integration = planv1.TaskStatus_TASK_STATUS_STOPPED, nil
	})
	if _, err := in.tasks.Cancel(t.Context(), connect.NewRequest(&planv1.TaskServiceCancelRequest{TaskId: w1.GetId()})); err != nil {
		t.Fatal(err)
	}
	teardownsIdle(t, in.h, in.projectID)
	if got := teardownRuns(t, out); !slices.Equal(got, []string{"committed_W1"}) {
		t.Errorf("runs %q; want the committed script, told W1", got)
	}
}

// TestTeardownConfigRef (dolmen !3207): with a remote, the command is told in DJINN_CONFIG_REF the commit Djinn read
// the configuration on, the reference branch's at the last fetch, then the developer's config_branch once they name
// one; and DJINN_PROJECT_DIR and DJINN_WORKTREE beside it. The script the documentation recommends runs as committed
// there.
func TestTeardownConfigRef(t *testing.T) {
	teardownTest(t)
	in := integrating(t)
	out := t.TempDir()
	bare := filepath.Join(t.TempDir(), "origin.git")
	in.git(t, in.repo, "init", "--quiet", "--bare", bare)
	in.git(t, in.repo, "remote", "add", "origin", bare)
	writeFile(t, in.repo, "down.sh", "echo reference \"$1\" >> '"+out+"/runs.txt'\n")
	in.git(t, in.repo, "add", "down.sh")
	in.git(t, in.repo, "commit", "--quiet", "-m", "down")
	in.git(t, in.repo, "push", "--quiet", "origin", in.branch)
	reference := in.git(t, in.repo, "rev-parse", "refs/remotes/origin/"+in.branch)
	in.git(t, in.repo, "switch", "--quiet", "-c", "djinn/gates")
	writeFile(t, in.repo, "down.sh", "echo config_branch \"$1\" >> '"+out+"/runs.txt'\n")
	in.git(t, in.repo, "commit", "--quiet", "-am", "down on the configuration branch")
	in.git(t, in.repo, "push", "--quiet", "origin", "djinn/gates")
	gates := in.git(t, in.repo, "rev-parse", "refs/remotes/origin/djinn/gates")
	in.git(t, in.repo, "switch", "--quiet", in.branch)
	writeFile(t, in.repo, "down.sh", "echo copy >> '"+out+"/runs.txt'\n") // changed, not committed: never run
	in.withTeardown(t, teardownSays(out)+`; git -C "$DJINN_PROJECT_DIR" show "$DJINN_CONFIG_REF:down.sh" | sh -s -- "$DJINN_TASK_CODE"`)
	project, err := store.Get[*planv1.Project](t.Context(), in.db, in.projectID)
	if err != nil {
		t.Fatal(err)
	}

	cancelled := func(code, configRef string) {
		t.Helper()
		task := in.finished(t, code, nil, func(task *planv1.Task) {
			task.Status, task.Integration = planv1.TaskStatus_TASK_STATUS_STOPPED, nil
		})
		if _, err := in.tasks.Cancel(t.Context(), connect.NewRequest(&planv1.TaskServiceCancelRequest{TaskId: task.GetId()})); err != nil {
			t.Fatal(err)
		}
		teardownsIdle(t, in.h, in.projectID)
		env, err := os.ReadFile(filepath.Join(out, "env-"+code+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"DJINN_CONFIG_REF=" + configRef, "DJINN_PROJECT_DIR=" + project.GetDirectory(),
			"DJINN_WORKTREE=" + task.GetWorktree(),
		} {
			if !slices.Contains(strings.Split(string(env), "\n"), want) {
				t.Errorf("%s: the command is not told %s:\n%s", code, want, env)
			}
		}
	}
	cancelled("W1", reference)
	if err := plan.SaveDeveloperConfigBranch(in.home, in.projectID, "djinn/gates"); err != nil {
		t.Fatal(err)
	}
	cancelled("W2", gates)
	if got, want := teardownRuns(t, out), []string{
		"cancelled_W1", "reference_W1", "cancelled_W2", "config_branch_W2",
	}; !slices.Equal(got, want) {
		t.Errorf("runs %q; want %q: the script as committed on the branch Djinn read the configuration on", got, want)
	}
}
