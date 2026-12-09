package harness

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/store"
	"github.com/empowill/djinn/internal/testx"
)

// TestMergedCarriesTheNote: the merge line of a work worker's task carries its final note, as the end of work that
// merges nothing does, and the lead's watch prints it under the line: a note saying what to do once the work is pushed
// reaches the lead whole (incident L147, decision Q843). Tasks merged together each give theirs under their code.
func TestMergedCarriesTheNote(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	type task struct{ code, file, note string }
	for _, c := range []struct {
		name   string
		tasks  []task
		states string
		want   []string
	}{
		{
			name: "one task",
			tasks: []task{{"W1", "app/src/a.txt",
				"Fixed the 4 Greptile threads.\nReplies to post after the push: answer each thread, then resolve it."}},
			states: "W1 COMMITTED",
			want: []string{"- W1 [Run Djinn on itself] merged: merged into %s as ", "  Note:\n    Fixed the 4 Greptile threads.\n" +
				"    Replies to post after the push: answer each thread, then resolve it.\n"},
		},
		{
			name:   "tasks merged together",
			tasks:  []task{{"W2", "app/src/b.txt", "Added b."}, {"W3", "app/src/c.txt", "Added c; push it before the release."}},
			states: "W2 COMMITTED, W3 COMMITTED",
			want: []string{"- W2, W3 [Run Djinn on itself] merged: merged into %s as ", "  Note:\n    W2's final note:\n    Added b.\n" +
				"    W3's final note:\n    Added c; push it before the release.\n"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := integrating(t)
			wishes := &plan.Wishes{Store: in.db, Home: in.home}
			in.h.NotifyLead(wishes.Notify)
			if err := in.db.Tx(t.Context(), func(tx *store.Tx) error {
				lead := &planv1.Lead{Id: "lead", Provider: planv1.Provider_PROVIDER_CLAUDE, SessionId: "s1", Directory: t.TempDir()}
				if err := tx.Journal("test", "test/put", lead); err != nil {
					return err
				}
				return tx.Put(lead)
			}); err != nil {
				t.Fatal(err)
			}
			var tasks []*planv1.Task
			for _, k := range c.tasks {
				tasks = append(tasks, in.finished(t, k.code, map[string]string{k.file: k.code + "\n"}))
			}
			for i, k := range c.tasks {
				in.h.Note(tasks[i].GetId(), Event{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_TEXT, Text: k.note})
			}
			in.pass(t, 0)
			if got := in.states(t, tasks...); got != c.states {
				t.Fatalf("after the pass: %s", got)
			}
			res, err := (&plan.LeadService{Wishes: wishes}).Watch(t.Context(), connect.NewRequest(&planv1.LeadServiceWatchRequest{
				Timeout: durationpb.New(0),
			}))
			if err != nil {
				t.Fatal(err)
			}
			digest := res.Msg.GetText()
			for _, s := range c.want {
				if s = strings.Replace(s, "%s", in.branch, 1); !strings.Contains(digest, s) {
					t.Errorf("the lead's watch lacks %q:\n%s", s, digest)
				}
			}
		})
	}
}

// TestMergedNotesPastAStop: djinn up stopping once the merge commits does not lose the final notes its line carries,
// since nothing tells the merge again (PR #69, thread of Greptile on mergedNotes).
func TestMergedNotesPastAStop(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	in := integrating(t)
	w1 := in.finished(t, "W1", map[string]string{"app/src/a.txt": "a\n"})
	in.h.Note(w1.GetId(), Event{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_TEXT, Text: "Post the replies after the push."})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	notes := in.h.mergedNotes(ctx, []*planv1.Task{w1})
	if len(notes) != 1 || notes[0].note != "Post the replies after the push." {
		t.Fatalf("notes read on a stopped context: %+v", notes)
	}
}
