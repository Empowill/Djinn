package harness

import (
	"runtime"
	"strings"
	"testing"
	"time"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/store"
)

// TestWatcherInvalidUTF8: a watcher's paragraph cut in the middle of a character (mrwatch cut a note at 200 bytes,
// Q846) still reaches the lead, its broken bytes replaced by U+FFFD; its task keeps it as its event and its last line.
// The store refused it before, and the lead never learnt of it.
func TestWatcherInvalidUTF8(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("printf prints the broken bytes: Windows has none")
	}
	t.Parallel()
	e := up(t, t.TempDir(), WithTick(time.Hour))
	wishes := &plan.Wishes{Store: e.db, Language: "en"}
	e.h.NotifyLead(wishes.Notify)
	wishID, _ := e.wish(t, gitRepo(t))

	// Two words, the last letter of the second cut after the first of its two bytes.
	task, err := e.spawnWatch(t, wishID, `printf 'caf\303\251 coup\303\n'`, false)
	if err != nil {
		t.Fatal(err)
	}
	const want = "caf\xc3\xa9 coup\uFFFD"
	var told []*planv1.LeadEvent
	waitFor(t, "the lead told", func() bool {
		told, _ = store.List[*planv1.LeadEvent](t.Context(), e.db, store.Where{"wish_id": wishID})
		return len(told) > 0
	})
	if got := told[0]; got.GetKind() != planv1.LeadEventKind_LEAD_EVENT_KIND_WATCH || !strings.Contains(got.GetText(), want) {
		t.Errorf("the lead was told %v, want %q", got, want)
	}
	task = e.ended(t, task.GetId())
	if task.GetLastLine() != want {
		t.Errorf("last line %q, want %q", task.GetLastLine(), want)
	}
	events, err := store.List[*planv1.TaskEvent](t.Context(), e.db, store.Where{"task_id": task.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range events {
		found = found || ev.GetKind() == planv1.TaskEventKind_TASK_EVENT_KIND_TEXT && ev.GetText() == want
	}
	if !found {
		t.Errorf("no event of the paragraph %q in %v", want, events)
	}
}
