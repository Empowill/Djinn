package harness

// A branch the developer names for a wish or an azima may live on the remote already, the branch of an open pull
// request: Djinn makes its local branch from the remote's, never from main (wish Dew, 13/10/2026: three azimas named
// after open merge requests got main's history, without the requests' own commits, and nothing could be pushed). A
// local branch behind the remote's is brought up to it before Djinn merges into it (catchUp); one that diverged from
// it takes no work and no push until a person aligns them, and Djinn says so to the lead.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/gitx"
	"github.com/empowill/djinn/internal/logx"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/store"
)

// fetchBranch fetches branch from the remote Djinn pushes it to (pushTarget): the remote's branch, shown as
// <remote>/<name>, and its commit; "" for both when the repository has no remote, the commit "" when the remote has no
// such branch. An error when the remote did not answer: the commit is then the remote's as this repository last saw it.
func fetchBranch(ctx context.Context, repo, branch string) (shown, sha string, err error) {
	remote, target := pushTarget(ctx, repo, branch)
	if remote == "" {
		return "", "", nil
	}
	shown = remote + "/" + target
	fetching, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	if sha, err = gitx.FetchBranch(fetching, repo, remote, target); err != nil {
		return shown, commitOf(ctx, repo, "refs/remotes/"+shown), err
	}
	return shown, sha, nil
}

// apartText says how branch, at ours, stands against shown, the remote's branch at theirs, which holds commits it
// lacks.
func apartText(ctx context.Context, repo, branch, shown, ours, theirs string) string {
	ahead, behind := "?", "?"
	if counts, err := git(ctx, repo, "rev-list", "--left-right", "--count", ours+"..."+theirs); err == nil {
		if a, b, ok := strings.Cut(counts, "\t"); ok {
			ahead, behind = a, b
		}
	}
	return fmt.Sprintf("%s has diverged from %s (ahead %s, behind %s)", branch, shown, ahead, behind)
}

// alignText says how a person aligns a branch with shown, the remote's, which holds commits it lacks.
func alignText(shown string) string {
	return fmt.Sprintf("merge %s into it, or reset it to %s if its own commits are not wanted", shown, shown)
}

// tellApart tells the lead of wish, once for each why, that branch stands apart from its remote's, why says how.
func (h *Harness) tellApart(ctx context.Context, wish *planv1.Wish, why string) {
	key := wish.GetId() + "\x00" + why
	h.mu.Lock()
	told := h.toldApart[key]
	h.toldApart[key] = true
	h.mu.Unlock()
	if !told {
		h.tellLead(ctx, planv1.LeadEventKind_LEAD_EVENT_KIND_MOVE, wish.GetId(), "", "Djinn: "+why+".")
	}
}

// Catching up (W164, 16/10/2026, the developer: "you never know"): before Djinn merges work, or main, into a branch,
// it fetches the remote's branch and brings its own up to it when it is behind, a fast-forward, the person's clean
// checkout of it following (moveBranch). One that diverged, or whose checkout holds changes not committed, is left as
// it is: Djinn merges nothing into it and tells the lead. The developer pulls one by hand the same way, from the
// projects list or with djinn project pull.
//
// Rewritten by a task (W81, wish Dew, 23/10/2026: W131 rebased the branch of a merge request in its own worktree and it
// was pushed by force; the local branch stayed at the work merged before, apart from the remote's for good): a branch
// that diverged from the remote's follows it when the remote's commit is the tip of a task's branch of the wish, whose
// history held the local branch's tip before the rewrite, as its reflog says, and no checkout has the branch. The task
// rewrote every commit the local branch held, none of them lost: the branch's own reflog keeps its former tip. The lead
// hears each such move. A commit the task never held, or a teammate's push by force, still keeps them apart (Q48).

// catchUpFetchTimeout is how long the fetch before a merge may take: a remote that does not answer holds the
// integration no longer, the branch then compared with the remote's as this repository last saw it.
const catchUpFetchTimeout = 30 * time.Second

// pulled is how pullBranch left a branch: shown, the remote's branch, <remote>/<name>; the commits it moved from and to,
// both "" when it did not move; why it could not be brought up to the remote's, "" when it holds every commit there;
// held: the person's checkout of it, with changes not committed, held it; rewrittenBy: the code of the task whose
// rewrite, pushed by force, it followed.
type pulled struct {
	shown, from, to, why, rewrittenBy string
	held                              bool
}

