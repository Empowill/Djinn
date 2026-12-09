package harness

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/fsx"
	"github.com/empowill/djinn/internal/logx"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/store"
)

// The teardown (L154, decision Q875 A): the command a project declares in settings.teardown, which Djinn runs once a
// task's worktree is gone, to take down what the worker left outside its processes (a stack's containers, say). It
// runs after the worktree left, whatever took it (the doors below), never in it, in the background, one at a time per
// project, from a queue of records on disk that the next djinn up runs again when a stop cuts one short.

// Why a worktree left, as DJINN_TEARDOWN_REASON tells the command.
const (
	teardownIntegrated  = "integrated"             // its work is in its wish's branch (dropWorktree)
	teardownCancelled   = "cancelled"              // its task was cancelled
	teardownCleaned     = "cleaned"                // djinn task clean
	teardownFreed       = "freed"                  // Djinn freed the disk
	teardownWishDeleted = plan.TeardownWishDeleted // its wish was deleted
	teardownGone        = plan.TeardownGone        // it was gone already: removed by hand, or while Djinn was stopped
)

// teardownLimit is how long a teardown may run before Djinn stops it: a whole stack takes ~11 s to go (L151).
const teardownLimit = 5 * time.Minute

// teardownRecord is a teardown queued, as projects/<id>/teardown/<worktree>.json records it until it has run: written
// before it starts, removed once it ended, run again by the next djinn up otherwise. It holds the command as the
// configuration said it when the worktree left, and what the command is told.
type teardownRecord struct {
	Queued     time.Time `json:"queued"`
	Project    string    `json:"project"`
	ProjectDir string    `json:"project_dir,omitempty"`
	Task       string    `json:"task"`
	Code       string    `json:"code,omitempty"`
	Wish       string    `json:"wish,omitempty"`
	Branch     string    `json:"branch,omitempty"`
	Worktree   string    `json:"worktree"`
	// Loopback is the loopback address the worktree had (127.0.0.N), empty for none: Djinn gives none to a worktree
	// yet (T134 will).
	Loopback  string `json:"loopback,omitempty"`
	ConfigRef string `json:"config_ref,omitempty"`
	Reason    string `json:"reason"`
	Command   string `json:"command"`
}

// env is what the command is told, besides Djinn's own environment.
func (r teardownRecord) env() []string {
	return []string{
		"DJINN_WORKTREE=" + r.Worktree,
		"DJINN_TASK_ID=" + r.Task,
		"DJINN_TASK_CODE=" + r.Code,
		"DJINN_WISH_ID=" + r.Wish,
		"DJINN_BRANCH=" + r.Branch,
		"DJINN_PROJECT_DIR=" + r.ProjectDir,
		"DJINN_LOOPBACK=" + r.Loopback,
		"DJINN_CONFIG_REF=" + r.ConfigRef,
		"DJINN_TEARDOWN_REASON=" + r.Reason,
	}
}

// teardowns are the projects whose queue a goroutine goes through now, guarded by mu; wg counts those goroutines,
// which Close waits for.
type teardowns struct {
	mu    sync.Mutex
	busy  map[string]bool
	wg    sync.WaitGroup
	limit time.Duration // tests; 0: teardownLimit
}

// teardownDir is the folder of the project's teardowns in Djinn's data folder home: their records, their logs, and
// where the command runs.
func teardownDir(home, projectID string) string {
	return filepath.Join(home, "projects", projectID, "teardown")
}

// teardownKey names a worktree's teardown: its folder's name, the task's ID for a worktree Djinn made. A review worker
// works in the worktree of the task it reviews: both name the same teardown, which runs once.
func teardownKey(worktree string) string {
	return filepath.Base(filepath.Clean(worktree))
}

// forgetTeardown forgets that the teardown of the worktree path ran, as Djinn makes that worktree again (a task
// resumed): its next departure runs the command again. A worktree outside Djinn's layout has none.
func forgetTeardown(path string) {
	worktrees := filepath.Dir(filepath.Clean(path))
	if filepath.Base(worktrees) != "worktrees" {
		return
	}
	_ = os.Remove(filepath.Join(filepath.Dir(worktrees), "teardown", teardownKey(path)+".log"))
}

// leaveWorktree removes the worktree path of task t, in project's repository (removeWorktree), and, once it is gone,
// queues the project's teardown for it, reason saying why it left; gone already, the reason is gone, and a prune that
// fails is no error. A worktree git keeps (changes not committed, without force) queues nothing: it goes later, by
// another door.
func (h *Harness) leaveWorktree(
	ctx context.Context, project *planv1.Project, t *planv1.Task, path string, force bool, reason string,
) error {
	_, statErr := os.Stat(path)
	if err := removeWorktree(ctx, project.GetDirectory(), path, force); err != nil {
		if !errors.Is(statErr, fs.ErrNotExist) {
			return err
		}
		// Gone already: git's record of it stays until a prune that works, and nothing is kept.
		logx.L().Warn("prune the worktree gone", "task", t.GetCode(), "worktree", path, "err", err)
	}
	if errors.Is(statErr, fs.ErrNotExist) {
		reason = teardownGone
	}
	h.queueTeardown(project, t, path, reason)
	return nil
}

