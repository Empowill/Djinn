package harness

import (
	"maps"
	"path/filepath"
	"testing"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/store"
)

// TestRanks covers Harness.Ranks, the order the gates serve their waiters in: each task gets its wish's position among
// the active wishes by the rank the developer sets in the window, the first from 0; the task of a paused wish, or an
// unknown task, gets none, and waits after them (W118).
func TestRanks(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), store.File), plan.Entities()...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	active := planv1.WishState_WISH_STATE_ACTIVE
	wishes := []*planv1.Wish{
		{Id: store.NewID(), Title: "Third", State: active, Rank: 3},
		{Id: store.NewID(), Title: "First", State: active, Rank: 1},
		{Id: store.NewID(), Title: "Second", State: active, Rank: 2},
		{Id: store.NewID(), Title: "Paused", State: planv1.WishState_WISH_STATE_PAUSED},
	}
	tasks := map[string]string{} // Task id by its wish's title.
	if err := db.Tx(t.Context(), func(tx *store.Tx) error {
		if err := tx.Journal("test", "test/put", wishes[0]); err != nil {
			return err
		}
		for _, w := range wishes {
			task := &planv1.Task{Id: store.NewID(), WishId: w.GetId(), Title: "work of " + w.GetTitle()}
			tasks[w.GetTitle()] = task.GetId()
			if err := tx.Put(w); err != nil {
				return err
			}
			if err := tx.Put(task); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h := &Harness{store: db}
	got := h.Ranks(t.Context(), []string{tasks["Third"], tasks["First"], tasks["Second"], tasks["Paused"], store.NewID()})
	want := map[string]int{tasks["First"]: 0, tasks["Second"]: 1, tasks["Third"]: 2}
	if !maps.Equal(got, want) {
		t.Errorf("ranks = %v, want %v", got, want)
	}
}

// TestPrior covers Harness.Prior, the tasks whose commands pass an alone command that waits for a declared gate
// (W1327): those Djinn serves first (dispatch.Prior), urgent, for feedback, a correction, an investigation, not a work
// task nor one it resumes; an unknown task is not in the map.
func TestPrior(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), store.File), plan.Entities()...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	running := planv1.TaskStatus_TASK_STATUS_RUNNING
	tasks := map[string]*planv1.Task{
		"urgent":        {Status: running, Urgent: true},
		"feedback":      {Status: running, Urgent: true, Feedback: true},
		"correction":    {Status: running, Correction: &planv1.TaskCorrection{Attempt: 1}},
		"investigation": {Status: running, Kind: planv1.TaskKind_TASK_KIND_INVESTIGATION},
		"work":          {Status: running},
		"resuming":      {Status: planv1.TaskStatus_TASK_STATUS_RESUMING},
		"urgent done":   {Status: planv1.TaskStatus_TASK_STATUS_DONE, Urgent: true},
	}
	var ids []string
	byID := map[string]string{}
	for name, task := range tasks {
		task.Id, task.WishId, task.Title = store.NewID(), store.NewID(), name
		ids, byID[task.GetId()] = append(ids, task.GetId()), name
	}
	if err := db.Tx(t.Context(), func(tx *store.Tx) error {
		if err := tx.Journal("test", "test/put", tasks["work"]); err != nil {
			return err
		}
		for _, task := range tasks {
			if err := tx.Put(task); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h := &Harness{store: db}
	got := map[string]bool{}
	for id, prior := range h.Prior(t.Context(), append(ids, store.NewID())) {
		got[byID[id]] = prior
	}
	want := map[string]bool{"urgent": true, "feedback": true, "correction": true, "investigation": true}
	if !maps.Equal(got, want) {
		t.Errorf("prior = %v, want %v", got, want)
	}
}