// pullBranch brings branch of repo up to its remote's branch when it is behind it, a fast-forward only: fetched first
// when fetch, else as this repository last saw it. A branch that diverged from the remote's, or whose checkout holds
// changes not committed, is left as it is, why saying so; nothing is ever forced. One that diverged follows the
// remote's when a task of tasks, the branches of the wish's tasks by their codes, read only then, rewrote it
// (rewrittenBy). The zero pulled when the repository has no remote, the remote has no such branch, or the branch holds
// every commit of the remote's. An error when fetch is asked and the remote did not answer, the branch then compared
// with the remote's as last seen.
func pullBranch(ctx context.Context, repo, branch string, fetch bool, tasks func() map[string]string) (pulled, error) {
	var p pulled
	var theirs string
	var fetchErr error
	if fetch {
		fetching, cancel := context.WithTimeout(ctx, catchUpFetchTimeout)
		p.shown, theirs, fetchErr = fetchBranch(fetching, repo, branch)
		cancel()
	} else if remote, target := pushTarget(ctx, repo, branch); remote != "" {
		p.shown = remote + "/" + target
		theirs = commitOf(ctx, repo, "refs/remotes/"+p.shown)
	}
	ours := commitOf(ctx, repo, "refs/heads/"+branch)
	if theirs == "" || ours == "" || theirs == ours || isAncestor(ctx, repo, theirs, ours) {
		return p, fetchErr
	}
	if !isAncestor(ctx, repo, ours, theirs) {
		if code := rewrittenBy(ctx, repo, branch, ours, theirs, tasks); code != "" {
			if holder, err := checkoutOf(ctx, repo, branch); err == nil && holder == "" {
				_, why, _ := moveBranch(ctx, repo, branch, ours, theirs, "djinn: follows "+p.shown+", rewritten by "+code)
				if why == "" {
					logx.L().Info("branch follows a task's rewrite", "branch", branch, "remote", p.shown, "task", code,
						"from", short8(ours), "to", short8(theirs))
					p.from, p.to, p.rewrittenBy = ours, theirs, code
					return p, fetchErr
				}
			}
		}
		p.why = apartText(ctx, repo, branch, p.shown, ours, theirs)
		return p, fetchErr
	}
	// Moved under a checkout with changes, its next commit would undo what the remote brought.
	holder, err := checkoutOf(ctx, repo, branch)
	if err != nil {
		p.why = fmt.Sprintf("%s is behind %s and cannot be brought up to it: %v", branch, p.shown, err)
		return p, fetchErr
	}
	if holder != "" {
		if changes, err := git(ctx, holder, "status", "--porcelain", "--untracked-files=no"); err != nil || changes != "" {
			p.why = fmt.Sprintf("%s is behind %s, and your checkout of it, %s, has changes not committed: it is left as it "+
				"is until you commit them or put them aside", branch, p.shown, holder)
			p.held = true
			return p, fetchErr
		}
	}
	if _, why, _ := moveBranch(ctx, repo, branch, ours, theirs, "djinn: brought up to "+p.shown); why != "" {
		p.why = fmt.Sprintf("%s is behind %s and cannot be brought up to it: %s", branch, p.shown, why)
		return p, fetchErr
	}
	logx.L().Info("branch brought up to the remote's", "branch", branch, "remote", p.shown, "from", short8(ours), "to", short8(theirs))
	p.from, p.to = ours, theirs
	return p, fetchErr
}

// rewrittenBy is the code of the task whose rewrite of branch theirs is: the tip of the task's branch, among tasks,
// whose reflog holds a commit that has ours, branch's tip, in its history; "" when none is.
func rewrittenBy(ctx context.Context, repo, branch, ours, theirs string, tasks func() map[string]string) string {
	if tasks == nil {
		return ""
	}
	out, err := git(ctx, repo, "for-each-ref", "--points-at", theirs, "--format=%(refname:short)", "refs/heads")
	if err != nil || out == "" {
		return ""
	}
	codes := tasks()
	for _, b := range strings.Fields(out) {
		code, ok := codes[b]
		if !ok || b == branch {
			continue
		}
		tips, err := git(ctx, repo, "reflog", "show", "--format=%H", "refs/heads/"+b, "--")
		if err != nil || tips == "" {
			continue
		}
		// None of ours's commits is left out of what the task's branch held, at one time or another.
		held := strings.Fields(tips)
		slices.Sort(held)
		left, err := git(ctx, repo, append([]string{"rev-list", "--count", ours, "--not"}, slices.Compact(held)...)...)
		if err == nil && left == "0" {
			return code
		}
	}
	return ""
}

// taskBranches is a pullBranch tasks: the branches of the tasks of the wish wishID, by their codes.
func (h *Harness) taskBranches(ctx context.Context, wishID string) func() map[string]string {
	return func() map[string]string {
		tasks, err := store.List[*planv1.Task](ctx, h.store, store.Where{"wish_id": wishID})
		if err != nil {
			return nil
		}
		codes := map[string]string{}
		for _, t := range tasks {
			if t.GetBranch() != "" {
				codes[t.GetBranch()] = t.GetCode()
			}
		}
		return codes
	}
}