// WorktreeLeft queues the teardown of the worktree of task, gone with its deleted wish (plan.WishWorkers): reason is
// wish-deleted when the wish's deletion removed it, gone when it was gone already.
func (h *Harness) WorktreeLeft(project *planv1.Project, task *planv1.Task, reason string) {
	h.queueTeardown(project, task, task.GetWorktree(), reason)
}

// queueTeardown records the teardown of the worktree path of task t, gone, and starts the project's queue: when the
// project declares one, and its teardown is not queued, nor has run, already.
func (h *Harness) queueTeardown(project *planv1.Project, t *planv1.Task, path, reason string) {
	if h.home == "" || path == "" || project.GetId() == "" {
		return
	}
	settings, err := plan.LoadSettings(h.home, project)
	if settings.Teardown == "" {
		if err != nil {
			logx.L().Warn("teardown not queued: the settings do not read", "task", t.GetCode(), "err", err)
		}
		return
	}
	dir := teardownDir(h.home, project.GetId())
	key := teardownKey(path)
	for _, ext := range []string{".json", ".log"} {
		if _, err := os.Stat(filepath.Join(dir, key+ext)); err == nil {
			return // Queued, or run, already: by the reviewed task's door, or the review's.
		}
	}
	ref := plan.ProjectConfig(h.home, project).Commit
	if ref == "" && project.GetGit() {
		ref = "HEAD" // The configuration is read in the project's folder.
	}
	rec := teardownRecord{
		Queued: time.Now(), Project: project.GetId(), ProjectDir: project.GetDirectory(), Task: t.GetId(),
		Code: t.GetCode(), Wish: t.GetWishId(), Branch: t.GetBranch(), Worktree: path, ConfigRef: ref, Reason: reason,
		Command: settings.Teardown,
	}
	b, err := json.Marshal(rec)
	if err == nil {
		if err = os.MkdirAll(dir, 0o700); err == nil {
			err = fsx.WriteAtomic(filepath.Join(dir, key+".json"), b, 0o600)
		}
	}
	if err != nil {
		logx.L().Error("teardown not queued", "task", t.GetCode(), "err", err)
		return
	}
	logx.L().Info("teardown queued", "task", t.GetCode(), "reason", reason, "worktree", path)
	h.kickTeardowns(project.GetId())
}

// kickTeardowns starts going through the project's queue, unless a goroutine does already or Djinn is closing.
func (h *Harness) kickTeardowns(projectID string) {
	td := &h.teardowns
	td.mu.Lock()
	defer td.mu.Unlock()
	if td.busy[projectID] {
		return
	}
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed || h.ctx.Err() != nil {
		return // The next djinn up runs it.
	}
	if td.busy == nil {
		td.busy = map[string]bool{}
	}
	td.busy[projectID] = true
	td.wg.Go(func() {
		defer logx.Crash("teardown", "project", projectID)
		h.teardownQueue(projectID)
	})
}

// teardownQueue runs the project's teardowns one after the other, the oldest first, until none is left or Djinn
// stops.
func (h *Harness) teardownQueue(projectID string) {
	dir := teardownDir(h.home, projectID)
	for {
		h.teardowns.mu.Lock()
		rec, path, ok := nextTeardown(dir)
		if !ok || h.ctx.Err() != nil {
			delete(h.teardowns.busy, projectID)
			h.teardowns.mu.Unlock()
			return
		}
		h.teardowns.mu.Unlock()
		h.runTeardown(rec, path)
	}
}

// nextTeardown is the oldest teardown queued in dir, and its record's path; false for none. A record that does not
// read is dropped.
func nextTeardown(dir string) (teardownRecord, string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return teardownRecord{}, "", false
	}
	type queued struct {
		rec  teardownRecord
		path string
	}
	var all []queued
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		var rec teardownRecord
		b, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(b, &rec)
		}
		if err != nil || rec.Command == "" {
			logx.L().Warn("teardown record dropped: it does not read", "path", path, "err", err)
			_ = os.Remove(path)
			continue
		}
		all = append(all, queued{rec, path})
	}
	if len(all) == 0 {
		return teardownRecord{}, "", false
	}
	first := slices.MinFunc(all, func(a, b queued) int {
		return cmp.Or(a.rec.Queued.Compare(b.rec.Queued), strings.Compare(a.path, b.path))
	})
	return first.rec, first.path, true
}

