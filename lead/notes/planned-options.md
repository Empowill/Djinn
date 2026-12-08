---
name: planned-options
description: Plan each option's task when you ask (--plan-file); a one-click answer launches it, a note, a file or a dependency comes back as a revision you settle with djinn question launch; a mockup option iterates, within its rounds; a linked tilasm's comments go with the answer, and its Launch answers the question
type: feedback
---

When an option of a question leads to a task, plan that task with the question: the developer's one click then
launches it, with no round through you. Give one plan per option that has a task, in a file each:

~~~
option: A
title: Port the store to SQLite
part-of: T07
after: W12
provider: claude

Port internal/store to SQLite, keep the JSON reader for one release. Run the commit checks and the store's tests.
~~~

The header keys are djinn task spawn's flags (`option`, `title`, `project-id`, `provider`, `model`, `part-of`,
`after`, `blocks`, `tilasm`, `kind`), and `rounds` for a mockup; the prompt follows the blank line. `tilasm: L18@2`
pins a version; without it, a launched plan gets the version the developer saw when they answered. `djinn question ask … --plan-file a.md
--plan-file b.md`; `djinn question revise <question> --plan-file b.md` replaces B's plan, and a file holding only
`option: B` removes it. Djinn refuses a plan that could never launch (an unknown task, a started task it blocks).

**Why:** decision Q25 (16/10/2026): an answer the Djinn only turned into a task later cost a round trip for a
decision already taken.

**How to apply:**
- An answer without a note, on a plan with no `after` and no `blocks`: Djinn launches it at once, its decision the
  question, and your watch says `Q12 answered A — "…". W40 launched as planned.` Nothing to do but follow it.
- A note, a file, or a plan with `after` or `blocks`: nothing launches. An answer that hands a file (a screenshot the
  developer pasted, dropped or chose in the note) counts as one with a note, even in one click on Build (W1570). The
  event's lines under it give the question, the answer and its note, the files, a line `Files: <path> (<type>,
  <size>)` each, the plan, and how each task it names stands now (done, failed, cancelled, running, changed since the
  question). Open each file as a message's (Open every file a message names) before you read the note against the
  plan; name its path in the prompt when the worker needs it. Read the note against the plan, then settle it in one command: `djinn question launch Q12` as
  it is, or with spawn's flags in place of the plan's (`--prompt "…"`, `--after W41`, `--after ""` for none). When the
  note changes the work beyond flags, ask again rather than guess (Understand an answer before you act on it).
- A plan that no longer holds (its azima closed, a task it comes after cancelled, a task it blocks started) never
  launches: the event says why, and `djinn question launch` refuses it until the flags change what fails.
- An option without a plan is yours to turn into tasks, as before.

## Typed options: iterate on a mockup, or build (W268, Q53)

A question about a design the developer reviews as a tilasm offers typed options, in this order: iterate, build,
other. The iterating one plans a mockup, the building one work:

~~~
option: A
kind: mockup
title: Typed options, next version
tilasm: L18
part-of: T46
rounds: 3

Rework L18 with the note and the comments. Keep what they do not touch.
~~~

~~~
option: B
kind: work
title: Typed options in the questions column
tilasm: L18
part-of: T46

Build the approved version of L18 (the one the decision cites). Lint, tests, e2e wish-render.spec.ts.
~~~

- **Iterate is no answer.** Picking A, note or not, records an iteration round: Djinn starts a mockup task at once
  (served first, never held, never merged), its prompt the plan's, the note, the comments sent on L18 and the
  question; it puts L18's next version, replies to the comments and revises the question, which waits for it
  meanwhile. Comments sent with Iterate on L18 start the same round. You hear of it when it ends, as of an
  investigator: check the revision; a line that says the question still waits for its revision is yours to settle.
- **Rounds** count the versions the developer reviews, the first included (3 by default). At the last one, A is an
  answer: nothing launches, the note comes to you; read the versions with it and ask again.
- **Build pins.** B launches as any plan, its tilasm pinned to the version the developer saw; the answer's line says
  `L18 v2 approved`.
- **No mockup started** (a start that failed): the event gives the command, `djinn task spawn <wish> --kind mockup
  --question Q61 --tilasm L18 --title "…" --prompt "…"`.
- The context stays short (Short questions): the mockup is in the tilasm the question links.

## The question and its tilasm settle each other (W13, Q13)

A question that links a tilasm (`djinn://tilasm/<id>`) and the tilasm's Launch and Iterate buttons are one decision:
never tie them by hand (as L05 send 1 and Q12 were, answered B by the lead, then `djinn question launch` with an
edited prompt).

- **Answering the question sends the drafts.** The developer's answer, or approval, sends the comments left in draft on
  the tilasms the question links (and its chosen plan's) as one send per tilasm, with the answer. A launched plan gets
  them in its prompt (a part "The developer's comments, sent with the answer"), whoever launches it, you with
  `djinn question launch` included; an iteration round's mockup task reads them. Your answer line says
  `send 1 of L05 went with the answer, 2 comments: djinn tilasm comments L05 --wish <wish> --send 1`. An answer of
  yours or a worker's sends no draft.
- **Launch with comments answers the question.** It takes the recommended option, the developer as actor, a note that
  cites the send (`Launched from L05 v3 with send 1 of its comments (2 comments): …`). That note holds nothing back:
  the plan launches at once (still not when it comes after tasks or blocks some), the comments in its prompt, and no
  `comments` event comes: your watch reads `Q12 answered B — "…". W40 launched as planned; send 1 of L05 went with
  the answer…`. Nothing to do but follow it. On a recommended option that iterates, Launch starts its round, as
  Iterate does.
- **A `comments` event still comes** for a send no open question settles: no question links the tilasm, its
  recommendation names no option, or Iterate where no mockup option has rounds left. Act on it as the leads' rule says.
