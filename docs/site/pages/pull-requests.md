# Pull and merge requests

A pull request, on GitHub, or a merge request, on GitLab, is how a wish's work reaches the project's main branch past
your team's review. Djinn opens them **as drafts**, **babysits** them, watching their checks, comments and conflicts
and waking the Djinn on each change, and leaves **the review and the merge to you**.

## Why Djinn stops at the draft

A developer answers for the work they put in front of others. Taking a request out of draft says "this is worth your
time": you say it, once you have read it, never an agent. So Djinn does the rest: it prepares the request, keeps it
green and answers what comes, and hands you the moments only you can decide.

| Djinn | You |
| --- | --- |
| Proposes the request when the work is ready, with a drafted title and description | Say yes, or not yet |
| Opens it as a draft | Review it, and mark it ready |
| Pushes the branch, which updates the request | |
| Watches its checks, comments and conflicts, and sets workers on them | |
| Tells you when it can be merged | Merge it |

Djinn never marks a request ready, approves it, merges it nor closes it.

## How a request gets opened

### Djinn proposes it

Djinn proposes a request when the work it would carry is ready, as a question in the wish:

- **Per wish**: once the wish has settled, no worker running and no work waiting to merge or failed, its integration
  branch pushed and holding commits main lacks: *Open a pull request to main?*
- **Per azima**: no question first. At the azima branch's first push, holding commits main lacks, Djinn opens its
  request as a draft, as below, and the Djinn hears it. While the task of the project's skill opens it, Djinn asks
  nothing, nor once it ends naming the request it opened, which the forge may list a little later. When it cannot,
  or that task ends with none open, Djinn asks once every part of the azima is committed:
  *Open a pull request for T07 to main?* Its card shows **PR proposed**.

The question carries the drafted title and description. **Open pull request** opens it, as a draft:

- **When one is open already** for the branch, Djinn takes that one, and says so.
- **When the project has a skill for opening requests**, one whose name speaks of opening or creating a pull or merge
  request, Djinn spawns a task, *Open the draft PR of* the branch, that opens it as that skill says, as a draft.
- **Otherwise** Djinn opens it itself with the forge's own command line, GitHub's or GitLab's, as a draft.
- **When it cannot**, the Djinn hears why, and that you must open it.

**Not yet** leaves it closed. Djinn does not propose the same request again: ask the Djinn when you want it opened.