// tellRewrite tells the lead of the wish wishID that branch followed the rewrite p says, pushed by force.
func (h *Harness) tellRewrite(ctx context.Context, wishID, branch string, p pulled) {
	if p.rewrittenBy == "" {
		return
	}
	h.tellLead(ctx, planv1.LeadEventKind_LEAD_EVENT_KIND_MOVE, wishID, p.rewrittenBy, fmt.Sprintf(
		"Djinn: %s follows %s, rewritten by %s and pushed by force: %s to %s; its reflog keeps the former commits.",
		branch, p.shown, p.rewrittenBy, short8(p.from), short8(p.to)))
}

// catchUp brings branch, which Djinn is about to merge into for wish, up to its remote's (pullBranch), fetched first
// when fetch, once a pass; and says why nothing may merge into it when it could not be: it diverged from the remote's,
// or the person's checkout of it holds changes, the lead told once. Main too, when it is the branch work lands in.
func (h *Harness) catchUp(ctx context.Context, wish *planv1.Wish, repo, branch string, fetch bool) string {
	// While the network is down, the remote's branch as this repository last saw it (network.go).
	p, err := pullBranch(ctx, repo, branch, fetch && !h.netHolds() && passMemoOf(ctx).fetchDue(repo, branch),
		h.taskBranches(ctx, wish.GetId()))
	if err != nil {
		logx.L().Warn("fetch before a merge", "branch", branch, "err", err)
		h.netSign(planv1.Provider_PROVIDER_UNSPECIFIED, err.Error(), false)
	}
	h.tellRewrite(ctx, wish.GetId(), branch, p)
	if p.why == "" {
		return ""
	}
	why := p.why + ": Djinn merges nothing into it until then"
	if !p.held {
		why = p.why + ": Djinn merges nothing into it and pushes it no more until they are aligned, by hand (" +
			alignText(p.shown) + "); Djinn never forces a push"
	}
	h.tellApart(ctx, wish, why)
	return why
}

// Following main (W1635, 09/12/2026, L152): each fetch of main by Djinn moved only the remote's branch, origin/main;
// the developer's local main, and their checkout of it, stayed behind until they pulled it themselves, unless a wish
// lands its work in main (catchUp). Now a fetch of main brings the local main up to the remote's when it is behind it,
// a fast-forward with pullBranch's guards: a checkout of it with changes not committed, or a local commit the remote
// lacks, leaves it as it is, the refusal logged only, the lead not told. A main a wish lands its work in is left to
// that wish's integration, which catches it up before it merges (catchUp): never moved under it.

// followMain brings the local main of repo up to ref, the remote's branch fetchMain has just fetched, when ref is the
// reference branch of a project in repo, the local branch exists and has ref for upstream, and no wish lands its work
// in it (landsInMain). A refusal is logged once until its reason changes.
func (h *Harness) followMain(ctx context.Context, repo, ref string) {
	if ctx.Err() != nil {
		return
	}
	main := h.mainOfRef(ctx, repo, ref)
	if main == "" || commitOf(ctx, repo, "refs/heads/"+main) == "" {
		return
	}
	// Its own upstream, not pushTarget's: without one, pushTarget falls back to origin, and a main the developer
	// keeps apart from any remote would move (PR #68).
	c := readRemotes(ctx, repo)
	if remote := c.remote[main]; remote == "" || remote == "." ||
		"refs/remotes/"+remote+"/"+strings.TrimPrefix(c.merge[main], "refs/heads/") != ref {
		return // No upstream, or another branch: ref is no remote's main for it.
	}
	if h.landsInMain(ctx, repo, main) {
		return
	}
	p, _ := pullBranch(ctx, repo, main, false, nil)
	h.mu.Lock()
	told := h.mainLeft[repo] == p.why
	h.mainLeft[repo] = p.why
	h.mu.Unlock()
	if p.why != "" && !told {
		logx.L().Info("main left behind the remote's", "repo", repo, "branch", main, "why", p.why)
	}
}

// mainOfRef is the local main of repo whose remote branch is ref, as mainRef names it for a project of the repository
// from its main_branch setting; "" when ref is no project's reference branch there.
func (h *Harness) mainOfRef(ctx context.Context, repo, ref string) string {
	projects, err := store.List[*planv1.Project](ctx, h.store, nil)
	if err != nil {
		return ""
	}
	for _, p := range projects {
		if !p.GetGit() || p.GetDirectory() != repo {
			continue
		}
		settings, err := plan.LoadSettings(h.home, p)
		if err != nil {
			continue
		}
		if main, mref, err := mainRef(ctx, repo, settings.MainBranch); err == nil && mref == ref {
			return main
		}
	}
	return ""
}

