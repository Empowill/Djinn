package harness

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/gen/go/plan/v1/planv1connect"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/server"
	"github.com/empowill/djinn/internal/store"
	"github.com/empowill/djinn/internal/testx"
)

// env is djinn up in a test: the plan and task services on a store, behind a real Connect server.
type env struct {
	home    string
	db      *store.Store
	h       *Harness
	srv     *httptest.Server
	tasks   planv1connect.TaskServiceClient
	project planv1connect.ProjectServiceClient
	wishes  planv1connect.WishServiceClient
	plans   planv1connect.PlanServiceClient
	last    string // the wish e.wish made last

	mu  sync.Mutex
	did []string // what Djinn said it did with each answer, for the lead
}

// lastDid is what Djinn said it did with the last answer.
func (e *env) lastDid() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.did) == 0 {
		return ""
	}
	return e.did[len(e.did)-1]
}

// testProviders are the providers of a test: a watcher's waits are the test's, not a second; and no paid model. Claude,
// the provider of a project that names none, which Djinn's own workers run on (Q95), plays a script like the fake; the
// other agents refuse to start: a test that runs one sets its own.
func testProviders() map[planv1.Provider]Provider {
	providers := Providers()
	providers[planv1.Provider_PROVIDER_WATCH] = fastWatch
	providers[planv1.Provider_PROVIDER_CLAUDE] = Fake{}
	providers[planv1.Provider_PROVIDER_CODEX] = noPaidModel{}
	providers[planv1.Provider_PROVIDER_ANTIGRAVITY] = noPaidModel{}
	return providers
}

// noPaidModel is an agent a test did not set: it never starts.
type noPaidModel struct{}

func (noPaidModel) Start(context.Context, Spec) (Worker, error) {
	return nil, errors.New("no paid model in a test: set this provider in the test")
}

// fastWatch is a watcher whose command makes a paragraph after 50 ms of silence, and starts again 50 ms after it ends.
var fastWatch = Watch{Quiet: 50 * time.Millisecond, Backoff: 50 * time.Millisecond, Gap: 50 * time.Millisecond}

// up starts the services on the database in home, as djinn up does: recover, schedule, then serve.
func up(t *testing.T, home string, opts ...Option) *env {
	t.Helper()
	return upWith(t, home, testProviders(), opts...)
}

// upWith is up with these providers.
func upWith(t *testing.T, home string, providers map[planv1.Provider]Provider, opts ...Option) *env {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(home, store.File), plan.Entities()...)
	if err != nil {
		t.Fatal(err)
	}
	// No freeing pass of finished tasks' folders (Q75) unless the test asks: a kick from an azima merged would remove
	// the branches and worktrees a test reads after; free_test.go runs the pass by hand.
	h := New(db, home, providers, append([]Option{WithFreeEvery(0)}, opts...)...)
	if err := h.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.Schedule()
	e := &env{home: home, db: db, h: h}
	answered := func(ctx context.Context, q *planv1.Question) string {
		did := h.Answered(ctx, q)
		e.mu.Lock()
		e.did = append(e.did, did)
		e.mu.Unlock()
		return did
	}
	mux := http.NewServeMux()
	for prefix, handler := range plan.Handlers(db, plan.WithAnswered(answered), plan.WithEnlightened(h.Enlightened),
		plan.WithIterated(h.Iterated), plan.WithWorkers(h), plan.WithLaunch(h.LaunchPlan)) {
		mux.Handle(prefix, handler)
	}
	mux.Handle(Handler(h))
	mux.Handle(PlanHandler(h))
	var srvHandler http.Handler = mux
	srvHandler = server.WorkerContext(srvHandler, func(ctx context.Context, peerPID int, token string) context.Context {
		if caller := h.Caller(peerPID, token); caller != nil {
			return plan.WithCaller(ctx, caller)
		}
		return ctx
	})
	srv := httptest.NewServer(srvHandler)
	e.srv = srv
	e.tasks = planv1connect.NewTaskServiceClient(srv.Client(), srv.URL)
	e.project = planv1connect.NewProjectServiceClient(srv.Client(), srv.URL)
	e.wishes = planv1connect.NewWishServiceClient(srv.Client(), srv.URL)
	e.plans = planv1connect.NewPlanServiceClient(srv.Client(), srv.URL)
	t.Cleanup(e.down)
	return e
}

