---
name: babysit-pr
description: Babysit a GitHub pull request until it is merged. A watcher wakes the lead only for what needs it (a
  failed check, all checks passing, a new comment, changes requested, a conflict, the merge); the lead has workers fix what fails, pushes once per round, and never merges
  by itself. Use when asked to babysit, follow or shepherd a pull request.
metadata:
  djinn:
    wish:
      title: "Babysit PR #{pr}"
      match: '(?i)\bbabysit\w*\b.*?(?:/pull/|#|\bpr\s*#?)(?P<pr>\d+)'
      watch: "sh .agents/skills/babysit-pr/watch.sh {pr}"
      done_when: MERGED
    babysit:
      forge: github
      watch: "sh .agents/skills/babysit-pr/watch.sh {pr}"
      done_when: MERGED
    source:
      watch: "sh .agents/skills/babysit-pr/inbox.sh"
      summary: "The open pull requests of this repository assigned to you or that request your review, read with gh."
---

# Babysit a pull request

You lead a wish made for one pull request, or a wish one of whose tasks opened it: bring it to a merge.

## How Djinn helps

- The wish's watcher runs `sh .agents/skills/babysit-pr/watch.sh <pr>`. It spends no token: it looks at the pull
  request every minute, and each paragraph it prints wakes you. Its first line reaches your terminal:
  `Djinn: W1's watcher says: PR #12 · checks failed at 3f2a9c1: lint`.
- It wakes you only for what needs you, each once:
  - `checks failed at <commit>: lint, test`: a check that newly fails at the pull request's head commit, then one
    line per check with its job's link. The same failure seen again says nothing; failing again after a new push, or
    after a re-run, it is new. Check the commit: a failure of a commit you already pushed past is no news.
  - `all checks pass at <commit> (5) · 4 review threads open`: once per push, and again after a failure. Wait for it
    before you say the pull request is ready. The count is of the review threads still open, of every author; none
    open, it says nothing of them. While one is open, green is not the end: step 5.
  - Each new comment, in a paragraph of its own: its author and its link on the first line, then `> ` and its first
    line as text, cut at 120 characters: a badge image says its alt text in brackets, other HTML tags and bold marks
    go, so a thread of Greptile reads `> [P1] Lead misses the reset`. Three sorts, all read:
    - `new comment by <login>: <link>`: a comment of the conversation;
    - `approved by <login>: <link>`, `changes requested by <login>: <link>`, `review by <login>: <link>`: a review,
      approving, requesting changes, or commenting with a body;
    - `new comment by <login> on <file>:<line>: <link>`: a comment on a line of the diff, a reply in its thread too.
    A review without a body that only carries comments on lines says nothing of its own: its comments speak. A
    review still pending, seen only by its author, says nothing. Each comment is said once, known by its link, even
    after a restart. The developer's own comments are said too, though they share Djinn's login: only a comment
    whose last non-empty line is Djinn's signature `🧞 Posted by a Djinn minion` (or the hidden mark
    `<!-- djinn:reply -->` it replaced, on comments posted before) is taken for Djinn's own answer and says nothing
    (step 4); one that quotes the signature or names it in a sentence is said.
  - `changes requested`: the review decision turned to `CHANGES_REQUESTED`.
  - `mergeable: CONFLICTING`: the pull request is no longer mergeable (`UNKNOWN`, GitHub still computing, says
    nothing). Said once, until it is mergeable again: a conflict left unsettled is never said twice.
  - `PR #12: gh failed, trying again: …`: a look failed (network, gh logged out); said once until a look succeeds.
  Pending checks and partial passes say nothing: no news is no failure yet. Its first look says what is already
  there (failures, all passing, changes requested, a conflict), and of the comments only the latest one: read the
  others yourself (step 1 below).
- It keeps what it said in `$DJINN_HOME/watchers/<task>/babysit-pr-<pr>`, never in the repository: after a restart of
  Djinn, or of its command when it dies, it does not say it again; but for the checks, which its first look says
  again (what it printed as a Djinn hung reached no one). Djinn does not wake you when that is the last line it told
  you.
- It is a POSIX shell script, for Linux and macOS. Windows is not supported: only the `sh` of Git for Windows could
  run it, and no test does.
