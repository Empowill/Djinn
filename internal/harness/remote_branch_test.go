package harness

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/testx"
)

func TestCatchUp(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	// W164: an azima's branch that falls behind the remote's once named, a teammate pushing to it, is fetched and
	// brought up to the remote's before work merges into it.
	t.Run("falls behind the remote", func(t *testing.T) {
		t.Parallel()
		r := withRequests(t)
		const behind = "hotfix-company-tenant-isolation"
		named := r.onRemote(t, r.fork, behind, "tenant.txt")
		r.git(t, r.repo, "branch", behind, named)
		t1 := r.azima(t, r.wishID, "Tenant")
		if _, err := r.nameBranch(t, t1.GetId(), behind); err != nil {
			t.Fatal(err)
		}

		// A teammate pushes to it; this repository has not fetched it.
		teammate := r.onRemote(t, named, behind, "mate.txt")
		r.git(t, r.repo, "update-ref", "refs/remotes/origin/"+behind, named)
		w1 := r.finished(t, "W1", map[string]string{"app/src/w1.txt": "w1\n"}, func(task *planv1.Task) { task.PartOf = t1.GetId() })
		r.pass(t, 0)
		if got := r.get(t, w1.GetId()).GetIntegration(); got.GetState() != planv1.IntegrationState_INTEGRATION_STATE_COMMITTED || got.GetBranch() != behind {
			t.Fatalf("W1's integration %v, want committed into %s brought up to origin's", got, behind)
		}
		if !isAncestor(t.Context(), r.repo, teammate, "refs/heads/"+behind) {
			t.Errorf("%s lacks the teammate's %s: not fetched and brought up before the merge", behind, teammate)
		}
	})

	// W164: an azima's branch that diverges from the remote's once named, a teammate pushing over its pushed work by
	// force, takes no more work and is not pushed nor pulled, the lead told once, until a person aligns them.
	t.Run("diverged from the remote", func(t *testing.T) {
		t.Parallel()
		r := withRequests(t)
		var mu sync.Mutex
		var told []string
		r.h.NotifyLead(func(_ context.Context, ev *planv1.LeadEvent) error {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, ev.GetText())
			return nil
		})
		const behind = "hotfix-company-tenant-isolation"
		named := r.onRemote(t, r.fork, behind, "tenant.txt")
		r.git(t, r.repo, "branch", behind, named)
		t1 := r.azima(t, r.wishID, "Tenant")
		if _, err := r.nameBranch(t, t1.GetId(), behind); err != nil {
			t.Fatal(err)
		}

		// Work on it is pushed; then the teammate pushes another commit over it, by force: they diverged.
		r.git(t, r.repo, "switch", "--quiet", behind)
		writeFile(t, r.repo, "app/src/w1.txt", "w1\n")
		commitAll(t, r.repo, "W1")
		r.git(t, r.repo, "push", "--quiet", "origin", behind)
		r.git(t, r.repo, "switch", "--quiet", r.branch)
		merged := r.git(t, r.repo, "rev-parse", "refs/heads/"+behind)
		r.git(t, r.repo, "switch", "--quiet", "--detach", named)
		writeFile(t, r.repo, "app/src/mate2.txt", "mate2\n")
		commitAll(t, r.repo, "Request: mate2")
		r.git(t, r.repo, "push", "--quiet", "--force", "origin", "HEAD:refs/heads/"+behind)
		r.git(t, r.repo, "switch", "--quiet", r.branch)
		w2 := r.finished(t, "W2", map[string]string{"app/src/w2.txt": "w2\n"}, func(task *planv1.Task) { task.PartOf = t1.GetId() })
		r.pass(t, 0)
		r.pass(t, 0)
		want := behind + " has diverged from origin/" + behind + " (ahead 1, behind 1)"
		if got := r.get(t, w2.GetId()).GetIntegration(); got.GetState() != planv1.IntegrationState_INTEGRATION_STATE_PENDING ||
			!strings.Contains(got.GetReason(), want) {
			t.Fatalf("W2's integration %v, want pending: %s", got, want)
		}
		if got := r.git(t, r.repo, "rev-parse", "refs/heads/"+behind); got != merged {
			t.Errorf("%s moved to %s, want left at %s", behind, got, merged)
		}
		if _, err := r.h.Push(t.Context(), r.wishID, r.projectID, behind); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("push of %s: %v, want refused: %s", behind, err, want)
		}
		if _, err := r.h.Pull(t.Context(), r.project(t), behind); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("pull of %s: %v, want refused: %s", behind, err, want)
		}
		mu.Lock()
		if n := len(slices.DeleteFunc(slices.Clone(told), func(s string) bool { return !strings.Contains(s, want) })); n != 1 {
			t.Errorf("the lead was told %d times that %s: %q, want once", n, want, told)
		}
		mu.Unlock()

		// The lead aligns them by hand: the work merges.
		r.git(t, r.repo, "switch", "--quiet", behind)
		r.git(t, r.repo, "merge", "--quiet", "--no-edit", "origin/"+behind)
		r.git(t, r.repo, "switch", "--quiet", r.branch)
		r.pass(t, 0)
		if got := r.get(t, w2.GetId()).GetIntegration(); got.GetState() != planv1.IntegrationState_INTEGRATION_STATE_COMMITTED || got.GetBranch() != behind {
			t.Fatalf("W2's integration %v once aligned, want committed into %s", got, behind)
		}
	})

	// W164: main, the wish's integration branch, behind origin's after someone else's push, is fetched and brought up
	// to it, the person's clean checkout following, before the work merges on top: the push then goes, never forced.
	t.Run("main behind the remote", func(t *testing.T) {
		t.Parallel()
		in := integrating(t)
		bare := in.remote(t)
		theirs := in.pushFromOther(t, bare, "NEWS", "theirs\n", "Theirs")

		azima := in.azima(t, in.wishID, "Letters")
		w1 := in.finished(t, "W1", map[string]string{"app/src/a.txt": "a\n"}, func(task *planv1.Task) { task.PartOf = azima.GetId() })
		in.pass(t, 0)
		if got := in.get(t, w1.GetId()).GetIntegration(); got.GetState() != planv1.IntegrationState_INTEGRATION_STATE_COMMITTED {
			t.Fatalf("W1's integration %v, want committed", got)
		}
		if !isAncestor(t.Context(), in.repo, theirs, in.tip(t)) {
			t.Errorf("%s at %s lacks origin's %s", in.branch, in.tip(t), theirs)
		}
		if got := in.remoteTip(t, bare); got != in.tip(t) {
			t.Errorf("origin at %s, want pushed at %s", got, in.tip(t))
		}
		if got := in.git(t, in.repo, "status", "--porcelain", "--untracked-files=no"); got != "" {
			t.Errorf("the person's checkout reads %q, want following, clean", got)
		}
		if got := in.git(t, in.repo, "show", "HEAD:NEWS"); got != "theirs" {
			t.Errorf("NEWS reads %q in the checkout's HEAD, want origin's", got)
		}
	})
}

