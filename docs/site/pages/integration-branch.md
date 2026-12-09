# Integration branch

A wish's integration branch is the branch, in each of its projects, where its finished work lands. Every worker starts
from it, Djinn merges each task's work into it once checked, and Djinn pushes it. It is the one branch that holds
everything the wish has done so far in that project.

Under the per-wish [push strategy](#push-strategy), the default, a wish has one integration branch per project. Under
the per-azima strategy, each azima has a branch of its own instead, and work spawned with no azima gets an azima of its
own: the wish's integration branch only takes a correction of work of no azima merged before.

## Why an integration branch

Workers run side by side, each in a worktree and on a branch of its own, so that none steps on another. Their work has
to come together somewhere before anyone else sees it:

- **One place where the work adds up.** The tasks that come after a task start from the integration branch, so they
  build on its work, not on a copy of main from yesterday.
- **Checked before it counts.** Djinn merges each task's work into the branch only once the project's checks pass on
  the result. See [Merges and corrections](#merges-and-corrections).
- **One push for many tasks.** Djinn pushes the branch, not each worker's: one CI run per push instead of one per
  worker. See [Push](#push).
- **Your copy stays yours.** Djinn merges in a worktree of its own, never in your folder, and no worker starts from
  what your copy has checked out, nor from its changes not committed.

## Which branch it is

When you make a wish, Djinn records, in each Git project of the wish, the project's reference branch, main by default
(see [Project and settings](#project-and-settings)): whatever your copy has checked out, feat/invoices or anything else,
the wish's work lands in main until you choose another branch. A project added to the wish later gets its branch the
same way.

When Djinn finds no reference branch at that moment, the wish has none yet: the first merge takes the reference branch
then. If there is still none, the work waits, saying so, until you name one.

### The chip at the top of the wish

The top of the wish shows where its work lands, one chip per Git project: **Lands in feat/invoices**, the project's name
first when the wish has several, or **Where it lands** when none is set yet. Its tooltip says that Djinn merges the
wish's finished work into that branch, then pushes it.

A click opens the branch picker:

- **The project's local branches**, the latest commit first, eight at a time; typing narrows them. The branches Djinn
  made for its workers are left out.
- **A new branch**: type a name no branch has, and the picker offers **New branch feat/pdf from feat/invoices**. When
  the remote already holds a branch of that name, an open pull request's for instance, Djinn makes it from the remote's,
  not from the current branch.

The window then says **The wish's work now lands in feat/pdf.** The next workers start from it, and the next merges go
into it. Work already merged stays where it is.

Djinn refuses the change while a merge into the current branch is under way, naming it; change it once that merge has
ended.

### A branch named but not made

The Djinn may name a branch without making it, with the command line. The work does not wait on it: when a task's work
is about to merge and the project's repository lacks the wish's branch, Djinn makes it, from the remote's branch of
that name when the remote holds one, else from the reference branch, then merges the work into it. The task's events
say so: **djinn/T17-gate-stack was not in the project's repository: Djinn made it from main**. When Djinn cannot make
it, the remote not answering for instance, the work waits, saying why, and Djinn tries again at the next merge.

Asking for the branch to be made, on the name the wish already records, makes it the same way; once the branch is
there, asking again leaves it as it is.

Under the per-azima strategy the chip reads **Each azima lands in main**, and does not open a picker: each azima has its
branch, shown on its card. See [Push strategy](#push-strategy).

You can also ask the Djinn to change it, in its terminal or with **Write to the Djinn**.

> **Example.** You make the wish "Let customers export their invoices as PDF" in app, whose reference branch is main.
> Before the first task ends, you open the chip, type feat/invoice-pdf, and pick **New branch feat/invoice-pdf from
> main**. Every task's work now lands there, checked, and Djinn pushes it there, never to main.

## Main is a branch like any other

The integration branch is the reference branch unless you choose another, main included. In a project that names checks, Djinn
merges a wish's checked work into main when main is its integration branch, but it never pushes main: the reference
branch reaches the remote only through a merged pull or merge request. The push is refused, whatever the wish, its push
strategy and the project, and the branch's line says how to give the wish a branch of its own; see
[A protected branch is never pushed](#push-a-protected-branch-is-never-pushed).

In a project that names no check, Djinn never merges untested work into main: it merges only into a wish's own branch,
untested. A wish there whose branch is main has its work left out of any branch; its tasks' events say why, and a task
that comes after such work waits for it to reach the branch.

Give the wish a branch of its own before its first task ends, or choose the per-azima [push strategy](#push-strategy):
its work then reaches the remote, and main through a pull request.

## How workers use it

Each worker of the wish starts its worktree from the integration branch's tip, as it is when the worker starts: its
start event names the branch and the commit, as in **from feat/invoice-pdf at 1a2b3c4d**. When the remote's copy of the
branch holds commits yours lacks, and nothing of yours, the worker starts from the remote's, **from origin/main at
1a2b3c4d**; the branch the worker starts from is fetched first, unless it was within the last minute, even while
Djinn fetches at its idle pace. A wish with no integration branch yet starts
its workers from the reference branch, the remote's. Never from your copy: what it has checked out, and its changes not
committed, stay out of every worktree. Under the per-azima strategy, an azima's work starts from the azima's own branch,
cut from the remote's reference branch; see [Push strategy](#push-strategy).

A task that comes after another waits until that task's work is **committed** into the branch, not only finished: it
says **waits for W5 to be committed**. That way it starts on top of W5's work. See [Dependencies](#dependencies).

## Your checkout follows

Djinn merges in its own integration worktree, under its data folder, never in your folder: it never checks out, resets
or merges into your copy. Two cases touch it: the integration branch is the very branch your copy has checked out;
and your main, which follows the remote's (below). Git's HEAD there is that branch, so Djinn cannot move it without your
files following; moved alone, your copy would show the work undone, and your next commit would undo it. When the branch
moves:

- **Your checkout is on it and clean**: it follows, as a fast-forward would, and you see the new work in your folder.
- **Your checkout is on it with changes not committed**: Djinn leaves your files alone, and the branch with them. Moved
  under you, the branch would have your next commit undo the work. The task waits, saying that your checkout has
  changes not committed, and the branch moves once you commit them or put them aside.
- **Your checkout is on another branch**: nothing happens in your folder.

### Your main follows the remote's

Each time Djinn fetches the project's main branch, to start a worker, to keep a wish up with main, to find a merged pull
request or to read the team's configuration, it brings your local main up to the remote's when it is behind, holding
nothing the remote lacks: a fast-forward, the same moves and the same guards as above. You open your copy and main is
up to date, without a pull of your own.

- **Your checkout is on main and clean**: it follows, and the new commits show in your folder, in your editor too.
- **Your checkout is on main with changes not committed**: main stays where it is, and your files with it, until you
  commit them or put them aside; the next fetch tries again.
- **Your main holds a commit of yours the remote lacks**: main stays where it is; Djinn never merges, rebases nor
  resets it. Align them yourself, with Git.
- **Your checkout is on another branch**: main moves, your folder does not.
- **Your main tracks no remote branch**: main stays where it is; it is yours alone until you set its upstream.
- **A wish lands its work in main**, a wish of this project or of another folder of the same repository: the fetch
  leaves main to that wish, which brings it up to the remote's before each merge, and tells the Djinn when it cannot: see
  [When the remote moved on](#integration-branch-when-the-remote-moved-on).

A refusal here is only written in Djinn's log: the Djinn is not told, since no work waits on your main.

## Keeping up with main

While the wish works on its branch, others merge into the project's main branch. In a project that names checks, Djinn
keeps each active wish's branch up with main by itself, with no model:

1. **It looks** at main at most every hour, every three hours while you are away, fetching it from the remote with
   your own credentials, unless Djinn fetched it lately for another look. Your settings may say how often, and which
   branch is main: by default the remote's default branch, else main, else master. See how often Djinn fetches in
   [Project and settings](#project-and-settings).
2. **It merges** main in once main holds a **release** the branch lacks, a version tag; your settings may say at each
   commit instead, or never.
3. **It checks** the merge as it checks a task's work, in its own worktree, and moves the branch when the checks pass.
4. **A conflict or a red check** starts a correction worker, as for a task. When the corrections are spent, Djinn tells
   the Djinn, and tries again once main moves.

The top of the wish shows the last merge, **origin/main merged into feat/invoice-pdf: 4 commits, v0.2.0**, with its
commits on hover, and, when the next one waits, **The merge of main waits** and why. Once the branch was pushed, the
merge makes a push due by itself, under the Standard cadence: the branch's pull request then runs its checks on main as
it is. A branch never pushed takes the merge to the remote with its first push.

**A merge, never a rebase.** A rebase would rewrite every commit of the branch, which Djinn would then have to push by
force, and Djinn never forces a push: the people who fetched the branch, and its pull request's reviews, would lose
their place. A merge needs no model; a model only settles a conflict, when there is one.

## When the remote moved on

A teammate may push to the branch too. Before Djinn merges work, or main, into a branch, main included, it fetches the
remote's copy of that branch, the branches of a wish's azimas together in one fetch, then:

- **The branch is behind the remote's**, holding nothing the remote lacks: Djinn brings it up to the remote's, a
  fast-forward, and merges the work on top. Your checkout of the branch follows when it is clean.
- **Your checkout of the branch has changes not committed**: Djinn leaves your files alone, and the branch with them.
  The work waits, saying so, and the Djinn hears it; once you commit them or put them aside, the branch catches up and
  the work merges.
- **The branch has diverged**, each side holding commits the other lacks: Djinn merges nothing more into it and pushes
  it no more, as it would have to force the push. The work waits, saying the branch has diverged and how to align them
  by hand: merge the remote's commits into it, or reset it to the remote's if its own are not wanted. The Djinn hears
  it once. Once the branches agree, the work merges again.
- **A task rewrote the branch**, a rebase in its own worktree pushed by force from there: the branch follows the commit
  pushed, when that commit is the tip of the task's branch, the task held every commit of the branch before it rewrote
  them, and no checkout has the branch. The Djinn hears each such move; the branch's history in Git keeps its former
  commits. A commit the task never held, or a teammate's push by force, keeps the branch apart, as above.
- **The remote deleted the branch**, a merged pull request's: Djinn forgets its copy of the remote's branch, as a fetch
  that prunes would, and the projects list no longer compares the branch with a branch gone.

Djinn never forces and never rebases. A remote that does not answer within half a minute holds no merge: Djinn then
compares with the remote's copy as Git last fetched it.

You can bring a branch up to its remote yourself: see [Pulling yourself](#push-pulling-yourself).

## Good to know

- **Check the chip before the first task ends.** A new wish lands its work in the reference branch, main by default,
  which Djinn never pushes.
- **Commit or put aside your changes.** A checkout of the integration branch with changes not committed holds every
  merge into it: the tasks show **Merging** and wait.
- **Name a reference branch.** A wish in a project where Djinn finds none has nowhere to land until you name one.
- **A branch named is a branch made.** The wish's branch missing from the repository, Djinn makes it from the reference
  branch before the next merge; it never waits on a branch that is not there.
- **Changing the branch moves nothing.** Work already merged stays in the old branch; the next work goes to the new one.
- **Djinn needs a Git identity.** It merges and commits as you; without your name and email set in Git, the work waits,
  saying how to set them.

## Read next

- [Merges and corrections](#merges-and-corrections): how a task's work gets into the branch.
- [Push](#push): when and how the branch reaches the remote.
- [Push strategy](#push-strategy): one branch per wish, or one per azima.
