# Push

Pushing a wish's branch to the remote is Djinn's job, never a worker's. Djinn pushes the wish's
[integration branch](#integration-branch), or each azima's branch under the per-azima
[push strategy](#push-strategy), once the project's push checks pass on it, with your own Git credentials, and never by
force.

Each project has a **push cadence**: **Standard**, where Djinn pushes by itself at the right moments, or **On demand**,
where it pushes only when you ask.

## Why Djinn pushes, and not the workers

- **One CI run per push, not per worker.** Ten workers pushing ten branches would start ten pipelines; Djinn pushes the
  wish's branch once a batch of work is in, checked.
- **Checked before it leaves the machine.** The push checks, the long ones such as the whole test suite, run on the
  exact commit about to be pushed, while the merges go on.
- **Never forced.** A forced push can erase a teammate's work and the place of every review. Djinn never forces; when
  it cannot push without forcing, it stops and says so.
- **One door out.** In a Git project, any push a worker tries goes nowhere: Djinn alone talks to the remote.

## The two cadences

| Cadence | When Djinn pushes | When to choose it |
| --- | --- | --- |
| **Standard** | When an azima ends, once three tasks are committed and more than an hour has passed since the last push, or once main is merged into a branch already pushed: the wish's, or an open azima's. | Most projects: the remote follows the work without you thinking of it. |
| **On demand** | Only when you push. Djinn still merges each task's work into the branch, checked; it never pushes nor asks. | A branch you want to read before anyone sees it, a CI that costs, a remote you push to at set times. |

**An azima ends** when it is done or to validate, every part of it committed. A part that never commits does not
count: a [watcher](#watcher), such as the one that babysits the azima's pull request until the merge, an
[investigation](#investigation) or a mockup, running or planned, does not hold the push, nor does an azima part of it whose parts all never commit. The azima
still shows them.

**Three tasks and an hour**: three tasks committed since the last push, and more than an hour since it, or since the
wish was made before its first push. Djinn looks after each task's work is committed, and every minute. Paused and
granted wishes are not pushed by the cadence.

**Main merged into a pushed branch**: when Djinn merges main into the wish's integration branch, or, under the
per-azima [push strategy](#push-strategy), into the branch of an azima not done, and the branch's remote holds it
already, the branch is pushed as after a task's work, no task needed: its pull request's CI then runs on main as it is.
A branch never pushed waits for its work. In a wish set to ask first, Djinn asks the same push question; on demand,
nothing is pushed. Each move of main that Djinn merges thus runs the push checks once more on each such branch.

**Merged safely first.** A push that is due waits while finished work is still in line for the branch, being merged,
while a correction repairs it, or while a review worker commits what a task left not committed: no push check runs
meanwhile, and Djinn pushes once all of it is in and checked, however long that takes. The tasks' events say it: *a push
of feat/invoice-pdf is due (the azima A2 ends); it waits for W7, W8 to merge*.

**Merges go on during the push checks.** The push checks run apart, in a worktree of their own, on the commit the
branch was at when they began: the work that ends meanwhile merges at once, its commit checks run, and the tasks that
wait for it start. As soon as work is in line for the branch, a task's work waiting or being merged, a conflict or a red
merge being corrected, a review started, the push checks Djinn started stop: their gate, their machine slot and their
memory go to the merge, nothing is pushed nor held, nothing is recorded red, and the tasks' events say it (*the push
checks of feat/invoice-pdf at 1a2b3c4d stop: W9 queued to merge into it*). Djinn checks the branch again once nothing is
in line. Your own push, or one you approved, is never stopped for that: when a merge moves the branch during its checks,
they are moot, and it checks the new tip at once instead, three times at most.

**Each push waits only for its own worktree.** A wish's push checks run in a worktree of their own for each project:
another project's push, or another wish's, runs beside them and never waits for their end.

### Changing the cadence

Click the project in the side panel: its view has **Push cadence**, with **Standard**, *Pushes at an azima's end or
after 3 tasks and an hour*, and **On demand**, *Pushes only when you ask*. The switch writes your own settings file: it
changes the cadence for you, not for your team. A team that wants another default writes it in the repository's
settings. See [Project and settings](#project-and-settings).

On demand, the top of each wish says **pushes on demand**.

A single wish can also push sooner or later than the standard, or ask you before each push: *Push feat/invoice-pdf to
origin? (3 commits: …)*, answered **Push it** or **Not now**. Ask the Djinn for it; the window has no switch for it.

## Pushing yourself

Wherever a branch differs from its remote, the window shows a line for it: under the project in the side panel, in the
project's view, and on an azima's card under the per-azima strategy. Each line names the branch and counts the commits:
**feat/invoice-pdf ↑2 ↓1**, two to push, one on the remote the branch lacks. Its tooltip says which wish, or which azima,
it belongs to.

The push button at the end of the line, *Push feat/invoice-pdf* on hover, pushes that branch alone. It shows when the
branch has commits to push. Past three branches, the lines fold behind the first two.

**What main holds waits for no push.** A commit already in the remote's main, or in the branch an azima lands in, is
never counted to push: a branch whose merge request merged it into main, its remote copy left behind, has no line. A done
azima's branch whose every commit is in main is **landed**: its card says **Landed in main**, and the cross beside it
forgets its sync, so that Djinn lists it no more; nothing is deleted, here or on the remote, and a new commit on the
branch brings it back. The command line does the same with the project's forget-sync command, given the project and
the branch; it refuses a branch with commits to push.

Your push is a push like Djinn's: the push checks run first, it never forces, and it works in either cadence.
Nothing skips the push checks.

While a push runs, the line follows it, whoever started it, you or Djinn:

| The line shows | What happens |
| --- | --- |
| A spinner, *Push checks running* | The push checks run, through their gates. |
| A spinner, *Pushing feat/invoice-pdf to origin…* | Git pushes. |
| A check mark, a few seconds | Pushed. |
| A cross, *Push held: its push checks are red* | The checks failed: which, and the first lines of its output, on hover, with the correction Djinn started. |
| A cross, *The push failed* | The remote refused it, in Git's words; or the branch is the project's reference branch, which Djinn never pushes. |
| **up to date** | Nothing to push: the remote holds the branch already. |

One push runs at a time; the other buttons wait meanwhile.

## Pulling yourself

A branch's line counts with **↓** the commits its remote holds that it lacks, as Git last fetched it. When it has any, a
pull button sits beside the push button, *Pull feat/invoice-pdf: bring it up to origin/feat/invoice-pdf, a fast-forward
only* on hover. It fetches the branch, then moves it to the remote's copy; your checkout of it follows when it is clean.
The line then reads as the branch now stands.

A pull never merges, never rebases and never forces. Djinn refuses it, with a cross on the line and the reason on hover,
when:

- the branch **has diverged** from the remote's: each holds commits the other lacks; align them by hand. A branch one of
  the wish's tasks rewrote and pushed by force is no refusal: the pull brings it to the commit pushed;
- **your checkout of the branch has changes not committed**: commit them or put them aside, then pull again;
- **work is being merged into it**: pull once that merge has ended.

The command line does the same with the project's pull command, given the project, and a branch to pull only that
one; without a branch, it pulls every branch Djinn pushes in the project that is behind, and says why for each one it
refused.

Djinn does this by itself before each merge into a branch: see
[When the remote moved on](#integration-branch-when-the-remote-moved-on).

## Where it pushes

Djinn pushes to the branch's upstream when it has one, else to **origin**, else to the repository's only remote. A
repository with no remote, or with several and none of them chosen, is not pushed.

Djinn runs Git in your repository, with your own credentials, your SSH agent or your credential helper. It never
prompts for them: a push that would wait for a password typed by hand fails.

Each push is in the wish's journal, and the top of the wish shows the last one: **Pushed feat/invoice-pdf to origin, 3
commits, 2 hours ago**, with the commits on hover.

## Held pushes

Before each push, Djinn runs the project's **push checks** on the branch's tip, each through the [gate](#gates) of its
name, in the wish's push worktree, beside the one it merges in. A check that already passed on that very commit, as a
commit check for instance, is not run again.

When a push check is red, the push is **held**:

- The top of the wish says **The push is held: its checks are red**, and the branch's line shows the cross, with the
  check that failed.
- New tasks of the wish in that project whose work merges into that branch wait, saying the branch must be green
  again first: nothing more piles onto a red branch. Under the per-azima [push strategy](#push-strategy), only the
  tasks of the azima whose branch is red wait: another azima's tasks start, its branch gets its own push checks and
  pushes once they are green. The same holds while a correction repairs one azima's branch. On 07/11/2026, before this
  rule, one azima's red branch held the tasks of every other azima of the project. Corrections, investigators and [investigations](#investigation) still start, and so do the **urgent**
  tasks the Djinn marks: the one that repairs the branch once Djinn's corrections gave up on it, and one for your
  quick feedback ([Task and worker](#task-and-worker)). A repair of the red push checks the Djinn spawns starts too:
  it becomes their correction (see below). The workers already running go on, and so do those Djinn resumes, after a
  restart, a usage limit or a network outage: they were running, and their work goes in line like any. A
  [watcher](#watcher) starts too: it merges nothing. On 17/10/2026, before this rule, a restart held four running
  workers, two of them watchers, for 21 minutes behind a red branch.
- Djinn runs the push checks again when new work is committed, or when the branch moves, even by a push of yours.
  Green, the hold lifts and the push goes on.
- Never twice on the same files: a branch whose files are those the push checks were red on is not checked again,
  whatever commit it is at. When the push is due again on it, Djinn starts its correction at once instead. Only a push
  you ask for, or approve, checks such a branch again. On 17/10/2026, before this rule, the same branch ran its push
  checks nine times in three hours, red each time on the same spec, and no correction started.

### The whole output

Each red check, a push check, a commit check or the setup, keeps its **whole output** in a file of its own, in the
checks folder of the project in Djinn's data folder; the last hundred stay. The tasks' events give the file, with the
tests and specs its output names as failing: Go tests, Playwright specs with their line, Node tests. The correction's
instructions point to that file first, and its title names what failed. The branch's line and the top of the wish
still show the end of the output, on hover.

### Its correction

When the push is due again on the files its push checks were red on, or at once when the wish has no work left to commit
in the project, Djinn starts a correction worker, on the project's agent and model: a task told to make the push checks
pass without undoing what the branch did. Its instructions say that only a commit of its own has them run again: a correction that changes nothing
leaves the push held, and the next attempt, or the Djinn, takes over. It is the
branch's one repair: while it runs, nothing else merges into the branch, and when another correction already repairs
it, the push stays held until that one's work is in (see
[One repair at a time](#merges-and-corrections-one-repair-at-a-time)). The top of
the wish says **The push is held, corrected by W9**. Its work lands like any task's, and its success has the push checks
run again.

**Into the branch it repairs.** A correction's worktree starts from the branch whose push checks are red, and its work
merges back into that very branch. Under the per-azima strategy, the correction of an azima's branch is part of that
azima, the Djinn's repair too: it lands on the azima's branch, never on the wish's own branch nor on main. On 20/10/2026
two repairs of an azima's branch merged into main, and brought it the azima's work, a pull request not reviewed yet.
The branch is the one whose push is held, not the last one pushed, which may be another azima's: when the Djinn's repair
is taken, its note names it. The hold, too, belongs to that branch: each branch keeps its own, with its own correction
and its own attempts. Another azima's branch going red is held beside it, never in its place; another azima's branch
pushing green leaves it held; only its repair or its own green push lifts it. The top of the wish shows each branch
held, its branch named on hover once there are several, and the glance gives each one its line. Until 20/10/2026 a wish
had one hold per project: a second azima's branch going red took the place of the first one's hold, and counted its
runs on top of the first one's. Your answer to a push question, **Push it**, **Not now** or **Push again**, touches no
hold: Djinn asks it only past green push checks. Until 21/10/2026 it read the hold shown at the top as the question's:
**Push it** on one azima's branch started a correction of another one's, held and left to the Djinn, and did not push
the branch asked about. A push question records the branch it asks about: it stays open when another azima's push
checks go red, pushed by hand; only its own branch going red withdraws it. Until 21/10/2026 any red withdrew it, and
Djinn asked it again at the next push due. Under the per-azima strategy, a push question still open from a version
before 0.3.0 names no branch Djinn can rely on: the first start of 0.3.0 withdraws it, and Djinn asks it again when the
push is due.

**One repair per red.** A task the Djinn spawns to repair the red push checks, flagged as a repair or naming them in its
title or its instructions with the commit they failed at, becomes their correction: Djinn starts none of its own while
it runs, and the push waits for its work as for Djinn's own correction. While a correction of that red runs, Djinn's or
the Djinn's, another repair of it is refused, naming the one at work. On 17/10/2026 the Djinn's own repair and a
correction of Djinn's ran side by side on the same red, unseen by each other.

Past the project's correction attempts, two by default, Djinn stops and hands it to the Djinn, the move being its own:
retry a correction, drop the work, or leave it waiting. The Djinn decides, and asks you when it needs you. See
[Merges and corrections](#merges-and-corrections).

> **Example.** Three tasks of your wish are committed, and an hour has passed: a push is due. The push checks run the
> whole test suite, and one test fails. The push is held while other work may still land; a minute later the push is due
> again on the same files: the suite does not run again, and Djinn starts W9 to correct it, its instructions pointing
> to the whole output of the red run.
> W9 fixes the test, its work lands, the suite passes, and Djinn pushes the four commits. The wish's head reads
> **Pushed feat/invoice-pdf to origin, 4 commits, just now**.

## A protected branch is never pushed

Djinn never pushes a protected branch: a project's reference branch, main on most projects (see
[Project and settings](#project-and-settings)), or a branch its forge, GitHub or GitLab, protects, a release branch
for instance. Such a branch reaches the remote only through a merged pull or merge request. Whatever the wish, its
push strategy and the project, a push of that branch, or of a branch whose upstream is it, is refused before its push
checks run, the cadence's as your own. The branch's line shows the cross, **The push failed**, and on hover: *Djinn
never pushes main: main is the reference branch of app, which reaches its remote only through a merged pull or merge
request. The wish "Export invoices" integrates into it; give it a branch of its own, pushed and proposed as a pull
request*, followed by the command that does it, the wish's set-integration command with a branch and the flag that
creates it. For a branch the forge protects, the line names the forge's repository instead: *Djinn never pushes
release/2.4: github.com/acme/app protects release/2.4, ...* The tasks whose work waits say it once in their events;
each push due after that is refused again, with no new event.

The work stays merged in your local branch, checked. Give the wish a branch of its own, or choose the per-azima
[push strategy](#push-strategy): each azima then lands in main through its own pull request.

Djinn reads the reference branch from the project's settings and the repository, with no network: it is refused even
offline. It asks the forge which branches it protects, with gh on GitHub and glab on GitLab, signed in as you, and
keeps the answer ten minutes; a GitLab wildcard such as release/* protects every branch it matches. A remote that is a
folder, or a forge Djinn cannot read (no network, no sign-in, no access), protects nothing Djinn knows of: the push
goes on, and Djinn asks again a minute later, keeping the branches it read before. On GitHub, only branches that
already exist on the forge are read: the first push of a new branch a rule would protect is left to the forge.

A forge's branch protection does not stop an admin: until 17/11/2026, a wish that integrated into main with the wish
strategy had Djinn push main ten times since 07/11/2026, with no pull request, an admin's token letting each push pass.
That is why Djinn refuses these branches itself, rather than leave it to the forge.

## When the remote refuses

A remote may refuse a push: the branch is behind it, or protected. Djinn never forces, and asks you instead: *origin
refused the push of feat/invoice-pdf: … Djinn never forces a push: what should it do?*

- **Push again, without forcing**, once you have brought the remote's commits into the branch, or allowed the push.
- **Leave it**: Djinn tries again when the next push is due.

The top of the wish says **The remote refused the last push: Djinn asks you**, with Git's words on hover.

When the remote's copy of the branch holds commits the local branch lacks, Djinn brings the branch up to it when it
can, a fast-forward; when the two have diverged, Djinn neither pushes it nor merges more work into it until a person
aligns them, unless one of the wish's tasks rewrote the branch and pushed it by force: the branch then follows it.
See [When the remote moved on](#integration-branch-when-the-remote-moved-on).

## After a push

When the project names an install command, the window proposes to install the build Djinn just pushed, and to restart
on it. A push made without its checks is never installed by itself.

## Good to know

- **Name a push check.** It is the last guard before your team sees the work: the whole test suite, the long build.
- **On demand is per person.** The switch writes your own file; your teammates keep their cadence.
- **A held push stops new work on its branch.** Look at the red check first: a correction may already be on it.
- **Never force-push a branch Djinn pushes.** Djinn would then find the remote apart from its branch, and stop.
- **Your credentials must work without a prompt.** A push that waits for a password fails.

## Read next

- [Integration branch](#integration-branch): the branch Djinn pushes.
- [Push strategy](#push-strategy): one branch per wish, or one per azima.
- [Gates](#gates): how the push checks share the machine.
