package plan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/gen/go/plan/v1/planv1connect"
	"github.com/empowill/djinn/internal/store"
)

func (c clients) make(t *testing.T, title string, paused bool) (*planv1.Wish, error) {
	t.Helper()
	res, err := c.wishes.Make(t.Context(), connect.NewRequest(&planv1.WishServiceMakeRequest{Title: title, Paused: paused}))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetWish(), nil
}

func (c clients) list(t *testing.T) []*planv1.Wish {
	t.Helper()
	res, err := c.wishes.List(t.Context(), connect.NewRequest(&planv1.WishServiceListRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.GetWishes()
}

// put writes entities straight into the store, as the harness would.
func (c clients) put(t *testing.T, ms ...proto.Message) {
	t.Helper()
	err := c.store.Tx(t.Context(), func(tx *store.Tx) error {
		if err := tx.Journal("test", "/test", &planv1.WishServiceListRequest{}); err != nil {
			return err
		}
		for _, m := range ms {
			if err := tx.Put(m); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// order is "title:rank" for each wish, as listed.
func order(wishes []*planv1.Wish) string {
	parts := make([]string, len(wishes))
	for i, w := range wishes {
		parts[i] = w.GetTitle() + ":" + strings.TrimPrefix(w.GetState().String(), "WISH_STATE_")
		if w.GetRank() > 0 {
			parts[i] += string(rune('0' + w.GetRank())) //nolint:unconvert // rune says a character is meant.
		}
	}
	return strings.Join(parts, " ")
}

// workers records what the wishes ask of their workers.
type workers struct {
	mu      sync.Mutex
	shelved []string
	stopped []string
	wakes   int
}

func (w *workers) Shelve(_ context.Context, wishID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.shelved = append(w.shelved, wishID)
}

func (w *workers) Wake() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wakes++
}

func (w *workers) StopWish(_ context.Context, wishID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopped = append(w.stopped, wishID)
	return nil
}

func (w *workers) HasRun(_ string) bool {
	return false
}

func (w *workers) CloseOutrun(_, _ string) {}

func (w *workers) WorktreeLeft(_ *planv1.Project, _ *planv1.Task, _ string) {}

func (w *workers) Free() {}

// TestThreeWishes: there may be as many wishes as you like, and the three first are active. A fourth is made paused;
// activating one when three are active takes the third place, and pauses the third wish. A paused wish's workers
// stop.
func TestThreeWishes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	fake := &workers{}
	c := serve(t, WithWorkers(fake))
	var ids []string
	for _, title := range []string{"A", "B", "C"} {
		w, err := c.make(t, title, false)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, w.GetId())
	}
	d, err := c.make(t, "D", false)
	if err != nil || d.GetState() != planv1.WishState_WISH_STATE_PAUSED || d.GetRank() != 0 {
		t.Fatalf("a fourth wish, made paused: %v, %v", d, err)
	}
	if got := order(c.list(t)); got != "A:ACTIVE1 B:ACTIVE2 C:ACTIVE3 D:PAUSED" {
		t.Errorf("list = %s", got)
	}

	// Activating D when three are active: D takes the third place, C is paused and its workers stop.
	res, err := c.wishes.Activate(ctx, connect.NewRequest(&planv1.WishServiceActivateRequest{WishId: d.GetId()}))
	if err != nil || res.Msg.GetWish().GetRank() != 3 || len(res.Msg.GetPaused()) != 1 ||
		res.Msg.GetPaused()[0].GetId() != ids[2] {
		t.Fatalf("activate D: %v, %v", res, err)
	}
	if got := order(c.list(t)); got != "A:ACTIVE1 B:ACTIVE2 D:ACTIVE3 C:PAUSED" {
		t.Errorf("list = %s", got)
	}
	if !slices.Equal(fake.shelved, []string{ids[2]}) || fake.wakes == 0 {
		t.Errorf("shelved %v, %d wakes", fake.shelved, fake.wakes)
	}

	// Pausing B leaves its place, closes the gap in the ranks, and stops its workers.
	if _, err := c.wishes.Pause(ctx, connect.NewRequest(&planv1.WishServicePauseRequest{WishId: ids[1]})); err != nil {
		t.Fatal(err)
	}
	if got := order(c.list(t)); got != "A:ACTIVE1 D:ACTIVE2 B:PAUSED C:PAUSED" {
		t.Errorf("list = %s", got)
	}
	if !slices.Equal(fake.shelved, []string{ids[2], ids[1]}) {
		t.Errorf("shelved %v", fake.shelved)
	}
	// With a free place, an activated wish comes last, and nobody is paused.
	res, err = c.wishes.Activate(ctx, connect.NewRequest(&planv1.WishServiceActivateRequest{WishId: ids[2]}))
	if err != nil || res.Msg.GetWish().GetRank() != 3 || len(res.Msg.GetPaused()) != 0 {
		t.Fatalf("activate C: %v, %v", res, err)
	}
	// Granting A leaves its place too; a granted wish comes back with Activate.
	if _, err := c.wishes.Grant(ctx, connect.NewRequest(&planv1.WishServiceGrantRequest{WishId: ids[0]})); err != nil {
		t.Fatal(err)
	}
	if _, err := c.make(t, "E", false); err != nil {
		t.Fatal(err)
	}
	if got := order(c.list(t)); got != "D:ACTIVE1 C:ACTIVE2 E:ACTIVE3 B:PAUSED A:GRANTED" {
		t.Errorf("list = %s", got)
	}
	if _, err := c.wishes.Pause(ctx, connect.NewRequest(&planv1.WishServicePauseRequest{WishId: ids[0]})); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("pause a granted wish: %v", err)
	}
	a, err := c.wishes.Activate(ctx, connect.NewRequest(&planv1.WishServiceActivateRequest{WishId: ids[0]}))
	if err != nil || a.Msg.GetWish().GetGrantTime() != nil || a.Msg.GetWish().GetRank() != 3 {
		t.Errorf("activate a granted wish: %v, %v", a, err)
	}
	// E, pushed past the third place, comes first among the paused wishes.
	if got := order(c.list(t)); got != "D:ACTIVE1 C:ACTIVE2 A:ACTIVE3 E:PAUSED B:PAUSED" {
		t.Errorf("list = %s", got)
	}
}

// TestDeleteWish: deleting a wish stops its workers, and takes its tasks, their events, its questions and its
// blocks with it; the other wishes keep theirs, and close the gap in the ranks. The one lead keeps running.
func TestDeleteWish(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	fake := &workers{}
	leads := &fakeLeads{}
	c := serve(t, WithWorkers(fake), WithLeads(leads))
	a, err := c.make(t, "A", false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.make(t, "B", false)
	if err != nil {
		t.Fatal(err)
	}
	of := func(wishID string) (*planv1.Task, *planv1.TaskEvent, *planv1.Question, *planv1.Block) {
		task := &planv1.Task{Id: store.NewID(), WishId: wishID, Code: "W1", Title: "work", Status: planv1.TaskStatus_TASK_STATUS_DONE,
			Worktree: "/somewhere", SessionId: "s"}
		return task, &planv1.TaskEvent{Id: store.NewID(), TaskId: task.GetId(), Seq: 1, Text: "hi"},
			&planv1.Question{Id: store.NewID(), WishId: wishID, Code: "Q01", Text: "why?"},
			&planv1.Block{Id: store.NewID(), WishId: wishID, Kind: "report", Content: "done"}
	}
	at, ae, aq, ab := of(a.GetId())
	bt, be, bq, bb := of(b.GetId())
	item := &planv1.InboxItem{Id: store.NewID(), WishId: a.GetId(), Text: "x", State: planv1.InboxState_INBOX_STATE_ROUTED}
	c.put(t, at, ae, aq, ab, bt, be, bq, bb, item)
	if _, _, _, err := leads.Open(LeadTerminal, "claude --resume "+session, t.TempDir(), session); err != nil {
		t.Fatal(err)
	}

	res, err := c.wishes.Delete(ctx, connect.NewRequest(&planv1.WishServiceDeleteRequest{WishId: a.GetId()}))
	if err != nil || res.Msg.GetTasks() != 1 || res.Msg.GetQuestions() != 1 || res.Msg.GetBlocks() != 1 {
		t.Fatalf("delete: %v, %v", res, err)
	}
	if !slices.Equal(fake.stopped, []string{a.GetId()}) || !slices.Equal(fake.shelved, []string{a.GetId()}) {
		t.Errorf("stopped %v, shelved %v", fake.stopped, fake.shelved)
	}
	if _, runs := leads.running[LeadTerminal]; !runs || len(leads.closed) != 0 {
		t.Errorf("closed %v, running %v", leads.closed, leads.running)
	}
	if res.Msg.GetWorktreesRemoved() != 0 || len(res.Msg.GetKept()) != 0 {
		t.Errorf("a worktree no longer on disk: removed %d, kept %v", res.Msg.GetWorktreesRemoved(), res.Msg.GetKept())
	}
	gone := func(name string, get func() error) {
		t.Helper()
		if err := get(); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s still there: %v", name, err)
		}
	}
	gone("wish", func() error { _, err := store.Get[*planv1.Wish](ctx, c.store, a.GetId()); return err })
	gone("task", func() error { _, err := store.Get[*planv1.Task](ctx, c.store, at.GetId()); return err })
	gone("event", func() error { _, err := store.Get[*planv1.TaskEvent](ctx, c.store, ae.GetId()); return err })
	gone("question", func() error { _, err := store.Get[*planv1.Question](ctx, c.store, aq.GetId()); return err })
	gone("block", func() error { _, err := store.Get[*planv1.Block](ctx, c.store, ab.GetId()); return err })
	for _, m := range []string{bt.GetId(), be.GetId()} {
		if _, err := store.Get[*planv1.Task](ctx, c.store, m); m == bt.GetId() && err != nil {
			t.Errorf("B's task: %v", err)
		}
	}
	if _, err := store.Get[*planv1.TaskEvent](ctx, c.store, be.GetId()); err != nil {
		t.Errorf("B's event: %v", err)
	}
	if got, _ := store.Get[*planv1.InboxItem](ctx, c.store, item.GetId()); got.GetWishId() != "" {
		t.Errorf("the inbox item still names the wish: %v", got)
	}
	if got := order(c.list(t)); got != "B:ACTIVE1" {
		t.Errorf("list = %s", got)
	}
	if _, err := c.wishes.Delete(ctx, connect.NewRequest(&planv1.WishServiceDeleteRequest{WishId: a.GetId()})); code(err) != connect.CodeNotFound {
		t.Errorf("delete again: %v", err)
	}
}

// TestRank: the active wishes are ranked by hand, the first has priority.
func TestRank(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	c := serve(t)
	var ids []string
	for _, title := range []string{"A", "B", "C"} {
		w, err := c.make(t, title, false)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, w.GetId())
	}
	move := func(id string, to int32) (string, error) {
		t.Helper()
		res, err := c.wishes.Move(ctx, connect.NewRequest(&planv1.WishServiceMoveRequest{WishId: id, To: to}))
		if err != nil {
			return "", err
		}
		return order(res.Msg.GetWishes()), nil
	}
	if got, err := move(ids[2], 1); err != nil || got != "C:ACTIVE1 A:ACTIVE2 B:ACTIVE3" {
		t.Errorf("move C to 1: %s, %v", got, err)
	}
	if got, err := move(ids[2], 9); err != nil || got != "A:ACTIVE1 B:ACTIVE2 C:ACTIVE3" {
		t.Errorf("move C beyond the last: %s, %v", got, err)
	}
	if got, err := move(ids[0], 2); err != nil || got != "B:ACTIVE1 A:ACTIVE2 C:ACTIVE3" {
		t.Errorf("move A to 2: %s, %v", got, err)
	}
	active, err := ActiveWishes(ctx, c.store)
	if err != nil || order(active) != "B:ACTIVE1 A:ACTIVE2 C:ACTIVE3" {
		t.Errorf("ActiveWishes = %s, %v", order(active), err)
	}
	if _, err := move(ids[0], 0); code(err) != connect.CodeInvalidArgument {
		t.Errorf("move to 0: %v", err)
	}
	if _, err := c.wishes.Pause(ctx, connect.NewRequest(&planv1.WishServicePauseRequest{WishId: ids[0]})); err != nil {
		t.Fatal(err)
	}
	// A paused wish moved among the three first becomes active there; the third is paused.
	if got, err := move(ids[0], 1); err != nil || got != "A:ACTIVE1 B:ACTIVE2 C:ACTIVE3" {
		t.Errorf("move a paused wish to 1: %s, %v", got, err)
	}
	if _, err := c.wishes.Pause(ctx, connect.NewRequest(&planv1.WishServicePauseRequest{WishId: ids[0]})); err != nil {
		t.Fatal(err)
	}

	// A wish stored before states and ranks is active, after the ranked ones; it counts in the three.
	legacy := &planv1.Wish{Id: store.NewID(), Title: "Old", CreateTime: timestamppb.Now()}
	c.put(t, legacy)
	if active, _ := ActiveWishes(ctx, c.store); order(active) != "B:ACTIVE1 C:ACTIVE2 Old:UNSPECIFIED" {
		t.Errorf("with an old wish: %s", order(active))
	}
	if d, err := c.make(t, "D", false); err != nil || d.GetState() != planv1.WishState_WISH_STATE_PAUSED {
		t.Errorf("a fourth beside an old wish: %v, %v", d, err)
	}
	if got, err := move(legacy.GetId(), 1); err != nil || got != "Old:ACTIVE1 B:ACTIVE2 C:ACTIVE3" {
		t.Errorf("move the old wish: %s, %v", got, err)
	}
	// D, paused, moved to the first place: active first, and C, pushed past the third place, paused.
	d := wishTitled(t, c, "D")
	res, err := c.wishes.Move(ctx, connect.NewRequest(&planv1.WishServiceMoveRequest{WishId: d.GetId(), To: 1}))
	if err != nil || order(res.Msg.GetWishes()) != "D:ACTIVE1 Old:ACTIVE2 B:ACTIVE3" || len(res.Msg.GetPaused()) != 1 ||
		res.Msg.GetPaused()[0].GetId() != ids[2] {
		t.Errorf("move D to 1: %v, %v", res, err)
	}
}

func TestReady(t *testing.T) {
	t.Parallel()
	task := func(s planv1.TaskStatus) *planv1.Task { return &planv1.Task{Status: s} }
	done := task(planv1.TaskStatus_TASK_STATUS_DONE)
	open := &planv1.Question{}
	answered := &planv1.Question{Answer: &planv1.Answer{Choice: planv1.Choice_CHOICE_YES}}
	for _, tt := range []struct {
		name      string
		tasks     []*planv1.Task
		questions []*planv1.Question
		want      bool
	}{
		{"no task", nil, nil, false},
		{"all done", []*planv1.Task{done, task(planv1.TaskStatus_TASK_STATUS_STOPPED)}, []*planv1.Question{answered}, true},
		{"an open question", []*planv1.Task{done}, []*planv1.Question{answered, open}, false},
		{"a task waiting for an answer", []*planv1.Task{done, task(planv1.TaskStatus_TASK_STATUS_WAITING)}, nil, false},
		{"a failed task", []*planv1.Task{done, task(planv1.TaskStatus_TASK_STATUS_FAILED)}, nil, false},
		// Cut short and left so: Djinn resumes every task it can, so this one is history.
		{"an interrupted task", []*planv1.Task{task(planv1.TaskStatus_TASK_STATUS_INTERRUPTED)}, nil, true},
		{"a running task", []*planv1.Task{task(planv1.TaskStatus_TASK_STATUS_RUNNING)}, nil, false},
		{"a planned task", []*planv1.Task{task(planv1.TaskStatus_TASK_STATUS_PENDING)}, nil, false},
		{"a task Djinn resumes", []*planv1.Task{done, task(planv1.TaskStatus_TASK_STATUS_RESUMING)}, nil, false},
		{"an interrupted task resumed as a fork, done", []*planv1.Task{
			{Id: "1", WishId: "w", Code: "W1", Status: planv1.TaskStatus_TASK_STATUS_INTERRUPTED},
			{Id: "5", WishId: "w", Code: "W5", ForkOf: "W1", Status: planv1.TaskStatus_TASK_STATUS_DONE},
		}, nil, true},
		{"an interrupted task resumed as a fork that runs", []*planv1.Task{
			{Id: "1", WishId: "w", Code: "W1", Status: planv1.TaskStatus_TASK_STATUS_INTERRUPTED},
			{Id: "5", WishId: "w", Code: "W5", ForkOf: "W1", Status: planv1.TaskStatus_TASK_STATUS_RUNNING},
		}, nil, false},
		{"an interrupted task and a fork of another", []*planv1.Task{
			{Id: "1", WishId: "w", Code: "W1", Status: planv1.TaskStatus_TASK_STATUS_INTERRUPTED},
			{Id: "5", WishId: "w", Code: "W5", ForkOf: "W2", Status: planv1.TaskStatus_TASK_STATUS_DONE},
		}, nil, true},
		// W507: a research worker whose permissions refused 6 calls ended done, saying it could not do its job.
		{"a task done with refused calls", []*planv1.Task{
			{Id: "1", WishId: "w", Code: "W1", Status: planv1.TaskStatus_TASK_STATUS_DONE, Refused: &planv1.TaskRefusals{Count: 6, Names: []string{"Read", "Glob"}}},
		}, nil, false},
		{"a task done with refused calls, marked done since", []*planv1.Task{
			{Id: "1", WishId: "w", Code: "W1", Status: planv1.TaskStatus_TASK_STATUS_DONE, Refused: &planv1.TaskRefusals{Count: 6},
				Closed: &planv1.Closure{Actor: planv1.Closer_CLOSER_DEVELOPER}},
		}, nil, true},
		{"a draft azima does not count towards ready", []*planv1.Task{
			{Id: "1", WishId: "w", Code: "T1", Kind: planv1.TaskKind_TASK_KIND_AZIMA, Status: planv1.TaskStatus_TASK_STATUS_PENDING, Draft: true},
		}, nil, false},
		{"a draft azima does not block ready when work is done", []*planv1.Task{
			done,
			{Id: "1", WishId: "w", Code: "T1", Kind: planv1.TaskKind_TASK_KIND_AZIMA, Status: planv1.TaskStatus_TASK_STATUS_PENDING, Draft: true},
		}, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Ready(tt.tasks, tt.questions); got != tt.want {
				t.Errorf("Ready = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestGrant: Djinn proposes a ready wish, never grants it; the user grants it, ready or not.
func TestGrant(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	c := serve(t)
	w, err := c.make(t, "Ship", false)
	if err != nil {
		t.Fatal(err)
	}
	other, err := c.make(t, "Other", false)
	if err != nil {
		t.Fatal(err)
	}
	ready := func() bool {
		t.Helper()
		i := slices.IndexFunc(c.list(t), func(l *planv1.Wish) bool { return l.GetId() == w.GetId() })
		snap, err := c.wishes.Snapshot(ctx, connect.NewRequest(&planv1.WishServiceSnapshotRequest{WishId: w.GetId()}))
		if err != nil {
			t.Fatal(err)
		}
		if listed := c.list(t)[i].GetReady(); listed != snap.Msg.GetExport().GetWish().GetReady() {
			t.Errorf("List says ready %v, Snapshot %v", listed, !listed)
		}
		return snap.Msg.GetExport().GetWish().GetReady()
	}
	if ready() {
		t.Error("a wish without task is ready")
	}
	task := &planv1.Task{Id: store.NewID(), WishId: w.GetId(), Code: "T01", Status: planv1.TaskStatus_TASK_STATUS_RUNNING}
	c.put(t, task)
	if ready() {
		t.Error("ready while a task runs")
	}
	task.Status = planv1.TaskStatus_TASK_STATUS_DONE
	c.put(t, task)
	if !ready() {
		t.Error("not ready once every task is done")
	}
	q := c.ask(t, w.GetId())
	if ready() {
		t.Error("ready with an open question")
	}
	if _, err := c.questions.Answer(ctx, connect.NewRequest(&planv1.QuestionServiceAnswerRequest{
		Question: &planv1.QuestionRef{Ref: &planv1.QuestionRef_Code{Code: q.GetCode()}}, Choice: planv1.Choice_CHOICE_YES,
	})); err != nil {
		t.Fatal(err)
	}
	if !ready() {
		t.Error("not ready once the question is answered")
	}
	// Djinn never closes it: it stays active until the user grants it.
	if got := c.list(t)[0]; got.GetState() != planv1.WishState_WISH_STATE_ACTIVE {
		t.Errorf("a ready wish = %v", got)
	}
	res, err := c.wishes.Grant(ctx, connect.NewRequest(&planv1.WishServiceGrantRequest{WishId: w.GetId()}))
	if g := res.Msg.GetWish(); err != nil || g.GetState() != planv1.WishState_WISH_STATE_GRANTED || g.GetGrantTime() == nil ||
		g.GetRank() != 0 || g.GetReady() {
		t.Fatalf("grant: %v, %v", g, err)
	}
	if got := order(c.list(t)); got != "Other:ACTIVE1 Ship:GRANTED" {
		t.Errorf("after grant: %s", got)
	}
	again, err := c.wishes.Grant(ctx, connect.NewRequest(&planv1.WishServiceGrantRequest{WishId: w.GetId()}))
	if err != nil || !again.Msg.GetWish().GetGrantTime().AsTime().Equal(res.Msg.GetWish().GetGrantTime().AsTime()) {
		t.Errorf("grant twice: %v, %v", again, err)
	}
	// The user may grant a wish that is not ready.
	if g, err := c.wishes.Grant(ctx, connect.NewRequest(&planv1.WishServiceGrantRequest{WishId: other.GetId()})); err != nil ||
		g.Msg.GetWish().GetState() != planv1.WishState_WISH_STATE_GRANTED {
		t.Errorf("grant a wish not ready: %v, %v", g, err)
	}
	// Ready is computed, never stored.
	stored, err := store.Get[*planv1.Wish](ctx, c.store, w.GetId())
	if err != nil || stored.GetReady() {
		t.Errorf("stored = %v, %v", stored, err)
	}
}

// TestImportState: an active wish imported beyond the three is paused, with a note; one replaced keeps its rank.
func TestImportState(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	c := serve(t)
	for _, title := range []string{"A", "B"} {
		if _, err := c.make(t, title, false); err != nil {
			t.Fatal(err)
		}
	}
	imported := func(title string, rank int32, replace bool, id string) *planv1.WishServiceImportDataResponse {
		t.Helper()
		data, err := proto.Marshal(&planv1.WishExport{Version: formatVersion, Wish: &planv1.Wish{
			Id: id, Title: title, State: planv1.WishState_WISH_STATE_ACTIVE, Rank: rank, Ready: true,
		}})
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.wishes.ImportData(ctx, connect.NewRequest(&planv1.WishServiceImportDataRequest{Data: data, Replace: replace}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	x := store.NewID()
	if res := imported("X", 1, false, x); res.GetWish().GetRank() != 3 || res.GetNote() != "" || res.GetWish().GetReady() {
		t.Errorf("third wish = %v", res)
	}
	if res := imported("Y", 1, false, store.NewID()); res.GetWish().GetState() != planv1.WishState_WISH_STATE_PAUSED ||
		!strings.Contains(res.GetNote(), "imported paused") {
		t.Errorf("fourth wish = %v", res)
	}
	if _, err := c.wishes.Move(ctx, connect.NewRequest(&planv1.WishServiceMoveRequest{WishId: x, To: 1})); err != nil {
		t.Fatal(err)
	}
	if res := imported("X again", 3, true, x); res.GetWish().GetRank() != 1 || res.GetNote() != "" {
		t.Errorf("replaced wish = %v", res)
	}
	if got := order(c.list(t)); got != "X again:ACTIVE1 A:ACTIVE2 B:ACTIVE3 Y:PAUSED" {
		t.Errorf("list = %s", got)
	}
}

// TestWishPushStrategy: a wish without a value inherits the project's default; an explicit strategy overrides it;
// switching the push strategy is refused when it would strand merged work or when azimas wait for each other, and goes
// once the azima adopts the branch or the dependency is removed.
func TestWishPushStrategy(t *testing.T) {
	t.Parallel()
	t.Run("inherit override and strand refusal", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		home := t.TempDir()
		c := serve(t, WithHome(home))
		dir := t.TempDir()
		add, err := c.projects.Add(ctx, connect.NewRequest(&planv1.ProjectServiceAddRequest{
			Directory: dir,
			Name:      "testapp",
		}))
		if err != nil {
			t.Fatal(err)
		}
		projectID := add.Msg.GetProject().GetId()
		projectName := add.Msg.GetProject().GetName()

		// 1. Create a wish without strategy -> inherits built-in default "wish" from DEFAULT source.
		makeRes, err := c.wishes.Make(ctx, connect.NewRequest(&planv1.WishServiceMakeRequest{
			Title:      "Wish 1",
			ProjectIds: []string{projectID},
		}))
		if err != nil {
			t.Fatal(err)
		}
		wishID := makeRes.Msg.GetWish().GetId()

		showRes, err := c.wishes.PushStrategy(ctx, connect.NewRequest(&planv1.WishServicePushStrategyRequest{
			WishId: wishID,
		}))
		if err != nil {
			t.Fatal(err)
		}
		if showRes.Msg.GetStrategy() != planv1.PushStrategy_PUSH_STRATEGY_WISH || showRes.Msg.GetSource() != planv1.SettingSource_SETTING_SOURCE_DEFAULT {
			t.Errorf("initial wish strategy = %v from %v; want wish from default", showRes.Msg.GetStrategy(), showRes.Msg.GetSource())
		}

		// 2. Change project push strategy to azima -> wish without override now inherits azima from DEVELOPER source.
		_, err = c.projects.PushStrategy(ctx, connect.NewRequest(&planv1.ProjectServicePushStrategyRequest{
			Project:  projectName,
			Strategy: planv1.PushStrategy_PUSH_STRATEGY_AZIMA.Enum(),
		}))
		if err != nil {
			t.Fatal(err)
		}
		showRes2, err := c.wishes.PushStrategy(ctx, connect.NewRequest(&planv1.WishServicePushStrategyRequest{
			WishId: wishID,
		}))
		if err != nil {
			t.Fatal(err)
		}
		if showRes2.Msg.GetStrategy() != planv1.PushStrategy_PUSH_STRATEGY_AZIMA || showRes2.Msg.GetSource() != planv1.SettingSource_SETTING_SOURCE_DEVELOPER {
			t.Errorf("wish strategy after project change = %v from %v; want azima from developer", showRes2.Msg.GetStrategy(), showRes2.Msg.GetSource())
		}

		// 3. Wish override to "wish" -> returns wish from WISH source.
		setWishRes, err := c.wishes.PushStrategy(ctx, connect.NewRequest(&planv1.WishServicePushStrategyRequest{
			WishId:   wishID,
			Strategy: planv1.PushStrategy_PUSH_STRATEGY_WISH.Enum(),
		}))
		if err != nil {
			t.Fatal(err)
		}
		if setWishRes.Msg.GetStrategy() != planv1.PushStrategy_PUSH_STRATEGY_WISH || setWishRes.Msg.GetSource() != planv1.SettingSource_SETTING_SOURCE_WISH {
			t.Errorf("set wish strategy = %v from %v; want wish from wish", setWishRes.Msg.GetStrategy(), setWishRes.Msg.GetSource())
		}

		// 4. Work of an azima merged into the wish's integration branch.
		t1 := &planv1.Task{Id: store.NewID(), WishId: wishID, Code: "T1", Kind: planv1.TaskKind_TASK_KIND_AZIMA, Title: "Payroll"}
		c.put(t, t1)
		c.put(t, &planv1.Task{
			Id:        store.NewID(),
			WishId:    wishID,
			Code:      "W1",
			ProjectId: projectID,
			PartOf:    t1.GetId(),
			Integration: &planv1.TaskIntegration{
				State:  planv1.IntegrationState_INTEGRATION_STATE_COMMITTED,
				Branch: "ABC-4368-payroll",
			},
		})

		// Switching strategy to azima must be refused: T1's work would be stranded, and the refusal says how to keep it.
		_, err = c.wishes.PushStrategy(ctx, connect.NewRequest(&planv1.WishServicePushStrategyRequest{
			WishId:   wishID,
			Strategy: planv1.PushStrategy_PUSH_STRATEGY_AZIMA.Enum(),
		}))
		if err == nil {
			t.Fatal("expected error switching push strategy with committed task, got nil")
		}
		const strands = "the work of W1 (T1) is merged into ABC-4368-payroll, its azima's goes to djinn/T1-payroll"
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), strands) ||
			!strings.Contains(err.Error(), "djinn task update T1 --branch ABC-4368-payroll") {
			t.Errorf("switch error = %v; want FailedPrecondition saying %q and how to adopt the branch", err, strands)
		}

		// Setting the same strategy should succeed (no switch).
		sameRes, err := c.wishes.PushStrategy(ctx, connect.NewRequest(&planv1.WishServicePushStrategyRequest{
			WishId:   wishID,
			Strategy: planv1.PushStrategy_PUSH_STRATEGY_WISH.Enum(),
		}))
		if err != nil {
			t.Errorf("setting same strategy failed: %v", err)
		}
		if sameRes.Msg.GetStrategy() != planv1.PushStrategy_PUSH_STRATEGY_WISH {
			t.Errorf("strategy = %v, want wish", sameRes.Msg.GetStrategy())
		}

		// Switching via SetIntegration must also be refused.
		_, err = c.wishes.SetIntegration(ctx, connect.NewRequest(&planv1.WishServiceSetIntegrationRequest{
			WishId:       wishID,
			PushStrategy: planv1.PushStrategy_PUSH_STRATEGY_AZIMA.Enum(),
		}))
		if err == nil {
			t.Fatal("expected error in SetIntegration switching push strategy with committed task, got nil")
		}
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), strands) {
			t.Errorf("SetIntegration switch error = %v; want FailedPrecondition saying %q", err, strands)
		}

		// Once T1 adopts the branch its work lives on, nothing is stranded: the switch goes, and back too.
		t1.Azima = &planv1.Azima{Branch: "ABC-4368-payroll", BaseBranch: "main", CutFrom: strings.Repeat("a", 40), Named: true}
		c.put(t, t1)
		for _, s := range []planv1.PushStrategy{planv1.PushStrategy_PUSH_STRATEGY_AZIMA, planv1.PushStrategy_PUSH_STRATEGY_WISH} {
			if _, err := c.wishes.SetIntegration(ctx, connect.NewRequest(&planv1.WishServiceSetIntegrationRequest{
				WishId: wishID, Branch: "ABC-4368-payroll", PushStrategy: s.Enum(),
			})); err != nil {
				t.Errorf("switch to %v once T1 adopted its branch: %v", s, err)
			}
		}

		// 5. Creating a wish with an explicit push strategy.
		strat := planv1.PushStrategy_PUSH_STRATEGY_AZIMA
		makeWithStrat, err := c.wishes.Make(ctx, connect.NewRequest(&planv1.WishServiceMakeRequest{
			Title:        "Wish Explicit",
			ProjectIds:   []string{projectID},
			PushStrategy: &strat,
		}))
		if err != nil {
			t.Fatal(err)
		}
		showExplicit, err := c.wishes.PushStrategy(ctx, connect.NewRequest(&planv1.WishServicePushStrategyRequest{
			WishId: makeWithStrat.Msg.GetWish().GetId(),
		}))
		if err != nil {
			t.Fatal(err)
		}
		if showExplicit.Msg.GetStrategy() != planv1.PushStrategy_PUSH_STRATEGY_AZIMA || showExplicit.Msg.GetSource() != planv1.SettingSource_SETTING_SOURCE_WISH {
			t.Errorf("explicit wish strategy = %v from %v; want azima from wish", showExplicit.Msg.GetStrategy(), showExplicit.Msg.GetSource())
		}
	})

	// A wish whose azimas wait for each other is not switched to per azima, by
	// itself (PushStrategy, SetIntegration) or through its project's default, the refusal naming them in a line; work
	// waiting inside one azima is no reason, and a wish switched keeps its strategy.
	t.Run("refused while azimas wait", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		home := t.TempDir()
		c := serve(t, WithHome(home))
		add, err := c.projects.Add(ctx, connect.NewRequest(&planv1.ProjectServiceAddRequest{Directory: t.TempDir(), Name: "app"}))
		if err != nil {
			t.Fatal(err)
		}
		project := add.Msg.GetProject()
		made, err := c.wishes.Make(ctx, connect.NewRequest(&planv1.WishServiceMakeRequest{Title: "Plan", ProjectIds: []string{project.GetId()}}))
		if err != nil {
			t.Fatal(err)
		}
		wishID := made.Msg.GetWish().GetId()
		task := func(code string, kind planv1.TaskKind, partOf string, deps ...string) *planv1.Task {
			task := &planv1.Task{Id: store.NewID(), WishId: wishID, Code: code, Kind: kind, PartOf: partOf, DependsOn: deps}
			c.put(t, task)
			return task
		}
		t1 := task("T1", planv1.TaskKind_TASK_KIND_AZIMA, "")
		t2 := task("T2", planv1.TaskKind_TASK_KIND_AZIMA, "")
		w1 := task("W1", planv1.TaskKind_TASK_KIND_WORK, t1.GetId())
		task("W2", planv1.TaskKind_TASK_KIND_WORK, t1.GetId(), w1.GetId()) // inside T1
		w3 := task("W3", planv1.TaskKind_TASK_KIND_WORK, t2.GetId(), w1.GetId())

		const want = "per azima refused: azimas depend on each other (T2 after T1)"
		azima := planv1.PushStrategy_PUSH_STRATEGY_AZIMA.Enum()
		_, err = c.wishes.PushStrategy(ctx, connect.NewRequest(&planv1.WishServicePushStrategyRequest{WishId: wishID, Strategy: azima}))
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), want) {
			t.Errorf("PushStrategy = %v, want %q", err, want)
		}
		_, err = c.wishes.SetIntegration(ctx, connect.NewRequest(&planv1.WishServiceSetIntegrationRequest{WishId: wishID, PushStrategy: azima}))
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), want) {
			t.Errorf("SetIntegration = %v, want %q", err, want)
		}
		_, err = c.projects.PushStrategy(ctx, connect.NewRequest(&planv1.ProjectServicePushStrategyRequest{Project: project.GetName(), Strategy: azima}))
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), `the azimas of wish "Plan" depend on each other (T2 after T1)`) {
			t.Errorf("project PushStrategy = %v", err)
		}
		shown, err := c.wishes.PushStrategy(ctx, connect.NewRequest(&planv1.WishServicePushStrategyRequest{WishId: wishID}))
		if err != nil || shown.Msg.GetStrategy() != planv1.PushStrategy_PUSH_STRATEGY_WISH {
			t.Fatalf("strategy after the refusals = %v, %v; want wish", shown.Msg.GetStrategy(), err)
		}

		// W3 waits for work of its own azima only: the switch goes.
		w3.DependsOn = nil
		c.put(t, w3)
		set, err := c.wishes.PushStrategy(ctx, connect.NewRequest(&planv1.WishServicePushStrategyRequest{WishId: wishID, Strategy: azima}))
		if err != nil || set.Msg.GetStrategy() != planv1.PushStrategy_PUSH_STRATEGY_AZIMA {
			t.Fatalf("switch = %v, %v; want azima", set.Msg.GetStrategy(), err)
		}
	})
}