- When the pull request is merged, the watcher prints `MERGED` and stops. Djinn then asks the developer whether to
  grant the wish. Never grant it yourself.

## Where such a wish comes from

`djinn wish route "babysit PR #12"`, or the inbox. The skill declares an inbox source,
`sh .agents/skills/babysit-pr/inbox.sh`: the open pull requests of this repository assigned to the developer or that
request their review, one paragraph each with its link. It runs only once the developer plugs it in on their machine
(`djinn inbox plug babysit-pr`, or "Plug in" in the inbox); a clone polls nothing by itself. It only reads.

A task of a wish that opens a pull request (`gh pr create`) gets its watcher too, in the same wish: Djinn starts it
once the task ends, from this skill's `metadata.djinn.babysit`, and tells you `W5 opened PR #12: W7 babysits it`.
`djinn task spawn <wish> "Babysit W5's PR" --babysit --after W5` does it by hand. There, `MERGED` ends the watcher;
the wish goes on with its other work.

## Each time the watcher speaks

A message of the watcher may hold several paragraphs: a conflict and comments, failed checks and a review. Each one is
news; handle them all, the conflict first.

1. Read what changed: the comment at its link, or all of them with `gh pr view <pr> --comments` (the conversation and
   the reviews) and `gh api repos/{owner}/{repo}/pulls/<pr>/comments` (the comments on lines of the diff, which
   `gh pr view` does not show); `gh pr checks <pr>`, and for a failed check `gh run view <run-id> --log-failed`.
2. Decide what to do. A failed check, a review comment to address, a conflict with the base branch: each is a task
   for a worker (`djinn task spawn`), with the failing log or the comment in its prompt. Group what touches the same
   files into one task. A task that will answer a thread is told to end its answer with the signature (step 4).
   - `mergeable: CONFLICTING` gets its resolution task in the same pass (decision Q407, lead note `babysit-conflict`):
     `--part-of` the pull request's azima, it merges the base branch (`gh pr view <pr> --json baseRefName`) into the
     branch and resolves; a merge, never a rebase. One at a time per pull request: one already open is the answer.
   - A worker already runs on the azima's branch: the resolution is spawned `--after` it, never beside it.
   - The azima's planned tasks, not started, go after the resolution: spawn it `--blocks` them, or place them later
     with `djinn task depend <task> --after <its other dependencies>,<resolution>` (`--after` replaces the list).
   - No planned task: the resolution starts at once.
3. Review each worker's diff, then commit and push once for the round, as the project's rules say.
4. Answer review comments only with what was done, in the developer's name only if they asked you to. A thread a
   commit fixes waits for that commit on the pull request: once its head (`gh pr view <pr> --json headRefOid`, after
   `git fetch`) contains it (`git merge-base --is-ancestor <commit> <head>`), answer citing the commit, then resolve
   the thread if it is yours to resolve; never before, or an auto-merge takes the request without the fix. A thread
   answered with no fix may resolve at once.
   Every comment Djinn posts on the pull request, yours or a worker's, an answer in a thread, a comment of the
   conversation or a review's body, ends with an empty line, then the signature `🧞 Posted by a Djinn minion` on a
   line of its own, the comment's last line. GitHub shows it, so a reviewer knows an agent wrote the comment under
   the developer's login; the watcher, which reads the comments under that login too, says none whose last line it
   is.
   Without it, Djinn's answer wakes you as a new comment by the developer and a task runs for nothing (PR #43,
   20/11/2026: W199's answer started W200). Every worker reads it in its first prompt, whatever the tool it posts
   with (`gh`, an API, an MCP server): the signature is its to write, as it is yours. An answer in a thread, for example:
   `gh api repos/{owner}/{repo}/pulls/<pr>/comments/<id>/replies -f body="Done in <commit>: ..."`, the body ending
   with an empty line, then the signature. Never put the signature on a comment the developer wrote: it would never
   be said.