// rebasedByTask names branch, on the remote, for an azima of r, merges W1's work into it and pushes it; then main moves
// on and W2, part of the azima, rebases the branch on main in its own worktree, which pushes it by force, as in wish
// Dew (tilasm L14). It returns the azima, the commit the branch was merged and pushed at, and the one pushed by force.
func rebasedByTask(t *testing.T, r *requests, branch string) (azima *planv1.Task, merged, pushed string) {
	t.Helper()
	named := r.onRemote(t, r.fork, branch, "roles.txt")
	r.git(t, r.repo, "branch", branch, named)
	azima = r.azima(t, r.wishID, "Roles")
	if _, err := r.nameBranch(t, azima.GetId(), branch); err != nil {
		t.Fatal(err)
	}
	w1 := r.finished(t, "W1", map[string]string{"app/src/w1.txt": "w1\n"}, func(task *planv1.Task) { task.PartOf = azima.GetId() })
	r.pass(t, 0)
	if got := r.get(t, w1.GetId()).GetIntegration(); got.GetState() != planv1.IntegrationState_INTEGRATION_STATE_COMMITTED || got.GetBranch() != branch {
		t.Fatalf("W1's integration %v, want committed into %s", got, branch)
	}
	r.git(t, r.repo, "push", "--quiet", "origin", branch)
	merged = r.git(t, r.repo, "rev-parse", "refs/heads/"+branch)

	main := r.mainMoves(t)
	w2 := r.finished(t, "W2", nil, func(task *planv1.Task) { task.PartOf = azima.GetId() })
	wt := w2.GetWorktree()
	r.git(t, wt, "reset", "--quiet", "--hard", merged) // W2 starts from the branch, as a worker does.
	r.git(t, wt, "rebase", "--quiet", main)
	writeFile(t, wt, "app/src/gen.txt", "regenerated\n")
	commitAll(t, wt, "Regenerated after the rebase on main")
	r.git(t, wt, "push", "--quiet", "--force", "origin", "HEAD:refs/heads/"+branch)
	pushed = r.git(t, wt, "rev-parse", "HEAD")
	if isAncestor(t.Context(), r.repo, merged, pushed) {
		t.Fatalf("W2's push %s holds %s: no rewrite", pushed, merged)
	}
	return azima, merged, pushed
}