// down stops djinn up: the server, the workers, then the database. It may run twice.
func (e *env) down() {
	if e.db == nil {
		return
	}
	e.srv.CloseClientConnections()
	e.srv.Close()
	e.h.Close()
	e.db.Close()
	e.db = nil
}

// wish adds dir as a project and makes a wish on it. The wish it made before is paused, as three wishes at most are
// active: a test makes one per case.
func (e *env) wish(t *testing.T, dir string) (wishID, projectID string) {
	t.Helper()
	p, err := e.project.Add(t.Context(), connect.NewRequest(&planv1.ProjectServiceAddRequest{Directory: dir}))
	if err != nil {
		t.Fatal(err)
	}
	if e.last != "" {
		if _, err := e.wishes.Pause(t.Context(), connect.NewRequest(&planv1.WishServicePauseRequest{WishId: e.last})); err != nil {
			t.Fatal(err)
		}
	}
	w, err := e.wishes.Make(t.Context(), connect.NewRequest(&planv1.WishServiceMakeRequest{
		Title: "Run Djinn on itself", ProjectIds: []string{p.Msg.GetProject().GetId()},
	}))
	if err != nil {
		t.Fatal(err)
	}
	e.last = w.Msg.GetWish().GetId()
	return e.last, p.Msg.GetProject().GetId()
}

