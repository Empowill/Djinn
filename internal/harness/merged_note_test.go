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
	lead := &plan.LeadService{Wishes: wishes}
	after := ""
	watch := func() string {
		t.Helper()
		res, err := lead.Watch(t.Context(), connect.NewRequest(&planv1.LeadServiceWatchRequest{
			After: after, Timeout: durationpb.New(0),
		}))
		if err != nil {
			t.Fatal(err)
		}
		text := res.Msg.GetText()
		if i := strings.Index(text, "Cursor "); i >= 0 {
			after = strings.TrimSuffix(strings.Fields(text[i+len("Cursor "):])[0], ".")
		}
		return text
	}
	note := func(task *planv1.Task, text string) {
		in.h.Note(task.GetId(), Event{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_TEXT, Text: text})
	}

	w1 := in.finished(t, "W1", map[string]string{"app/src/a.txt": "a\n"})
	note(w1, "Fixed the 4 Greptile threads.\nReplies to post after the push: answer each thread, then resolve it.")
	in.pass(t, 0)
	if got := in.states(t, w1); got != "W1 COMMITTED" {
		t.Fatalf("after the pass: %s", got)
	}
	digest := watch()
	for _, s := range []string{"- W1 [Run Djinn on itself] merged: merged into " + in.branch + " as ", "  Note:\n    Fixed the 4 Greptile threads.\n" +
		"    Replies to post after the push: answer each thread, then resolve it.\n"} {
		if !strings.Contains(digest, s) {
			t.Errorf("the lead's watch lacks %q:\n%s", s, digest)
		}
	}

	w2 := in.finished(t, "W2", map[string]string{"app/src/b.txt": "b\n"})
	w3 := in.finished(t, "W3", map[string]string{"app/src/c.txt": "c\n"})
	note(w2, "Added b.")
	note(w3, "Added c; push it before the release.")
	in.pass(t, 0)
	if got := in.states(t, w2, w3); got != "W2 COMMITTED, W3 COMMITTED" {
		t.Fatalf("after the pass: %s", got)
	}
	digest = watch()
	for _, s := range []string{"- W2, W3 [Run Djinn on itself] merged: merged into " + in.branch + " as ", "  Note:\n    W2's final note:\n    Added b.\n" +
		"    W3's final note:\n    Added c; push it before the release.\n"} {
		if !strings.Contains(digest, s) {
			t.Errorf("the lead's watch lacks %q:\n%s", s, digest)
		}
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