// TestFollowRewrite (W81, Q48): a branch Djinn pushes, rewritten by one of the wish's tasks in its own worktree and
// pushed by force from there, follows the commit pushed, the lead told; once the remote deletes it, its merged
// request's, a fetch forgets the remote's copy. A commit on the branch the task never held keeps them apart.
func TestFollowRewrite(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	t.Run("follows a task's rebase pushed by force", func(t *testing.T) {
		t.Parallel()
		r := withRequests(t)
		var mu sync.Mutex
		var told []string
		r.h.NotifyLead(func(_ context.Context, ev *planv1.LeadEvent) error {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, ev.GetText())
			return nil
		})
		const branch = "ABC-3510-old-role-types"
		_, merged, pushed := rebasedByTask(t, r, branch)

		r.pass(t, 0)
		if got := r.git(t, r.repo, "rev-parse", "refs/heads/"+branch); got != pushed {
			t.Fatalf("%s at %s, want following W2's push %s", branch, got, pushed)
		}
		if got := r.git(t, r.repo, "reflog", "show", "--format=%H", "refs/heads/"+branch, "--"); !strings.Contains(got, merged) {
			t.Errorf("the reflog of %s lacks its former tip %s: %q", branch, merged, got)
		}
		want := branch + " follows origin/" + branch + ", rewritten by W2 and pushed by force"
		mu.Lock()
		if n := len(slices.DeleteFunc(slices.Clone(told), func(s string) bool { return !strings.Contains(s, want) })); n != 1 {
			t.Errorf("the lead was told %d times that %s: %q, want once", n, want, told)
		}
		if slices.ContainsFunc(told, func(s string) bool { return strings.Contains(s, "has diverged") }) {
			t.Errorf("the lead was told the branch diverged: %q", told)
		}
		mu.Unlock()

		// The request merges and the remote deletes its branch: the next fetch forgets origin's copy.
		r.git(t, r.bare, "branch", "--quiet", "-D", branch)
		if _, err := r.h.Pull(t.Context(), r.project(t), ""); err != nil {
			t.Fatal(err)
		}
		if _, err := git(t.Context(), r.repo, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch); err == nil {
			t.Errorf("origin/%s still cached once the remote deleted it", branch)
		}
		if got := r.git(t, r.repo, "rev-parse", "refs/heads/"+branch); got != pushed {
			t.Errorf("%s at %s once the remote deleted it, want left at %s", branch, got, pushed)
		}
	})

	t.Run("a commit the task never held keeps them apart", func(t *testing.T) {
		t.Parallel()
		r := withRequests(t)
		const branch = "ABC-3510-old-role-types"
		_, merged, _ := rebasedByTask(t, r, branch)

		// A commit lands on the local branch after W2 started from it: the rewrite never held it.
		r.git(t, r.repo, "switch", "--quiet", branch)
		writeFile(t, r.repo, "app/src/late.txt", "late\n")
		commitAll(t, r.repo, "Late")
		late := r.git(t, r.repo, "rev-parse", "HEAD")
		r.git(t, r.repo, "switch", "--quiet", r.branch)
		if late == merged {
			t.Fatal("no late commit")
		}
		want := branch + " has diverged from origin/" + branch
		if _, err := r.h.Pull(t.Context(), r.project(t), branch); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("pull of %s: %v, want refused: %s", branch, err, want)
		}
		if got := r.git(t, r.repo, "rev-parse", "refs/heads/"+branch); got != late {
			t.Errorf("%s moved to %s, want left at %s", branch, got, late)
		}
	})
}