See [Push strategy](#push-strategy) for which branches and which requests a wish ends in.

### A task opens it

A task may also open one, when its instructions say so, often through a project's skill. The branch must already be on
the remote: workers never push, Djinn does. See [Push](#push).

The Djinn is told that opening a request as a draft is an agent's job, and marking it ready is yours: when a task opens
one, it asks you at once to review it and take it out of draft, with the link, a button on the question that opens the
request.

## Babysitting

Once a task that opened a request ends done, Djinn watches the request by itself, in the same wish: a
[watcher](#watcher) starts on it, part of the task's azima, and the Djinn hears that the task opened it and which
watcher babysits it. The request is found by the link the task's opening printed, else by the task's branch, else by
the wish's branch.

Each change the watcher reports wakes the Djinn. What it reports is the project's skill's to say: a failed check, each
new comment (of the conversation, a review, or on a line of the diff), changes requested, a conflict, the merge. The
Djinn then does what that skill says: typically, spawn a task to fix the failed check, to make the change a reviewer
asked for, or to settle the conflict, whose work Djinn merges and pushes, which updates the request. A conflict always
gets its task at once, even when the same report also carries comments: part of the request's azima, it merges the
request's target branch into its branch and resolves, never rebasing, one at a time per request. When a worker already
runs on that branch, the resolution comes after it, and the azima's tasks not started yet wait for the resolution. The
watcher says a conflict only once, until the request is mergeable again. The Djinn answers
a reviewer's thread citing the commit that fixes it. Every comment Djinn posts on a request, the Djinn's or a worker's,
an answer in a thread, a comment or a review, ends with a visible signature, Posted by a Djinn minion, on its last
line: a reviewer reads that an agent wrote it under your login. Each worker is told at launch to sign so what it posts
on a forge, whatever the tool. The watcher, on GitHub as on GitLab, reads the comments under your login, Djinn's too:
one whose last line is the signature alone, or the hidden mark that came before it on older comments, is Djinn's own
answer, and it says nothing of it, so an answer never wakes the Djinn as a new comment of yours. Your own comments are
said, even one that quotes the signature or names it in a sentence. On GitHub as on GitLab, it never resolves someone
else's thread (a reviewer's, a review bot's): that is theirs to resolve, unless the project's skill lets it settle a
review bot's threads. A thread that is its own to resolve, it resolves only once the request holds that commit: an
auto-merge never takes a request whose threads are resolved but whose fixes are not there yet. Djinn's own skill, on
its repository, settles the threads of Greptile, its paid review bot, and asks it for a new review only once they are
settled, never at each push; when the checks all pass, it lists the threads still open, and one task answers and
resolves those whose fix the request already holds. The watcher ends when the skill says it is done, the request
merged.

A request is never watched twice: when one already is, the Djinn hears which watcher babysits it.

### What babysitting needs

- **A skill of the project's own** that declares how to babysit a request. A skill used from another project does not
  count. Without one, nothing starts.
- **The project's settings** not turning babysitting off. It is on by default.
- **A task that ends done.** A task that fails starts no watcher.

The Djinn can also start a watcher by hand on a request, for a task that should be followed. See
[Skills and templates](#skills-and-templates) for how a skill declares one.

> **Example.** W5 opens a draft pull request, #12, for feat/invoice-pdf, and ends. W7 starts, babysitting it. The CI
> fails on a test: W7's report wakes the Djinn, which spawns W8 to fix it; W8's work is merged and pushed, and the
> request updates. The Djinn has asked you to review #12: you read it, take it out of draft, a teammate approves, you
> merge. W7 reports the merge and ends.

## Reviewing and merging

The request is yours from the draft on:

- **Review it on the forge**, where your team reviews: the question that asked you to review it has a button that
  opens it.
- **Mark it ready** when it is worth your team's time.
- **Merge it** when it is approved and green. Per azima, Djinn tells you when the request can be merged and its checks
  are green, *Pull request #12 for T07 is ready to merge?*, and only notes your answer: the merge is still yours.

Once merged, an azima's card shows **PR merged**, and the azima is done, as soon as no part of it runs any more (a
watcher that runs for good keeps it open); closed without being merged, it shows **PR closed**, the Djinn hears it, and
Djinn closes nothing. Djinn reads an open request on the forge again at each pass, by its number, in its own
repository only, even once its branch is gone; one shown at another project's address, recorded so before, is
replaced by its branch's own; for an azima already closed, the card follows it, and the Djinn hears nothing of it. In a
wish paused or granted, Djinn reads the requests still shown open or proposed once an hour, records them merged or
closed, and asks nothing. Once the watcher said it is merged, or main
holds every commit of its work, a small mark shows beside its code: **Merged into main**. An azima whose parts brought
no commit of their own (investigations, mockups, tasks with nothing to merge) never gets it: the Djinn hears once that
it has nothing to merge, and closes it once its work is done. A task added to the azima
afterwards clears it until that work is in main too (see Azima). Per wish, a question still proposing the
request closes by itself once main holds the branch.

The **Review** tab is another review: Djinn's own record of each task's merged work, which you mark reviewed as you
read it, before or alongside the request's review. See [Review](#review).

## Requests that come to you

A project's skill can also list the requests that need you, those assigned to you or whose review is asked of you.
Each one becomes a card in the **Inbox**, with where Djinn proposes to send it: a wish to file it in, or a new one. See
[Inbox](#inbox).

## Good to know

- **The branch must be pushed first.** A request shows what the remote holds; Djinn proposes one only once the branch
  is pushed as it is.
- **Answer Not yet only if you mean it.** Djinn does not propose that request again; ask the Djinn when the time comes.
- **Declare a babysitting skill.** Without one in the project, nothing watches the requests its tasks open.
- **Reviews keep their place.** Djinn keeps the branch up with main by merging, never by rebasing: the request's
  history, and its comments on lines, stay where they were.
- **Never force-push a request's branch.** Djinn would find the remote apart from its branch, and stop pushing it.

## Read next

- [Watcher](#watcher): what follows a request once it is open.
- [Push strategy](#push-strategy): one request per wish, or one per azima.
- [Review](#review): Djinn's own record of the merged work.