// runTeardown runs the teardown rec, recorded at path, in its folder, for the limit at most; its output goes to its
// log beside it, one line to its task's events. Ended, its record goes; cut short by Djinn's stop, it stays for the
// next djinn up. Its process is marked and tracked as Djinn's other children: it stops with Djinn.
func (h *Harness) runTeardown(rec teardownRecord, path string) {
	logPath := strings.TrimSuffix(path, ".json") + ".log"
	done := func(text string) {
		_ = os.Remove(path)
		logx.L().Info("teardown ended", "task", rec.Code, "reason", rec.Reason, "result", text)
		h.teardownLine(rec, "teardown: "+text)
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		done("not started: " + err.Error())
		return
	}
	defer log.Close()
	_, _ = fmt.Fprintf(log, "== %s teardown of %s (%s), %s: %s\n", time.Now().Format(time.RFC3339), rec.Worktree,
		rec.Reason, cmp.Or(rec.Code, rec.Task), rec.Command)
	track := func(pid int, cgroup, mark string) func() {
		return h.children.track(pid, cgroup, mark, rec.Code, "teardown", true)
	}
	args := shellArgs(rec.Command)
	start := time.Now()
	p, err := startCommand(filepath.Dir(path), args[0], args[1:], rec.env(), nil, Grace, false, 0, track)
	if err != nil {
		_, _ = fmt.Fprintf(log, "== not started: %v\n", err)
		done("not started: " + err.Error())
		return
	}
	written := make(chan struct{})
	go func() {
		defer logx.Crash("teardown output", "task", rec.Code)
		defer close(written)
		for l := range p.lines {
			_, _ = io.WriteString(log, l.text+"\n")
		}
	}()
	limit := cmp.Or(h.teardowns.limit, teardownLimit)
	timer := time.NewTimer(limit)
	defer timer.Stop()
	over := false
	select {
	case <-p.done:
	case <-timer.C:
		over = true
		p.Stop()
		<-p.done
	case <-h.ctx.Done():
		p.Stop()
		<-p.done
		<-written
		_, _ = fmt.Fprintf(log, "== cut short by Djinn's stop: the next djinn up runs it again\n")
		logx.L().Info("teardown cut short: the next djinn up runs it again", "task", rec.Code)
		return
	}
	<-written
	took := time.Since(start).Round(time.Second)
	_, _ = fmt.Fprintf(log, "== ended in %s, exit %d\n", took, p.res.ExitCode)
	switch {
	case over:
		done(fmt.Sprintf("stopped after %s, see %s", shortDuration(limit), logPath))
	case p.res.Err != nil:
		done(fmt.Sprintf("failed: %v, see %s", p.res.Err, logPath))
	case p.res.ExitCode != 0:
		done(fmt.Sprintf("exit %d, see %s", p.res.ExitCode, logPath))
	default:
		done(fmt.Sprintf("done in %d s", int(took/time.Second)))
	}
}

// shortDuration is d as a line says it: 5 min, 300 ms.
func shortDuration(d time.Duration) string {
	switch {
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%d min", d/time.Minute)
	case d >= time.Second && d%time.Second == 0:
		return fmt.Sprintf("%d s", d/time.Second)
	}
	return d.String()
}

// teardownLine writes text in the events of the teardown's task, when it still has one: a deleted wish took its
// tasks, and the log alone keeps what happened.
func (h *Harness) teardownLine(rec teardownRecord, text string) {
	if _, err := store.Get[*planv1.Task](context.Background(), h.store, rec.Task); err != nil {
		return
	}
	h.Note(rec.Task, Event{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_LOG, Text: text})
}

// recoverTeardowns, at djinn up, starts the queues the last djinn up left, then queues the teardown of each ended
// task whose worktree is gone without Djinn removing it: by hand, or while Djinn was stopped.
func (h *Harness) recoverTeardowns(ctx context.Context, tasks []*planv1.Task) {
	if h.home == "" {
		return
	}
	if dirs, err := filepath.Glob(filepath.Join(h.home, "projects", "*", "teardown", "*.json")); err == nil {
		seen := map[string]bool{}
		for _, d := range dirs {
			id := filepath.Base(filepath.Dir(filepath.Dir(d)))
			if !seen[id] {
				seen[id] = true
				h.kickTeardowns(id)
			}
		}
	}
	projects := map[string]*planv1.Project{}
	for _, t := range tasks {
		switch t.GetStatus() {
		case planv1.TaskStatus_TASK_STATUS_DONE, planv1.TaskStatus_TASK_STATUS_CANCELLED:
		default:
			continue
		}
		if t.GetWorktree() == "" || t.GetProjectId() == "" {
			continue
		}
		if _, err := os.Stat(t.GetWorktree()); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		p, ok := projects[t.GetProjectId()]
		if !ok {
			p, _ = store.Get[*planv1.Project](ctx, h.store, t.GetProjectId())
			projects[t.GetProjectId()] = p
		}
		if p != nil {
			h.queueTeardown(p, t, t.GetWorktree(), teardownGone)
		}
	}
}