// TestPull (W164): a branch Djinn pushes, behind the remote's, is pulled from the projects list, a fast-forward; one
// checked out in the developer's own worktree with changes not committed is left as it is, by the pull and by the
// merge of work into it, which waits and tells the lead; committed, both go on.
func TestPull(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	t.Run("fast forwards from list", func(t *testing.T) {
		t.Parallel()
		r := withRequests(t)
		const branch = "ABC-77-pull"
		start := r.onRemote(t, r.fork, branch, "start.txt")
		t1 := r.azima(t, r.wishID, "Pull")
		if _, err := r.nameBranch(t, t1.GetId(), branch); err != nil {
			t.Fatal(err)
		}

		// Pulled from the list: fetched, then fast-forwarded.
		mate := r.onRemote(t, start, branch, "mate.txt")
		r.git(t, r.repo, "update-ref", "refs/remotes/origin/"+branch, start)
		pulls, err := r.h.Pull(t.Context(), r.project(t), "")
		if err != nil {
			t.Fatal(err)
		}
		if len(pulls) != 1 || pulls[0].GetBranch() != branch || pulls[0].GetOldSha() != start || pulls[0].GetSha() != mate ||
			pulls[0].GetRefused() != "" {
			t.Errorf("pulls %v, want %s from %s to %s", pulls, branch, start, mate)
		}
		if got := r.git(t, r.repo, "rev-parse", "refs/heads/"+branch); got != mate {
			t.Errorf("%s at %s, want pulled to %s", branch, got, mate)
		}
		if pulls, err := r.h.Pull(t.Context(), r.project(t), ""); err != nil || len(pulls) != 0 {
			t.Errorf("pull again: %v, %v, want nothing to do", pulls, err)
		}
	})

	t.Run("refuses under dirty developer checkout", func(t *testing.T) {
		t.Parallel()
		r := withRequests(t)
		var mu sync.Mutex
		var told []string
		r.h.NotifyLead(func(_ context.Context, ev *planv1.LeadEvent) error {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, ev.GetText())
			return nil
		})
		const branch = "ABC-77-pull"
		start := r.onRemote(t, r.fork, branch, "start.txt")
		t1 := r.azima(t, r.wishID, "Pull")
		if _, err := r.nameBranch(t, t1.GetId(), branch); err != nil {
			t.Fatal(err)
		}

		// The developer's own checkout of it holds changes: nothing moves it.
		// Git names a worktree by its resolved path: on macOS t.TempDir() is a link (docs/pitfalls.md).
		tmp, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		dev := filepath.Join(tmp, "dev")
		r.git(t, r.repo, "worktree", "add", "--quiet", dev, branch)
		writeFile(t, dev, "app/src/start.txt", "mine\n")
		mate2 := r.onRemote(t, start, branch, "mate2.txt")
		want := "your checkout of it, " + dev + ", has changes not committed"
		if _, err := r.h.Pull(t.Context(), r.project(t), branch); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("pull under a checkout with changes: %v, want refused: %s", err, want)
		}
		w1 := r.finished(t, "W1", map[string]string{"app/src/w1.txt": "w1\n"}, func(task *planv1.Task) { task.PartOf = t1.GetId() })
		r.pass(t, 0)
		if got := r.get(t, w1.GetId()).GetIntegration(); got.GetState() != planv1.IntegrationState_INTEGRATION_STATE_PENDING ||
			!strings.Contains(got.GetReason(), want) {
			t.Fatalf("W1's integration %v, want pending: %s", got, want)
		}
		if got := r.git(t, r.repo, "rev-parse", "refs/heads/"+branch); got != start {
			t.Errorf("%s moved to %s under a checkout with changes, want left at %s", branch, got, start)
		}
		if got := r.git(t, dev, "status", "--porcelain", "--untracked-files=no"); got != "M app/src/start.txt" {
			t.Errorf("the developer's checkout reads %q, want its change kept", got)
		}
		mu.Lock()
		if !slices.ContainsFunc(told, func(s string) bool { return strings.Contains(s, want) }) {
			t.Errorf("the lead was told %q, want: %s", told, want)
		}
		mu.Unlock()

		// Committed: the branch is brought up to the remote's, the checkout following, and the work merges.
		r.git(t, dev, "checkout", "--quiet", "--", ".")
		r.pass(t, 0)
		if got := r.get(t, w1.GetId()).GetIntegration(); got.GetState() != planv1.IntegrationState_INTEGRATION_STATE_COMMITTED {
			t.Fatalf("W1's integration %v, want committed", got)
		}
		if !isAncestor(t.Context(), r.repo, mate2, "refs/heads/"+branch) {
			t.Errorf("%s lacks the remote's %s", branch, mate2)
		}
		if got, want := r.git(t, dev, "rev-parse", "HEAD"), r.git(t, r.repo, "rev-parse", "refs/heads/"+branch); got != want {
			t.Errorf("the developer's checkout at %s, want following %s at %s", got, branch, want)
		}
	})
}