func (e *env) spawn(t *testing.T, wishID, prompt string) *planv1.Task {
	t.Helper()
	res, err := e.tasks.Spawn(t.Context(), connect.NewRequest(&planv1.TaskServiceSpawnRequest{
		WishId: wishID, Title: "Try the harness", Prompt: prompt, Provider: planv1.Provider_PROVIDER_FAKE,
	}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.GetTask()
}

// watch follows the task until its stream ends, and returns its events.
func (e *env) watch(ctx context.Context, t *testing.T, id string, after int64) []*planv1.TaskEvent {
	t.Helper()
	s, err := e.tasks.Watch(ctx, connect.NewRequest(&planv1.TaskServiceWatchRequest{TaskId: id, AfterSeq: after}))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var out []*planv1.TaskEvent
	for s.Receive() {
		out = append(out, s.Msg().GetEvent())
	}
	if err := s.Err(); err != nil && ctx.Err() == nil {
		t.Fatal(err)
	}
	return out
}

func (e *env) get(t *testing.T, id string) *planv1.Task {
	t.Helper()
	res, err := e.tasks.Get(t.Context(), connect.NewRequest(&planv1.TaskServiceGetRequest{TaskId: id}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.GetTask()
}

func eventKinds(events []*planv1.TaskEvent) []string {
	out := make([]string, len(events))
	for i, ev := range events {
		out[i] = strings.TrimPrefix(ev.GetKind().String(), "TASK_EVENT_KIND_")
	}
	return out
}

// checkSeqs fails unless the events are numbered from first, with no gap.
func checkSeqs(t *testing.T, events []*planv1.TaskEvent, first int64) {
	t.Helper()
	for i, ev := range events {
		if ev.GetSeq() != first+int64(i) {
			t.Fatalf("event %d has seq %d, want %d", i, ev.GetSeq(), first+int64(i))
		}
	}
}

func TestSpawnInGit(t *testing.T) {
	t.Parallel()
	repo := gitRepo(t)
	e := up(t, t.TempDir())
	wishID, projectID := e.wish(t, repo)

	task := e.spawn(t, wishID, "text hello\ntool Bash ls\nresult README.md\nusage 100 20 0.5")
	if task.GetCode() != "W1" || task.GetStatus() != planv1.TaskStatus_TASK_STATUS_RUNNING || task.GetProjectId() != projectID {
		t.Errorf("spawned %v", task)
	}
	wantDir := filepath.Join(e.home, "projects", projectID, "worktrees", task.GetId())
	wantScratch := filepath.Join(e.home, "scratch", projectID, task.GetId())
	if task.GetWorktree() != wantDir || task.GetScratch() != wantScratch || !strings.HasPrefix(task.GetBranch(), "w1-try-the-harness-") {
		t.Errorf("worktree %s, scratch %s on %s; want %s, %s", task.GetWorktree(), task.GetScratch(), task.GetBranch(), wantDir, wantScratch)
	}
	if _, err := os.Stat(filepath.Join(wantDir, "app", "README.md")); err != nil {
		t.Errorf("the worktree lacks the project: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wantScratch, "shot.png"), []byte("png"), 0o600); err != nil {
		t.Errorf("the scratch folder cannot be written: %v", err)
	}

	events := e.watch(t.Context(), t, task.GetId(), 0)
	want := []string{"PROMPT", "STATUS", "STATUS", "TEXT", "TOOL_CALL", "TOOL_RESULT", "USAGE", "STATUS"}
	if got := eventKinds(events); !slices.Equal(got, want) {
		t.Fatalf("events = %v\nwant %v", got, want)
	}
	checkSeqs(t, events, 1)
	if events[len(events)-1].GetText() != "done" || events[0].GetRaw() != "" {
		t.Errorf("last event %q; raw sent without --raw: %q", events[len(events)-1].GetText(), events[0].GetRaw())
	}

	done := e.get(t, task.GetId())
	if done.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE || done.GetUsage().GetCostUsd() != 0.5 ||
		done.GetUsage().GetInputTokens() != 100 || done.GetSessionId() != task.GetId() || done.GetEndTime() == nil ||
		done.GetScratch() != wantScratch {
		t.Errorf("done = %v", done)
	}
	// Resuming from a position sends only what follows.
	if rest := e.watch(t.Context(), t, task.GetId(), 6); len(rest) != 2 || rest[0].GetSeq() != 7 {
		t.Errorf("after 6: %v", eventKinds(rest))
	}

	// A second task of the wish gets the next code and its own worktree and scratch folder.
	second := e.spawn(t, wishID, "text again")
	if second.GetCode() != "W2" || second.GetWorktree() == task.GetWorktree() || second.GetScratch() == task.GetScratch() {
		t.Errorf("second task %v", second)
	}
	e.watch(t.Context(), t, second.GetId(), 0)

	// Clean removes the worktree and the scratch folder, keeps the branch, and leaves the project's folder as it was.
	cleaned, err := e.tasks.Clean(t.Context(), connect.NewRequest(&planv1.TaskServiceCleanRequest{TaskId: task.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	if cleaned.Msg.GetTask().GetWorktree() != "" || cleaned.Msg.GetTask().GetScratch() != "" {
		t.Errorf("cleaned task still has worktree %q or scratch %q", cleaned.Msg.GetTask().GetWorktree(), cleaned.Msg.GetTask().GetScratch())
	}
	if _, err := os.Stat(wantDir); !os.IsNotExist(err) {
		t.Errorf("worktree still there: %v", err)
	}
	if _, err := os.Stat(wantScratch); !os.IsNotExist(err) {
		t.Errorf("scratch folder still there: %v", err)
	}
	if out, _ := git(t.Context(), repo, "branch", "--list", task.GetBranch()); out == "" {
		t.Error("the branch went with the worktree")
	}
	if out, _ := git(t.Context(), repo, "status", "--porcelain"); out != "" {
		t.Errorf("the project's folder changed: %q", out)
	}
	if _, err := e.tasks.Clean(t.Context(), connect.NewRequest(&planv1.TaskServiceCleanRequest{TaskId: task.GetId()})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("clean twice: %v", err)
	}
}

func TestSpawnOutsideGit(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := up(t, t.TempDir())
	wishID, _ := e.wish(t, dir)
	task := e.spawn(t, wishID, "fail no tests")
	if task.GetWorktree() != "" || task.GetBranch() != "" {
		t.Errorf("a worktree outside Git: %v", task)
	}
	events := e.watch(t.Context(), t, task.GetId(), 0)
	if !strings.Contains(events[1].GetText(), "in "+dir) {
		t.Errorf("started %q, want in %s", events[1].GetText(), dir)
	}
	got := e.get(t, task.GetId())
	if got.GetStatus() != planv1.TaskStatus_TASK_STATUS_FAILED || got.GetError() != "no tests" || got.GetExitCode() != 1 {
		t.Errorf("failed task = %v", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("Djinn wrote in the project's folder: %v", entries)
	}
}

func TestSpawnRefused(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	e := up(t, t.TempDir())
	wishID, projectID := e.wish(t, t.TempDir())
	other, err := e.project.Add(t.Context(), connect.NewRequest(&planv1.ProjectServiceAddRequest{Directory: t.TempDir()}))
	if err != nil {
		t.Fatal(err)
	}
	two, err := e.wishes.Make(t.Context(), connect.NewRequest(&planv1.WishServiceMakeRequest{
		Title: "Two projects", ProjectIds: []string{projectID, other.Msg.GetProject().GetId()},
	}))
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		req  *planv1.TaskServiceSpawnRequest
		code connect.Code
	}{
		{"no title", &planv1.TaskServiceSpawnRequest{WishId: wishID}, connect.CodeInvalidArgument},
		{"unknown wish", &planv1.TaskServiceSpawnRequest{WishId: store.NewID(), Title: "x"}, connect.CodeNotFound},
		{"wish of two projects, none named", &planv1.TaskServiceSpawnRequest{WishId: two.Msg.GetWish().GetId(), Title: "x"}, connect.CodeInvalidArgument},
		{"project not of the wish", &planv1.TaskServiceSpawnRequest{WishId: wishID, Title: "x", ProjectId: store.NewID()}, connect.CodeNotFound},
	} {
		if _, err := e.tasks.Spawn(t.Context(), connect.NewRequest(tt.req)); connect.CodeOf(err) != tt.code {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.code)
		}
	}
	s, err := e.tasks.Watch(t.Context(), connect.NewRequest(&planv1.TaskServiceWatchRequest{TaskId: store.NewID()}))
	if err == nil {
		for s.Receive() {
		}
		err = s.Err()
	}
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("watch an unknown task: %v", err)
	}
}

func TestStopLongWorker(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	e := up(t, t.TempDir())
	wishID, _ := e.wish(t, t.TempDir())
	task := e.spawn(t, wishID, "text working\nsleep 1h")

	watched := make(chan []*planv1.TaskEvent)
	go func() { watched <- e.watch(context.Background(), t, task.GetId(), 0) }()
	res, err := e.tasks.Stop(t.Context(), connect.NewRequest(&planv1.TaskServiceStopRequest{TaskId: task.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Msg.GetTask(); got.GetStatus() != planv1.TaskStatus_TASK_STATUS_STOPPED || got.GetError() != "stopped on request" {
		t.Errorf("stopped task = %v", got)
	}
	select {
	case events := <-watched:
		if last := events[len(events)-1]; last.GetText() != "stopped: stopped on request" {
			t.Errorf("last event %q", last.GetText())
		}
		checkSeqs(t, events, 1)
	case <-time.After(5 * time.Second):
		t.Fatal("the watch did not end with the task")
	}
	if _, err := e.tasks.Stop(t.Context(), connect.NewRequest(&planv1.TaskServiceStopRequest{TaskId: task.GetId()})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("stop twice: %v", err)
	}
}

// TestNothingLostOnShutdown: djinn up stops while a worker runs; its task is interrupted, keeps what resuming it
// needs, and its events survive the restart. The next start resumes it, in the same task, worktree and session, and
// it finishes. A task a crash left running is resumed the same way; a planned task that no worker ever started stays
// pending across a restart.
func TestNothingLostOnShutdown(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	repo := gitRepo(t)
	home := t.TempDir()
	e := up(t, home)
	wishID, _ := e.wish(t, repo)
	task := e.spawn(t, wishID, "text halfway\nusage 10 2 0.01\nsleep 1h")
	planned := &planv1.Task{Id: "01a118d0-0000-7000-8000-000000000001", WishId: "01a118d0-0000-7000-8000-0000000000aa",
		Code: "T01", Title: "planned", Status: planv1.TaskStatus_TASK_STATUS_PENDING}
	if err := e.db.Tx(t.Context(), func(tx *store.Tx) error {
		if err := tx.Journal("test", "put", planned); err != nil {
			return err
		}
		return tx.Put(planned)
	}); err != nil {
		t.Fatal(err)
	}

	// Wait until the worker has said what it had to say before its long sleep.
	ctx, cancel := context.WithCancel(t.Context())
	s, err := e.tasks.Watch(ctx, connect.NewRequest(&planv1.TaskServiceWatchRequest{TaskId: task.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	for s.Receive() && s.Msg().GetEvent().GetKind() != planv1.TaskEventKind_TASK_EVENT_KIND_USAGE {
	}
	cancel()
	s.Close()
	e.down()
	before := storedTask(t, home, task.GetId())
	if before.GetStatus() != planv1.TaskStatus_TASK_STATUS_INTERRUPTED || before.GetProvider() != planv1.Provider_PROVIDER_FAKE ||
		before.GetSessionId() != task.GetId() || before.GetWorktree() == "" || before.GetUsage().GetCostUsd() != 0.01 {
		t.Errorf("after the stop: %v", before)
	}
	worktree := before.GetWorktree()

	e = up(t, home)
	if gotPlan, err := store.Get[*planv1.Task](t.Context(), e.db, planned.GetId()); err != nil || gotPlan.GetStatus() != planv1.TaskStatus_TASK_STATUS_PENDING {
		t.Errorf("planned task after a restart: %v, %v", gotPlan.GetStatus(), err)
	}
	events := e.watch(t.Context(), t, task.GetId(), 0)
	got := e.get(t, task.GetId())
	if got.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE || got.GetWorktree() != worktree || got.GetSessionId() != task.GetId() ||
		got.GetUsage().GetCostUsd() != 0.01 || got.GetResumes() != 0 {
		t.Errorf("after the restart: %v", got)
	}
	if _, err := os.Stat(got.GetWorktree()); err != nil {
		t.Errorf("the worktree is gone: %v", err)
	}
	want := []string{"PROMPT", "STATUS", "STATUS", "TEXT", "USAGE", "STATUS", "STATUS", "STATUS", "STATUS", "TEXT", "STATUS"}
	if got := eventKinds(events); !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	checkSeqs(t, events, 1)
	for i, prefix := range map[int]string{
		5: "interrupted", 6: "resuming: djinn restarted while the worker ran", 7: "resumed after djinn restarted",
		9: restartedLine, 10: "done",
	} {
		if !strings.HasPrefix(events[i].GetText(), prefix) {
			t.Errorf("event %d = %q, want %q", i+1, events[i].GetText(), prefix)
		}
	}
	if list := e.list(t, wishID); len(list) != 1 {
		t.Errorf("%d tasks in the wish, want the one resumed", len(list))
	}

	// A crash leaves a task running in the store: the next start marks it interrupted, then resumes it.
	crashed := proto.CloneOf(got)
	crashed.Id, crashed.Code, crashed.Status = store.NewID(), "W9", planv1.TaskStatus_TASK_STATUS_RUNNING
	crashed.EndTime, crashed.Error, crashed.Resumes = nil, "", 0
	e.down()
	putStored(t, home, crashed, "x")
	e = up(t, home)
	events = e.watch(t.Context(), t, crashed.GetId(), 0)
	after := e.get(t, crashed.GetId())
	if after.GetStatus() != planv1.TaskStatus_TASK_STATUS_DONE || after.GetWorktree() != crashed.GetWorktree() || after.GetResumes() != 0 {
		t.Errorf("crashed task after the restart: %v", after)
	}
	if got := eventKinds(events); !slices.Equal(got, []string{"PROMPT", "STATUS", "STATUS", "STATUS", "STATUS", "TEXT", "STATUS"}) {
		t.Errorf("crashed task events: %v", got)
	}
}

// putStored puts task and its prompt in the store of a djinn up that is down, as a crash left it. Put in the store of
// a djinn up that runs, a task left running without a worker is the Lamplighter's: a lost process it ends at its next
// pass, before or after the next restart (CI run 38281321513, macOS).
func putStored(t *testing.T, home string, task *planv1.Task, prompt string) {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(home, store.File), plan.Entities()...)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	putTask(t, db, task, prompt)
}

// storedTask reads a task from the store of a djinn up that is down.
func storedTask(t *testing.T, home, id string) *planv1.Task {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(home, store.File), plan.Entities()...)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := store.Get[*planv1.Task](t.Context(), db, id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// putTask writes a task as a previous djinn up left it, with its prompt as its first event.
func putTask(t *testing.T, db *store.Store, task *planv1.Task, prompt string) {
	t.Helper()
	if err := db.Tx(t.Context(), func(tx *store.Tx) error {
		if err := tx.Journal("test", "crash", task); err != nil {
			return err
		}
		if err := tx.Put(task); err != nil {
			return err
		}
		return putEvents(t.Context(), tx, newEvent(task.GetId(), Event{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_PROMPT, Text: prompt}))
	}); err != nil {
		t.Fatal(err)
	}
}

// waitFor polls cond until it holds, or fails after a few seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestWarmLeftovers: a djinn up that died leaves the worktree of a warm worker no task took; the next one removes
// it, and only it.
func TestWarmLeftovers(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	repo := gitRepo(t)
	home := t.TempDir()
	e := up(t, home)
	_, projectID := e.wish(t, repo)
	left := worktreeDir(home, projectID, store.NewID())
	taken := worktreeDir(home, projectID, store.NewID())
	if _, err := addWorktreeFrom(t.Context(), repo, left, "djinn-warm-deadbeef", "HEAD"); err != nil {
		t.Fatal(err)
	}
	if _, err := addWorktreeFrom(t.Context(), repo, taken, "w1-a-task-12345678", "HEAD"); err != nil {
		t.Fatal(err)
	}
	e.down()

	again := up(t, home)
	defer again.down()
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Errorf("the leftover stayed: %v", err)
	}
	out, err := git(t.Context(), repo, "branch", "--list", "djinn-warm-*")
	if err != nil {
		t.Fatal(err)
	}
	if out != "" {
		t.Errorf("its branch stayed: %q", out)
	}
	if _, err := os.Stat(filepath.Join(taken, "app")); err != nil {
		t.Errorf("a task's worktree was removed: %v", err)
	}
}

// TestScratch: each work task in a project gets a scratch folder under <data>/scratch/<project>/<task>, exported as
// DJINN_SCRATCH, named in its first prompt, allowed in Spec.WriteDirs, recorded on the task, kept while the task can
// continue, and cleaned with the worktree; an older task without Task.scratch gets one when resumed or continued.
func TestScratch(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	repo := gitRepo(t)
	home := t.TempDir()
	rec := promptsProvider{Provider: Fake{}, mu: &sync.Mutex{}, specs: map[string]Spec{}}
	providers := testProviders()
	providers[planv1.Provider_PROVIDER_FAKE] = rec
	e := upWith(t, home, providers)
	wishID, projectID := e.wish(t, repo)
	writeFile(t, home, filepath.Join("projects", projectID, "settings.txtpb"), lintAtCommit)

	w1 := e.spawn(t, wishID, "fail needs retry")
	wantScratch := workScratchDir(home, projectID, w1.GetId())
	if w1.GetScratch() != wantScratch {
		t.Fatalf("w1 scratch = %q, want %q", w1.GetScratch(), wantScratch)
	}
	if err := os.WriteFile(filepath.Join(wantScratch, "probe.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatalf("write in scratch folder: %v", err)
	}
	e.watch(t.Context(), t, w1.GetId(), 0)

	spec := rec.spec(w1.GetId())
	if !slices.Contains(spec.Env, "DJINN_SCRATCH="+wantScratch) {
		t.Errorf("Spec.Env missing DJINN_SCRATCH=%s: %v", wantScratch, spec.Env)
	}
	if !slices.Contains(spec.WriteDirs, wantScratch) {
		t.Errorf("Spec.WriteDirs missing %s: %v", wantScratch, spec.WriteDirs)
	}
	wantPrompt := "Your scratch folder is `" + wantScratch + "` (`$DJINN_SCRATCH`)."
	if !strings.Contains(spec.Prompt, wantPrompt) {
		t.Errorf("Spec.Prompt missing %q:\n%s", wantPrompt, spec.Prompt)
	}

	// Failed task can still be continued: its scratch folder and files stay.
	failed := e.get(t, w1.GetId())
	if failed.GetStatus() != planv1.TaskStatus_TASK_STATUS_FAILED || failed.GetScratch() != wantScratch {
		t.Errorf("failed = %v", failed)
	}
	if _, err := os.Stat(filepath.Join(wantScratch, "probe.txt")); err != nil {
		t.Errorf("scratch file removed while task can continue: %v", err)
	}

	// Cancelling the task removes its worktree and its scratch folder.
	canceled, err := e.tasks.Cancel(t.Context(), connect.NewRequest(&planv1.TaskServiceCancelRequest{
		TaskId: w1.GetId(), Note: "no longer needed",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if canceled.Msg.GetTask().GetWorktree() != "" || canceled.Msg.GetTask().GetScratch() != "" {
		t.Errorf("canceled task kept worktree %q or scratch %q", canceled.Msg.GetTask().GetWorktree(), canceled.Msg.GetTask().GetScratch())
	}
	if _, err := os.Stat(wantScratch); !os.IsNotExist(err) {
		t.Errorf("canceled task's scratch folder still on disk: %v", err)
	}

	// An older task recorded before Task.scratch existed (empty Scratch, existing Worktree) keeps working when
	// continued, gets a new scratch folder created and exported, and leaves any old folder in $HOME untouched.
	legacyHomeDir := filepath.Join(t.TempDir(), "w2-old-home-scratch")
	if err := os.MkdirAll(legacyHomeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	w2 := e.spawn(t, wishID, "text first turn")
	e.watch(t.Context(), t, w2.GetId(), 0)
	w2Scratch := workScratchDir(home, projectID, w2.GetId())
	if err := os.RemoveAll(w2Scratch); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Tx(t.Context(), func(tx *store.Tx) error {
		cur, err := store.Get[*planv1.Task](t.Context(), tx, w2.GetId())
		if err != nil {
			return err
		}
		cur.Scratch = ""
		if err := tx.Journal("test", "old", cur); err != nil {
			return err
		}
		return tx.Put(cur)
	}); err != nil {
		t.Fatal(err)
	}

	afterSeq := int64(len(e.watch(t.Context(), t, w2.GetId(), 0)))
	cont, err := e.tasks.Continue(t.Context(), connect.NewRequest(&planv1.TaskServiceContinueRequest{
		TaskId: w2.GetId(), Prompt: proto.String("text second turn"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cont.Msg.GetTask().GetWorktree() != w2.GetWorktree() || cont.Msg.GetTask().GetScratch() != w2Scratch {
		t.Errorf("continued old task: worktree %q (want %q), scratch %q (want %q)",
			cont.Msg.GetTask().GetWorktree(), w2.GetWorktree(), cont.Msg.GetTask().GetScratch(), w2Scratch)
	}
	if info, err := os.Stat(w2Scratch); err != nil || !info.IsDir() {
		t.Errorf("continued old task's scratch folder not created: %v", err)
	}
	e.watch(t.Context(), t, w2.GetId(), afterSeq)
	spec2 := rec.spec(w2.GetId())
	if !slices.Contains(spec2.Env, "DJINN_SCRATCH="+w2Scratch) || !slices.Contains(spec2.WriteDirs, w2Scratch) {
		t.Errorf("continued old task spec: env=%v writeDirs=%v", spec2.Env, spec2.WriteDirs)
	}
	if _, err := os.Stat(legacyHomeDir); err != nil {
		t.Errorf("legacy home folder was touched: %v", err)
	}
}

// setProvider sets the agent that starts the workers of kind p, or drops it when nil, while the harness runs.
func (h *Harness) setProvider(p planv1.Provider, provider Provider) {
	h.providersMu.Lock()
	defer h.providersMu.Unlock()
	if provider == nil {
		delete(h.providers, p)
		return
	}
	h.providers[p] = provider
}

// TestClip cuts a long text on a character's start, so that the store takes the event that holds it.
func TestClip(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		s    string
		keep int
	}{
		{"short", "caf\u00e9", 5},
		{"ascii cut", strings.Repeat("a", maxText+10), maxText},
		{"cut inside a character", strings.Repeat("a", maxText-1) + "\u00e9\u00e9", maxText - 1},
		{"cut inside a long character", strings.Repeat("a", maxText-2) + "\U0001F9DE", maxText - 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := clip(c.s)
			if !utf8.ValidString(got) {
				t.Errorf("clip cut inside a character: %q", got[max(0, len(got)-40):])
			}
			if !strings.HasPrefix(got, c.s[:c.keep]) || (c.keep < len(c.s) && !strings.HasSuffix(got, " bytes cut)")) {
				t.Errorf("clip kept %d bytes, want %d", len(got), c.keep)
			}
		})
	}
}
