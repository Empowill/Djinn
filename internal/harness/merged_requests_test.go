package harness

import (
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/store"
	"github.com/empowill/djinn/internal/testx"
)

// The merge requests of azimas merged that Djinn showed proposed or open, and the work merged into main by a squash
// it kept for good (L173, decision Q18 A): one test per fix, A1 to A5.

const glabURL = "https://gitlab.example.com/acme/project/-/merge_requests/301"

// glabViews are glab mr view's answers for the request 301: open, merged, closed.
func glabView(state string) string {
	return `{"iid":301,"state":"` + state + `","target_branch":"main","web_url":"` + glabURL +
		`","detailed_merge_status":"mergeable","head_pipeline":{"id":9,"status":"running"}}`
}

// gitlabProject gives the project of in a GitLab remote's address, as a project of dolmen has.
func gitlabProject(t *testing.T, in *integration) {
	t.Helper()
	err := in.db.Tx(t.Context(), func(tx *store.Tx) error {
		p, err := store.Get[*planv1.Project](t.Context(), tx, in.projectID)
		if err != nil {
			return err
		}
		p.Remote = "https://gitlab.example.com/acme/project.git"
		if err := tx.Journal("test", "remote", p); err != nil {
			return err
		}
		return tx.Put(p)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// proposedAzima makes an azima of in, T1, its part W1 committed and its branch pushed, whose draft Djinn could not
// open: it records it proposed, without an address. It gives the azima and its branch.
func proposedAzima(t *testing.T, in *integration) (*planv1.Task, string) {
	t.Helper()
	b1 := "djinn/T1-one-alpha"
	t1 := in.azima(t, in.wishID, "One Alpha")
	in.finished(t, "W1", map[string]string{"app/src/a.txt": "a\n"}, func(task *planv1.Task) { task.PartOf = t1.GetId() })
	in.pass(t, 0)
	in.git(t, in.repo, "push", "origin", b1)
	in.git(t, in.repo, "update-ref", "refs/remotes/origin/"+b1, in.git(t, in.repo, "rev-parse", "refs/heads/"+b1))
	pastDraft(t, in)
	if pr := in.get(t, t1.GetId()).GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_PROPOSED || pr.GetUrl() != "" {
		t.Fatalf("T1's request = %v, want proposed without an address", pr)
	}
	return t1, b1
}

// glabIntegration is in on a GitLab project with a remote, under the per-azima strategy, its forge fake.
func glabIntegration(t *testing.T) (*integration, *fakeForge, *leadQueue) {
	t.Helper()
	in := integrating(t)
	in.setAzimaStrategy(t)
	in.remote(t)
	queue := &leadQueue{}
	in.h.NotifyLead(queue.notify)
	forge := &fakeForge{views: map[string]string{}}
	in.mu.Lock()
	in.forge = forge
	in.mu.Unlock()
	gitlabProject(t, in)
	return in, forge, queue
}

// TestAzimaRequestOfTheSkill (A1): the task that opens an azima's merge request with the project's skill names it in
// its final note; Djinn records it open there, then follows it by its number to its merge. Before, nothing recorded
// it, and twelve azimas of wish Dew stayed proposed for good, their requests merged. An azima closed that records one
// proposed is read by its branch, at the slow cadence.
func TestAzimaRequestOfTheSkill(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	t.Run("named in the final note", func(t *testing.T) {
		t.Parallel()
		in, forge, _ := glabIntegration(t)
		t1, b1 := proposedAzima(t, in)
		opener := &planv1.Task{
			Id: store.NewID(), WishId: in.wishID, ProjectId: in.projectID, Code: "W2", Title: "Open the draft MR of " + b1,
			Kind: planv1.TaskKind_TASK_KIND_WORK, Status: planv1.TaskStatus_TASK_STATUS_DONE, Provider: planv1.Provider_PROVIDER_FAKE,
			EndTime: timestamppb.New(in.clock()),
		}
		putTask(t, in.db, opener, "open it")
		err := in.db.Tx(t.Context(), func(tx *store.Tx) error {
			if err := tx.Journal("test", "note", opener); err != nil {
				return err
			}
			return putEvents(t.Context(), tx, newEvent(opener.GetId(), Event{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_TEXT,
				Text: "Opened the draft MR !301 with open-mr-acme: " + glabURL}))
		})
		if err != nil {
			t.Fatal(err)
		}
		forge.mu.Lock()
		forge.views["301"] = glabView("opened")
		forge.mu.Unlock()

		in.pass(t, 0)
		if pr := in.get(t, t1.GetId()).GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_OPEN || pr.GetUrl() != glabURL {
			t.Fatalf("T1's request = %v, want open at %s", pr, glabURL)
		}

		forge.mu.Lock()
		forge.views["301"] = glabView("merged")
		forge.mu.Unlock()
		in.pass(t, 0)
		got := in.get(t, t1.GetId())
		if pr := got.GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_MERGED {
			t.Errorf("T1's request = %v, want merged", pr)
		}
		if got.GetAzima().GetMerged().GetRequestUrl() != glabURL {
			t.Errorf("T1 merged into main = %v, want by %s", got.GetAzima().GetMerged(), glabURL)
		}
		if !slices.Contains(forge.called(), "glab mr view 301 --output json") {
			t.Errorf("the request was not read by its number: %v", forge.called())
		}
	})

	t.Run("closed azima read by its branch", func(t *testing.T) {
		t.Parallel()
		in, forge, queue := glabIntegration(t)
		t1, b1 := proposedAzima(t, in)
		if _, err := in.h.Done(t.Context(), "/plan.v1.TaskService/Done", &planv1.TaskServiceDoneRequest{
			TaskId: t1.GetId(), By: planv1.Closer_CLOSER_LEAD, Note: "closed by hand",
		}); err != nil {
			t.Fatal(err)
		}
		forge.mu.Lock()
		forge.views[b1] = glabView("merged") // glab mr view <branch> lists a merged one too
		forge.mu.Unlock()

		in.pass(t, 0)
		got := in.get(t, t1.GetId())
		if pr := got.GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_MERGED || pr.GetUrl() != glabURL {
			t.Errorf("T1's request = %v, want merged at %s", pr, glabURL)
		}
		if got.GetAzima().GetMerged().GetRequestUrl() != glabURL {
			t.Errorf("T1 merged into main = %v, want by %s", got.GetAzima().GetMerged(), glabURL)
		}
		if lines := landedLines(queue, "T1"); len(lines) != 0 {
			t.Errorf("the lead heard of T1, closed already: %q", lines)
		}
	})
}

// TestAzimaPartsWithNothingToMerge (A2): an investigation done, a task done with no commit of its own and one cancelled
// hold an azima's request back no more: its merge request mergeable and green, Djinn asks whether it is ready to merge.
// Before, any part not committed held it back for good (T105 of wish Dew: one task with nothing to merge).
func TestAzimaPartsWithNothingToMerge(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	in := integrating(t)
	in.setAzimaStrategy(t)
	in.remote(t)
	const url = "https://github.com/acme/app/pull/42"
	forge := &fakeForge{views: map[string]string{}, checks: map[string]string{"42": `[{"name":"ci","bucket":"pass"}]`}}
	in.mu.Lock()
	in.forge = forge
	in.mu.Unlock()
	b1 := "djinn/T1-one-alpha"
	forge.views[b1] = `{"number":42,"state":"OPEN","baseRefName":"main","mergeable":"MERGEABLE","url":"` + url + `"}`

	t1 := in.azima(t, in.wishID, "One Alpha")
	in.finished(t, "W1", map[string]string{"app/src/a.txt": "a\n"}, func(task *planv1.Task) { task.PartOf = t1.GetId() })
	for code, status := range map[string]planv1.TaskStatus{
		"W2": planv1.TaskStatus_TASK_STATUS_DONE,      // an investigation: nothing to integrate
		"W3": planv1.TaskStatus_TASK_STATUS_DONE,      // done with no commit of its own (leaveOut)
		"W4": planv1.TaskStatus_TASK_STATUS_CANCELLED, // dropped
	} {
		in.finished(t, code, nil, func(task *planv1.Task) {
			task.PartOf, task.Status, task.Integration = t1.GetId(), status, nil
			if code == "W2" {
				task.Kind = planv1.TaskKind_TASK_KIND_INVESTIGATION
			}
		})
	}
	in.pass(t, 0)
	in.git(t, in.repo, "push", "origin", b1)
	in.git(t, in.repo, "update-ref", "refs/remotes/origin/"+b1, in.git(t, in.repo, "rev-parse", "refs/heads/"+b1))
	pastDraft(t, in)
	in.pass(t, 0)

	if pr := in.get(t, t1.GetId()).GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_OPEN {
		t.Fatalf("T1's request = %v, want open", pr)
	}
	if !slices.ContainsFunc(in.questions(t), func(q *planv1.Question) bool {
		return q.GetTaskId() == t1.GetId() && strings.Contains(q.GetText(), "ready to merge")
	}) {
		t.Errorf("no ready to merge question for T1: %v", in.questions(t))
	}
}

// TestRestingWishRequests (A3): the requests the azimas of a wish granted record open are read again by their
// number, once an hour, and recorded merged once merged; no question is asked, the lead hears nothing. Before, a wish
// paused or granted was skipped: T6 to T9 of a wish granted showed open, merged in October.
func TestRestingWishRequests(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	in := integrating(t)
	in.setAzimaStrategy(t)
	in.remote(t)
	queue := &leadQueue{}
	in.h.NotifyLead(queue.notify)
	forge := &fakeForge{views: map[string]string{}}
	in.mu.Lock()
	in.forge = forge
	in.mu.Unlock()
	const url = "https://github.com/acme/app/pull/42"
	t1, b1 := openAzimaRequest(t, in, forge,
		`{"number":42,"state":"OPEN","baseRefName":"main","mergeable":"MERGEABLE","url":"`+url+`"}`)
	err := in.db.Tx(t.Context(), func(tx *store.Tx) error {
		w, err := store.Get[*planv1.Wish](t.Context(), tx, in.wishID)
		if err != nil {
			return err
		}
		w.State = planv1.WishState_WISH_STATE_GRANTED
		if err := tx.Journal("test", "grant", w); err != nil {
			return err
		}
		return tx.Put(w)
	})
	if err != nil {
		t.Fatal(err)
	}
	questions := len(in.questions(t))
	lines := len(leadLines(queue, "T1"))
	forge.mu.Lock()
	delete(forge.views, b1)
	forge.views["42"] = `{"number":42,"state":"OPEN","baseRefName":"main","mergeable":"MERGEABLE","url":"` + url + `"}`
	forge.mu.Unlock()

	in.pass(t, 0) // The first read of the wish at rest: still open.
	forge.mu.Lock()
	forge.views["42"] = `{"number":42,"state":"MERGED","baseRefName":"main","mergeable":"UNKNOWN","url":"` + url + `"}`
	forge.mu.Unlock()
	in.pass(t, 10*time.Minute)
	if pr := in.get(t, t1.GetId()).GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_OPEN {
		t.Errorf("T1's request = %v ten minutes later, want open still: read once an hour", pr)
	}
	in.pass(t, time.Hour)
	got := in.get(t, t1.GetId())
	if pr := got.GetAzima().GetPr(); pr.GetState() != planv1.AzimaPrState_AZIMA_PR_STATE_MERGED || pr.GetUrl() != url {
		t.Errorf("T1's request = %v an hour later, want merged at %s", pr, url)
	}
	if got.GetAzima().GetMerged().GetRequestUrl() != url {
		t.Errorf("T1 merged into main = %v, want by %s", got.GetAzima().GetMerged(), url)
	}
	if n := len(in.questions(t)); n != questions {
		t.Errorf("questions %d, were %d: a wish at rest is asked nothing", n, questions)
	}
	if got := leadLines(queue, "T1"); len(got) != lines {
		t.Errorf("the lead heard of T1 at rest: %q", got[lines:])
	}
}

// TestNothingToMergeIntoMain (A4): an azima whose work brought no commit of its own (an investigation, a task with
// nothing to merge) is not marked merged into main at the first fetch, its branches main's history: the lead hears
// once that it has nothing to merge. Before, nine azimas of wish Dew were said merged into main and stayed open.
func TestNothingToMergeIntoMain(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	in := integrating(t)
	in.remote(t)
	in.git(t, in.repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+in.branch)
	queue := &leadQueue{}
	in.h.NotifyLead(queue.notify)
	t1 := in.azima(t, in.wishID, "Read the payroll")
	putTaskInDB(t, in.db, &planv1.Task{
		Id: store.NewID(), WishId: in.wishID, ProjectId: in.projectID, Code: "W1", Title: "Investigate",
		Kind: planv1.TaskKind_TASK_KIND_INVESTIGATION, Status: planv1.TaskStatus_TASK_STATUS_DONE,
		Provider: planv1.Provider_PROVIDER_FAKE, Branch: in.branch, PartOf: t1.GetId(), EndTime: timestamppb.New(in.clock()),
	})
	wish, err := store.Get[*planv1.Wish](t.Context(), in.db, in.wishID)
	if err != nil {
		t.Fatal(err)
	}
	in.h.lookMerged(t.Context(), wish, true, map[string]error{})
	in.h.lookMerged(t.Context(), wish, true, map[string]error{})

	if m := in.stored(t, t1.GetId()).GetAzima().GetMerged(); m != nil {
		t.Errorf("T1 merged into main = %v, want none: it brought no commit", m)
	}
	if got := landedLines(queue, "T1"); len(got) != 0 {
		t.Errorf("the lead heard T1 landed: %q", got)
	}
	var told []string
	for _, e := range queue.all() {
		if e.GetCode() == "T1" && strings.Contains(e.GetText(), "nothing to merge into main") {
			told = append(told, e.GetText())
		}
	}
	if want := "Djinn: T1 has nothing to merge into main, no part brought a commit of its own: close it once its work is done."; len(told) != 1 || told[0] != want {
		t.Errorf("the lead heard %q, want %q once", told, want)
	}
}

// TestFreeWorkSquashedIntoMain (A5): a task of an azima validated whose commits are found neither in its integration
// branch, gone since, nor on the remote, but whose content is in main by a squash, loses its worktree and branch, and
// says its integration branch is gone; one whose content main lacks stays, its "kept" written once, not at each pass
// (W13, W82 and W116 of wish Dew, an event every pass for weeks).
func TestFreeWorkSquashedIntoMain(t *testing.T) {
	t.Parallel()
	e := newFreeEnv(t, planv1.WishState_WISH_STATE_ACTIVE)
	validated := e.azima(t, "T5", func(a *planv1.Task) {
		a.Azima.Pr = &planv1.AzimaPr{Url: "https://gitlab.example.com/acme/project/-/merge_requests/2866", State: planv1.AzimaPrState_AZIMA_PR_STATE_MERGED}
	})
	part := func(code string) *planv1.Task {
		return e.task(t, code, planv1.TaskStatus_TASK_STATUS_DONE, time.Hour, func(task *planv1.Task) {
			task.PartOf = validated.GetId()
			task.Integration = &planv1.TaskIntegration{
				State: planv1.IntegrationState_INTEGRATION_STATE_COMMITTED, Branch: "ET-3510-old-role-types",
				UpdateTime: timestamppb.New(e.clock.now().Add(-time.Hour)),
			}
		})
	}
	w13 := part("W13")
	w82 := part("W82")
	// Main gets W13's content by a squash: another commit, the same tree change.
	squash := e.commit(t, "squash", "W13")
	if _, err := git(t.Context(), e.repo, "update-ref", "refs/heads/main", squash); err != nil {
		t.Fatal(err)
	}

	e.h.freePass(t.Context())

	has := e.branches(t)
	if exists(w13.GetWorktree()) || has[w13.GetBranch()] {
		t.Errorf("W13, its work in main by a squash, keeps its worktree or its branch")
	}
	got := e.get(t, w13)
	if !got.GetFreed().GetBranchDeleted() {
		t.Errorf("W13 freed = %v, want its branch deleted", got.GetFreed())
	}
	if !got.GetIntegration().GetBranchGone() {
		t.Errorf("W13's integration = %v, want its branch gone", got.GetIntegration())
	}
	if texts := e.statusTexts(t, w13); len(texts) != 1 || !strings.Contains(texts[0], "its work is in main by its content") {
		t.Errorf("W13 events = %q", texts)
	}
	if !exists(w82.GetWorktree()) || !has[w82.GetBranch()] {
		t.Fatalf("W82, its content not in main, lost its worktree or branch")
	}

	// Past freeKeptAgain, the pass looks at W82 again and keeps it for the same reason: said once.
	e.clock.set(e.clock.now().Add(freeKeptAgain + time.Minute))
	e.h.freePass(t.Context())
	if texts := e.statusTexts(t, w82); len(texts) != 1 || !strings.Contains(texts[0], "kept: 1 commits found neither in ET-3510-old-role-types") {
		t.Errorf("W82 events = %q, want its kept line once", texts)
	}
	azimaLines := slices.DeleteFunc(e.statusTexts(t, validated), func(s string) bool { return !strings.Contains(s, "W82") })
	if len(azimaLines) != 1 {
		t.Errorf("T5 events about W82 = %q, want one", azimaLines)
	}
}