// TestWishRename: a wish can be renamed; the new title is validated (non-empty, max length 500),
// journaled, and reflected in lists, brief, rendered page, and exports.
func TestWishRename(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	c := serve(t)

	// 1. Make a wish with initial title.
	wish, err := c.make(t, "Djinn sur Wails", false)
	if err != nil {
		t.Fatal(err)
	}
	id := wish.GetId()

	// 2. Rename it to "Djinn orchestrator".
	res, err := c.wishes.Rename(ctx, connect.NewRequest(&planv1.WishServiceRenameRequest{
		WishId: id,
		Title:  "Djinn orchestrator",
	}))
	if err != nil {
		t.Fatalf("rename wish: %v", err)
	}
	if got := res.Msg.GetWish().GetTitle(); got != "Djinn orchestrator" {
		t.Errorf("rename returned title %q; want %q", got, "Djinn orchestrator")
	}

	// Verify listed wish has the new title.
	listed := c.list(t)
	if len(listed) == 0 || listed[0].GetTitle() != "Djinn orchestrator" {
		t.Errorf("listed wish title = %v; want Djinn orchestrator", listed)
	}

	// 3. Validation: empty title -> InvalidArgument.
	_, err = c.wishes.Rename(ctx, connect.NewRequest(&planv1.WishServiceRenameRequest{
		WishId: id,
		Title:  "",
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("rename with empty title err = %v; want InvalidArgument", err)
	}

	// 4. Validation: whitespace only title -> InvalidArgument.
	_, err = c.wishes.Rename(ctx, connect.NewRequest(&planv1.WishServiceRenameRequest{
		WishId: id,
		Title:  "   \t\n  ",
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("rename with whitespace-only title err = %v; want InvalidArgument", err)
	}

	// 5. Leading/trailing whitespace gets trimmed.
	res, err = c.wishes.Rename(ctx, connect.NewRequest(&planv1.WishServiceRenameRequest{
		WishId: id,
		Title:  "  Renamed Trimmed  ",
	}))
	if err != nil {
		t.Fatalf("rename with whitespace padding: %v", err)
	}
	if got := res.Msg.GetWish().GetTitle(); got != "Renamed Trimmed" {
		t.Errorf("trimmed title = %q; want %q", got, "Renamed Trimmed")
	}

	// 6. Unknown wish ID -> NotFound.
	_, err = c.wishes.Rename(ctx, connect.NewRequest(&planv1.WishServiceRenameRequest{
		WishId: store.NewID(),
		Title:  "New Title",
	}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("rename unknown wish err = %v; want NotFound", err)
	}

	// 7. Brief shows the new title.
	briefRes, err := c.wishes.Brief(ctx, connect.NewRequest(&planv1.WishServiceBriefRequest{WishId: id}))
	if err != nil {
		t.Fatalf("brief: %v", err)
	}
	if !strings.Contains(briefRes.Msg.GetText(), "# The wish: Renamed Trimmed") {
		t.Errorf("brief does not contain new title: %s", briefRes.Msg.GetText())
	}

	// 8. Render shows the new title.
	renderRes, err := c.wishes.Render(ctx, connect.NewRequest(&planv1.WishServiceRenderRequest{
		WishId: id,
		File:   filepath.Join(t.TempDir(), "render.html"),
	}))
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	html, err := os.ReadFile(renderRes.Msg.GetFile())
	if err != nil {
		t.Fatalf("read rendered page: %v", err)
	}
	if !strings.Contains(string(html), "Renamed Trimmed") {
		t.Errorf("rendered page does not contain new title")
	}

	// 9. Export shows the new title, includes make and rename commands, and an imported wish retains it.
	expFile := filepath.Join(t.TempDir(), "export.djinn")
	expRes, err := c.wishes.Export(ctx, connect.NewRequest(&planv1.WishServiceExportRequest{
		WishId: id,
		File:   expFile,
	}))
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	data, err := os.ReadFile(expRes.Msg.GetFile())
	if err != nil {
		t.Fatalf("read export file: %v", err)
	}
	exp, err := decode(data)
	if err != nil {
		t.Fatalf("decode export: %v", err)
	}
	if exp.GetWish().GetTitle() != "Renamed Trimmed" {
		t.Errorf("exported wish title = %q; want %q", exp.GetWish().GetTitle(), "Renamed Trimmed")
	}
	hasMake := false
	hasRename := false
	for _, cmd := range exp.GetCommands() {
		if cmd.GetMethod() == planv1connect.WishServiceMakeProcedure {
			hasMake = true
		}
		if cmd.GetMethod() == planv1connect.WishServiceRenameProcedure {
			hasRename = true
		}
	}
	if !hasMake {
		t.Errorf("export missing make command in journal: %v", exp.GetCommands())
	}
	if !hasRename {
		t.Errorf("export missing rename command in journal: %v", exp.GetCommands())
	}

	dst := serve(t)
	_, err = dst.wishes.Import(ctx, connect.NewRequest(&planv1.WishServiceImportRequest{
		File: expFile,
	}))
	if err != nil {
		t.Fatalf("import exported wish: %v", err)
	}
	dstList := dst.list(t)
	if len(dstList) == 0 || dstList[0].GetTitle() != "Renamed Trimmed" {
		t.Errorf("imported wish title = %v; want Renamed Trimmed", dstList)
	}
}