// landsInMain tells whether a wish, active or paused, lands its work in main, a branch of repo: the integration
// branch it records for a project in the same repository as repo, its common git folder, since projects in two
// folders of one repository share its branches (PR #68). Its integration catches main up before it merges (catchUp).
func (h *Harness) landsInMain(ctx context.Context, repo, main string) bool {
	projects, err := store.List[*planv1.Project](ctx, h.store, nil)
	if err != nil {
		return true // Unknown: main is left alone.
	}
	wishes, err := store.List[*planv1.Wish](ctx, h.store, nil)
	if err != nil {
		return true
	}
	common, _, err := repoPlace(ctx, repo)
	if err != nil {
		return true
	}
	for _, p := range projects {
		if !p.GetGit() {
			continue
		}
		lands := slices.ContainsFunc(wishes, func(w *planv1.Wish) bool {
			state := w.GetState()
			return (state == planv1.WishState_WISH_STATE_ACTIVE || state == planv1.WishState_WISH_STATE_PAUSED) &&
				slices.Contains(w.GetProjectIds(), p.GetId()) &&
				strings.EqualFold(plan.IntegrationBranchOf(w, p.GetId()), main)
		})
		if !lands {
			continue
		}
		if p.GetDirectory() == repo {
			return true
		}
		// A folder gone or no longer a repository shares nothing.
		if theirs, _, err := repoPlace(ctx, p.GetDirectory()); err == nil && samePath(theirs, common) {
			return true
		}
	}
	return false
}

// Pull brings the branches of project's syncs that are behind their remote up to it, each fetched first (pullBranch):
// only branch when it is named, a refusal then an error; else every sync, each refusal said in its pull. A branch work
// merges into is refused, as one that diverged or whose checkout holds changes; the lead of its wish is not told: the
// developer asked, and reads the answer.
func (h *Harness) Pull(ctx context.Context, project *planv1.Project, branch string) ([]*planv1.BranchPull, error) {
	syncs, err := h.Syncs(ctx, project)
	if err != nil {
		return nil, err
	}
	if branch != "" {
		syncs = slices.DeleteFunc(syncs, func(s *planv1.ProjectSync) bool { return s.GetBranch() != branch })
		if len(syncs) == 0 {
			return nil, fmt.Errorf("%w: %s is no branch Djinn pushes in %s", store.ErrNotFound, branch, project.GetName())
		}
	}
	repo := project.GetDirectory()
	var pulls []*planv1.BranchPull
	for _, sync := range syncs {
		pull := &planv1.BranchPull{Branch: sync.GetBranch(), Remote: sync.GetRemote() + "/" + sync.GetTarget()}
		if why := h.mergeInto(ctx, project, sync); why != "" {
			pull.Refused = why + ": pull it once that merge has ended"
		} else if _, _, err := fetchBranch(ctx, repo, sync.GetBranch()); err != nil {
			pull.Refused = fmt.Sprintf("Djinn cannot tell where %s stands: %v", pull.GetRemote(), err)
		} else if p, _ := pullBranch(ctx, repo, sync.GetBranch(), false, h.taskBranches(ctx, sync.GetWishId())); p.why == "" &&
			p.to == "" && branch == "" {
			continue // It holds every commit of the remote's: nothing to say.
		} else {
			h.tellRewrite(ctx, sync.GetWishId(), sync.GetBranch(), p)
			pull.Remote = cmp.Or(p.shown, pull.GetRemote())
			pull.OldSha, pull.Sha, pull.Refused = p.from, p.to, p.why
		}
		if branch != "" && pull.GetRefused() != "" {
			return nil, errors.New(pull.GetRefused())
		}
		pulls = append(pulls, pull)
	}
	if len(pulls) > 0 {
		h.notify()
	}
	return pulls, nil
}

// mergeInto says what merges into the branch of sync, in project, now: a batch of work, a merge worker, or a
// correction of main's merge; "" when nothing does.
func (h *Harness) mergeInto(ctx context.Context, project *planv1.Project, sync *planv1.ProjectSync) string {
	wish, err := store.Get[*planv1.Wish](ctx, h.store, sync.GetWishId())
	if err != nil {
		return ""
	}
	tasks, err := store.List[*planv1.Task](ctx, h.store, store.Where{"wish_id": wish.GetId()})
	if err != nil {
		return ""
	}
	if id := sync.GetAzimaId(); id != "" {
		if i := slices.IndexFunc(tasks, func(t *planv1.Task) bool { return t.GetId() == id }); i >= 0 {
			return plan.AzimaMergeRunning(tasks[i], tasks, sync.GetBranch())
		}
	}
	return plan.MergeRunning(wish, tasks, project.GetId())
}