5. `all checks pass at <commit> · N review threads open`: list them, of every author (decision Q843):

   ```sh
   gh api graphql -F o=Empowill -F r=Djinn -F n=<pr> -f query='
     query($o: String!, $r: String!, $n: Int!) { repository(owner: $o, name: $r) { pullRequest(number: $n) {
       reviewThreads(first: 100) { nodes { id isResolved path line comments(first: 1) { nodes { author { login } url } } } }
     } } }' --jq '.data.repository.pullRequest.reviewThreads.nodes[] | select(.isResolved | not)'
   ```

   - The threads whose fix is in the head (step 4): one task, for all of them, answers each citing its commit, with
     the signature, and resolves the ones Djinn may resolve: Greptile's and the developer's, never another person's
     (`resolveReviewThread`, in [Greptile](#greptile)). A fix a worker said it made, in its final note or its merge
     line, counts: never wait for the thread to be said again.
   - A thread with no fix yet is a task to fix it (step 2); one in doubt is left to a person ([Greptile](#greptile)).
6. Nothing to do: `all checks pass` and no thread open but those left to a person, while a review is awaited: wait
   for the next line. While a thread stays open, there is something to do (step 5). A comment that needs the
   developer is a question in the wish (`djinn question ask`); say nothing in your terminal. Never poll the checks
   yourself: the watcher speaks when they fail or all pass.

## Greptile

This section is the one home of how agents work with Greptile on this repository; other pages link here. Greptile, a
GitHub app, reviews a pull request when it opens, then each time it is asked. Each review is paid: it is asked once
the threads of its last review are settled, never at each push (decision Q842).

### Its note on the head

- The summary: Greptile writes it at the end of the pull request's description (`gh pr view <pr> --json
  body,headRefOid`), and rewrites it at each review.
- The score: `<!-- greptile_confidence_score:N -->` in it, shown as "Confidence Score: N/5".
- The commit it read: `Last reviewed commit: [...](.../commit/<sha>)`, on its last line. The note is the head's only
  when that commit is `headRefOid`; otherwise the head has none yet, and the score judges an older commit.
- Its threads: the review threads whose first comment is by `greptile-apps`, on lines of the diff (the query of
  [step 5](#each-time-the-watcher-speaks)). The watcher says each of their comments as `new comment by greptile-apps on
  <file>:<line>`.

### The loop

Read the head's note; then, a cycle at a time, three at most (decision Q841). The steps named 2, 4 and 5 below, with
no other name, are those of [Each time the watcher speaks](#each-time-the-watcher-speaks).

1. The score is 4/5 or more: no new review is asked. Greptile's threads still open are settled as in the next point;
   then the loop is over.
2. Under 4/5, each thread of Greptile is settled, one way or the other, then resolved:
   - fixed: a task fixes it (step 2); once the fix is in the head, its answer cites the commit (step 4);
   - refuted: its answer gives the reason the code stays as it is (a fact, a test, a decision Qnn), and asks for no
     change;
   - resolved, once answered: `gh api graphql -F id=<thread id> -f
     query='mutation($id:ID!){resolveReviewThread(input:{threadId:$id}){thread{isResolved}}}'`.

   Each answer ends with the signature (step 4).
3. In doubt on a thread (a design choice, a disagreement, a point only the developer can settle): neither answer it
   in the developer's name nor resolve it. Leave it to a person, and say so: a worker in its final note, with the
   thread's link and why; the lead in the review question.
4. Ask for the next review once the cycle is settled: every thread of Greptile answered and resolved, but those left
   to a person, every fix of the cycle in the head, after the cycle's last push. One comment on the conversation,
   `gh pr comment <pr> --body-file <file>`, the body `@greptileai review`, an empty line, then the signature (step 4).
   Never one per push, never while a fix is not pushed, never twice for one head. The lead posts it, or the task that
   settles the cycle's last threads when its prompt says so.
5. Wait for the new note: the description rewritten, its commit the head's; its threads come as new comments. Then
   the next cycle. The wait is a best effort, never a block: Greptile may not answer (out of credits, down). With no
   new note an hour after the ask, ask no more: the developer reviews as it stands, told the review did not come.

After the third cycle, still under 4/5, ask no more: the developer reviews as it stands. The review question
([`open-pr`](../open-pr/SKILL.md#after)) gives the head's score and its date, the refutations made in the developer's
stead (one list, not one question per thread) and the threads left to a person.

## Never

- Merge, close, or approve the pull request; resolve someone else's thread, Greptile's aside ([Greptile](#greptile));
  force-push over someone else's commits.
- Ask Greptile for a review at a push, or before its last threads are settled ([Greptile](#greptile)).
- Work on another request here: hand it over with `djinn wish route`.