// TestFollowMain (W1635, tilasm L152): a fetch of main brings the local main up to the remote's, a fast-forward only,
// the developer's clean checkout of it following; a checkout with changes not committed, a local commit the remote
// lacks, or a wish that lands its work in main leaves it as it is.
func TestFollowMain(t *testing.T) {
	testx.Portable(t)
	t.Parallel()

	// follow sets up a wish on its own branch, main pushed to a remote that a teammate then moves on, and the
	// developer's checkout of main in its own worktree when checkout; prepare changes what it needs before the fetch.
	// It fetches main and returns the integration, main's name, where it was, and the teammate's commit.
	follow := func(t *testing.T, checkout bool, prepare func(in *integration, main, dir string)) (in *integration, main, dir, old, theirs string) {
		t.Helper()
		in = integrating(t, WithTick(time.Hour))
		bare := in.remote(t)
		ctx := t.Context()
		var err error
		if main, _, err = plan.DefaultReference(ctx, in.repo); err != nil {
			t.Fatal(err)
		}
		if strings.EqualFold(main, in.branch) {
			t.Fatalf("the wish integrates into %s: want a branch of its own", main)
		}
		old = in.git(t, in.repo, "rev-parse", "refs/heads/"+main)
		in.git(t, in.repo, "branch", "--quiet", "--set-upstream-to=origin/"+main, main)
		if checkout {
			dir = filepath.Join(t.TempDir(), "main")
			in.git(t, in.repo, "worktree", "add", "--quiet", dir, main)
		}
		theirs = in.pushMainFromOther(t, bare, main)
		if prepare != nil {
			prepare(in, main, dir)
		}
		project := in.project(t)
		if err := in.h.fetchMain(ctx, "", project.GetDirectory(), "refs/remotes/origin/"+main); err != nil {
			t.Fatalf("fetchMain: %v", err)
		}
		if got := commitOf(ctx, in.repo, "refs/remotes/origin/"+main); got != theirs {
			t.Fatalf("origin/%s at %s, want the teammate's %s", main, got, theirs)
		}
		return in, main, dir, old, theirs
	}

	t.Run("clean checkout behind", func(t *testing.T) {
		t.Parallel()
		in, main, dir, _, theirs := follow(t, true, nil)
		if got := in.git(t, in.repo, "rev-parse", "refs/heads/"+main); got != theirs {
			t.Errorf("%s at %s, want brought up to origin's %s", main, got, theirs)
		}
		if got := in.git(t, dir, "status", "--porcelain"); got != "" {
			t.Errorf("the checkout of %s reads %q, want following, clean", main, got)
		}
		if got := in.git(t, dir, "show", "HEAD:NEWS"); got != "theirs" {
			t.Errorf("NEWS reads %q in the checkout's HEAD, want origin's", got)
		}
	})

	t.Run("changes not committed", func(t *testing.T) {
		t.Parallel()
		in, main, dir, old, _ := follow(t, true, func(in *integration, _, dir string) {
			writeFile(t, dir, "app/gen/index.txt", "mine\n")
		})
		if got := in.git(t, in.repo, "rev-parse", "refs/heads/"+main); got != old {
			t.Errorf("%s at %s, want left at %s under a checkout with changes", main, got, old)
		}
		if got := in.git(t, dir, "status", "--porcelain", "--untracked-files=no"); got != "M app/gen/index.txt" {
			t.Errorf("the checkout of %s reads %q, want the change kept", main, got)
		}
	})

	t.Run("local commit", func(t *testing.T) {
		t.Parallel()
		var mine string
		in, main, _, _, _ := follow(t, true, func(in *integration, _, dir string) {
			writeFile(t, dir, "app/src/mine.txt", "mine\n")
			commitAll(t, dir, "Mine")
			mine = in.git(t, dir, "rev-parse", "HEAD")
		})
		if got := in.git(t, in.repo, "rev-parse", "refs/heads/"+main); got != mine {
			t.Errorf("%s at %s, want left at its own commit %s, diverged from origin's", main, got, mine)
		}
	})

	t.Run("main not checked out", func(t *testing.T) {
		t.Parallel()
		in, main, _, _, theirs := follow(t, false, nil)
		if got := in.git(t, in.repo, "rev-parse", "refs/heads/"+main); got != theirs {
			t.Errorf("%s at %s, want brought up to origin's %s", main, got, theirs)
		}
		if got := plan.CheckedOutBranch(t.Context(), in.repo); got != in.branch {
			t.Errorf("the developer's checkout is on %s, want left on %s", got, in.branch)
		}
	})

	// A main with no upstream is the developer's own: origin, pushTarget's fallback, is no remote of it (PR #68).
	t.Run("no upstream", func(t *testing.T) {
		t.Parallel()
		in, main, _, old, _ := follow(t, true, func(in *integration, main, _ string) {
			in.git(t, in.repo, "branch", "--unset-upstream", main)
		})
		if got := in.git(t, in.repo, "rev-parse", "refs/heads/"+main); got != old {
			t.Errorf("%s at %s, want left at %s without an upstream", main, got, old)
		}
	})

	// A wish of a project in another folder of the same repository lands in main: the branch is the same (PR #68).
	t.Run("a wish in another folder lands in main", func(t *testing.T) {
		t.Parallel()
		in, main, _, old, _ := follow(t, true, func(in *integration, main, _ string) {
			web := filepath.Join(in.repo, "web")
			writeFile(t, web, ".keep", "")
			wishID, projectID := in.wish(t, web)
			if _, err := in.wishes.SetIntegration(t.Context(), connect.NewRequest(&planv1.WishServiceSetIntegrationRequest{
				WishId: wishID, ProjectId: projectID, Branch: main,
			})); err != nil {
				t.Fatal(err)
			}
		})
		if got := in.git(t, in.repo, "rev-parse", "refs/heads/"+main); got != old {
			t.Errorf("%s at %s, want left at %s for the other folder's wish", main, got, old)
		}
	})

	// main is the branch a wish lands in: its integration catches main up before it merges (catchUp), never the fetch.
	t.Run("a wish lands in main", func(t *testing.T) {
		t.Parallel()
		in, main, _, old, _ := follow(t, true, func(in *integration, main, _ string) {
			if _, err := in.wishes.SetIntegration(t.Context(), connect.NewRequest(&planv1.WishServiceSetIntegrationRequest{
				WishId: in.wishID, ProjectId: in.projectID, Branch: main,
			})); err != nil {
				t.Fatal(err)
			}
		})
		if got := in.git(t, in.repo, "rev-parse", "refs/heads/"+main); got != old {
			t.Errorf("%s at %s, want left at %s for the wish's integration", main, got, old)
		}
	})
}

// pushMainFromOther commits NEWS on top of bare's main, a teammate's push, directly in bare, and returns the commit.
func (in *integration) pushMainFromOther(t *testing.T, bare, main string) string {
	t.Helper()
	wt := t.TempDir()
	in.git(t, bare, "read-tree", main)
	writeFile(t, wt, "NEWS", "theirs\n")
	in.git(t, bare, "--work-tree="+wt, "add", "NEWS")
	tree := in.git(t, bare, "write-tree")
	sha := in.git(t, bare, "-c", "user.name=Other", "-c", "user.email=other@example.com", "commit-tree", tree, "-p", main, "-m", "Theirs")
	in.git(t, bare, "update-ref", "refs/heads/"+main, sha)
	return sha
}
