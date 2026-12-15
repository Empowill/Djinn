# Question and move

A question is how the Djinn, or a worker, asks you for what only you can give: a decision, an answer, or a move. The
Djinn asks rather than guesses, and it talks to you only this way: a report, a doubt, a "done as you asked" all come as
a question in the wish they concern.

Each question comes with what is at stake, the options, and the one the Djinn recommends and why. Once you answer it,
it is a [decision](#decision): kept with who took it, and the tasks it led to.

## Why everything is a question

You do not read the Djinn's terminal, nor the workers', and you should not have to. A question is the one place where
the work meets you: it names its wish, it says how much it holds up, it carries the Djinn's advice, and your answer is
kept. Nothing waits on a line you never saw.

Two things follow:

- **An answered question is resolved.** The Djinn does not bring it back; it asks a new one only on a real doubt.
- **A question goes as soon as it is moot.** When a task, or Djinn, does what a question asked, the Djinn withdraws it.

## Reading a question

A question is a card, [coded](#wish) Q01, Q02 and on in its wish, its title opened by an emoji for its subject. From top to
bottom:

1. **The question**, in a sentence or two.
2. **What is at stake**: for a move, first the exact commands to run, in order; then a line on why, a few facts, what
   each option changes and costs. It fits on one screen; the details of a hard choice are in a [tilasm](#tilasm) it
   links, which opens over the page.
3. **Report:** with a report's title, when the question names one of the wish's reports: a click opens it in place.
4. **The recommendation**: the option the Djinn recommends, and why. Read it first; it is often enough.
5. **The options**, A to D, four at most, the recommended one marked **Recommended**. A question may have none: then it
   asks for a yes, or for your answer in words. A move asked without options shows two, **Done** and **Not yet**; a
   task planned for it starts on Done. An option with a plan says on one line under it what it starts once
   picked, in its worker's colour: **Builds:**, **Iterates:** (with its round, as **round 1/3**) or **Investigates:**,
   the task's title, and the azima it belongs to. An option without that line leaves the tasks to the Djinn.
6. **The note** and the gestures to answer.

A card outside the questions column, among those being investigated for instance, folds a long context under **Read
more**.

## How much it holds up

Djinn computes how much each question holds up, from what the Djinn marked and from what waits on it:

| Level | When | What the card shows |
| --- | --- | --- |
| Blocking | Without the answer, Djinn cannot start some work: a worker waits on it (one it asked you before it stopped, or whether it may edit), or the question holds work not started yet. Djinn sees it wait. | **Blocks W12**, in red |
| Your move | A move only you can make, needed before a step the Djinn names. | Its words, "before the merge", in gold |
| To decide | An answer needed before something, in the Djinn's words. | Its words, in gold |
| Can wait | Everything else: useful, not urgent. A move with no step named can wait too. | **Can wait**, in grey |

The Djinn sets these marks, and its rules ask it to mark each question right: never inflated to be seen, never a real
blocker left unmarked. When a question's urgency changes, it revises it.

### Work a question holds

When the Djinn needs a precision before it can start some work, it says so as it asks: the question **holds** that
work, a planned task or an [azima](#azima) that has not started (W12, T16), or the task it plans after the question.
The work waits for your answer, as for a [dependency](#dependencies), an azima's parts with it, and the question is
blocking meanwhile: **Blocks W12, T16**. Your answer releases it, and each worker starts with your decision and note
after its own prompt. A withdrawal releases it too, its worker told the question was withdrawn and why, from the note.

### What waits for you

**What waits for you**, the bar at the top of each wish and of the flying carpet, says how many things wait, and lists
only what keeps a wish from moving forward, the most blocking first:

1. the Djinn's own agent asking for an approval in its terminal, which holds every wish up (see
   [The Djinn](#the-djinn));
2. a lit [ifrit](#ifrit);
3. the questions that are blocking, your move, or to decide, in that order;
4. the answers that wait for the Djinn to start;
5. the workers waiting for your answer before they may edit;
6. the wishes ready to grant.

A click takes you to the line's card. A question that can wait is not in the bar: it is in the questions column alone.

## A worker's question

A worker may ask you too, about its own task: the card shows it with that task.

- **A blocking question** is one the worker stopped on: it committed what it could and ended its turn, and its task
  waits for your answer without taking a slot. The card says **Blocks W12**. Your answer, or the Djinn's when a
  decision of the wish already settles it, puts the task back in line: it starts again once a slot is free, its worker
  told "Decision Q51" and your choice and note, in its own conversation. See
  [A worker in doubt](#task-and-worker-a-worker-in-doubt).
- **A question that does not block** asks about a choice the worker made and went on with. Answered while it works,
  your decision reaches it between two of its steps; answered after, the Djinn reads it and continues the task if it
  changes something.

A worker asks one blocking question at a time, two per task, and three that do not block.

## The questions column

The questions column holds every open question waiting for you, those that can wait included, as they were asked:
the oldest first, each card with its own level. On the flying carpet it groups them by wish, each under its wish's
title; in a wish, it holds that wish's own. A question woken from its sleep comes first; those asleep are out of it,
counted in a grey line below. Below it come **Your move**, the workers that wait for you and the wish ready to grant,
then the questions **Being investigated**.

### The focused question

One question of the column is open at a time, the first at the start; the one you work on carries a gold ring. When it
leaves, answered, withdrawn or moved, the one below opens, else the one above.

| Keys | What they do |
| --- | --- |
| Left, Right | The previous or the next question, across wishes; it opens, its title at the top of the page, the focus on its option selected |
| Home, End | The first or the last question |
| Up, Down | The option above or below, which takes the focus; nothing past the first or the last, never another question |
| A to D, or 1 to 4 | Pick an option (not while typing in the note) |
| E, or Enter on the question | Put the caret in the note |
| Enter in the note | Answer with the option selected |
| Shift+Enter | A new line in the note |
| Ctrl+Enter (Cmd+Enter on macOS) | Answer, from anywhere on the card |
| Ctrl+Shift+Enter (Cmd+Shift+Enter on macOS) | Enlighten me, from anywhere on the card |
| Ctrl+Shift+Backspace (Cmd+Shift+Delete on macOS) | Withdraw the question, once you confirm |
| Space, Page Down | Scroll a long question |
| Escape | One step back: from the note to the option selected, then the pick undone, then out of the column |

Arriving on a question, by the arrows, a click or the wish bar, the focus goes to its option selected: the recommended
one until you pick another. With nothing focused, the first arrow, anywhere but in a field, focuses the open question.
Enter or Space on another option only picks it; on the option selected, Enter writes the note and Space scrolls. An
input method still composing answers nothing. The keys stay on the card: they never take a key from the terminal or
another field. On a card outside the column, the arrows pick the options.

## Answering

Under the options, one field takes your note, **Note with the answer** (or **What to change on the next version** when
a mockup option is selected), which grows as you write up to 8,000 characters, with the gestures to answer. Files join
the note as they join **Write to the Djinn** (see [Files joined to Write to the Djinn](#the-window)): paste a
screenshot into it, drop files on it, or choose them with the paper clip beside it. Each becomes a chip above the note,
up to 10 files of 20 MB each, and goes with your answer: Djinn keeps it in the wish, and the Djinn reads its path,
Files: with its type and size, under the line of your answer. A file counts as a note: the answer goes to the Djinn,
even on a planned build.

- **The answer button** names the worker that starts, in its colour, for the option selected: **Build**,
  **Iterate · round 1/3**, **Investigate** or **To the lead** (and **Send to the lead** when a note on a planned build
  or investigation sends the answer to the Djinn first). The recommended option is selected from the start, so one
  click takes the Djinn's advice; pick another option and the button takes its verb and colour. With options and none
  recommended, pick one first. A question with no options takes your words as the answer.
- **Enlighten me** asks for more before you decide. See [Enlighten me](#enlighten). When a mockup option is selected,
  **Cancel · nothing starts** replaces it and **Withdraw question…**, leaving only **Iterate** beside it.
- **Withdraw question…** closes a question that no longer matters, without an answer, once you confirm, with a note on
  why if you like. It shows as **Withdrawn**, and is no decision.

Your answer shows at once: the question leaves the column as you answer, without waiting for Djinn, and the next one
opens, so you can go on. Should Djinn refuse the answer, the question comes back in its place, as it was, with the
option you picked and the note you wrote, and a short message says why.

### Where your answer goes

Your answer goes to the Djinn, which turns it into tasks itself, placing them in the plan. Three answers act without
it:

- **A planned option.** On an option that says **Builds:** or **Investigates:**, picking it without a note launches
  that task at once, if it waits on no other task and holds none back. A note or a file, or such a link, goes to the Djinn first
  (**Send to the lead**), which launches the task as planned or adjusted to it. The decision then links the task it
  launched, on its own line: **Launched as planned**. It is given the tilasms of its plan at the version you saw when
  you answered, and the comments you left in draft on the tilasms the question links: your answer sends them with
  it. **Launch** on such a tilasm, with comments, is that answer too: the recommended option, a note that cites the
  send, the task launched with them.
- **An option that iterates on a mockup.** When its plan is a [mockup](#mockup) (**Iterates:**), picking it is no
  answer: the question stays open, one version further, and a mockup task puts the tilasm's next version with your
  note, then brings the question back. At the plan's last version, the answer goes to the Djinn instead (**To the
  lead**).
- **A worker's request to edit.** Your yes lets the waiting worker go on.
- **Djinn's own moves**, below.

If the Djinn is not running, the answer is kept and says **Waiting for the Djinn**: it gets it once it starts.

> **Example.** Q07 asks: "The export takes 40 s on large invoices. Render in the background?" The recommendation is A,
> "Yes, with a notice when the PDF is ready". You agree, type "keep it under 2 s for small ones" in the note, and rub
> the lamp. The Djinn spawns the tasks, and the decision log shows Q07 with your note and the tasks it led to.

## Asleep until

**Sleep**, the moon in the top right corner of the open card, beside Move, puts a question away until something
happens: it waits for what you pick, all of it, and wakes on its own once all of it holds. There is no Later any more:
to put a question off for a while, sleep it for a while.

The moon opens a dialog made for the common case, three clicks: the moon, **Tomorrow 9:00**, **Sleep**.

- **A time in one click.** In 1 h, Tonight (18:00, gone after 17:00), Tomorrow 9:00, Monday 9:00 and In 3 days, each
  with the exact time written under it. The weekend is not skipped: Tomorrow on a Friday is Saturday. **Pick…** unfolds
  seven days and four hours to choose from. A question sleeps until one time at most: two times that must both come
  are the later one.
- **One search for the rest.** It has the focus: the tasks of the wish, its azimas and the requests to merge, in their
  groups, the question's own task first. A task gives "is over", a request "is merged". It also reads what you type as
  the command line does: a delay (3d, 1d12h), a day (2026-12-10), a day and an hour (2026-12-10 14:30), an hour alone
  (14:30, the next one to come), or the address of a pull or merge request, even one no watcher babysits. Anything else
  goes as you typed it, and Djinn says what it does not understand.
- **Tokens and a line.** What you pick shows as tokens you can take off, and a line says in plain words when the
  question wakes. Up and Down move in the search, Enter picks, Ctrl+Enter puts the question to sleep.

| You can wait for | It holds when |
| --- | --- |
| Tasks and azimas of the wish | Each is over: done, stopped or cancelled; an azima, closed |
| Pull or merge requests | Each is merged, as the watcher that babysits it says, or as its forge says for an address |
| A time | The time has come |

Asleep, the question leaves the column, the bar and the notifications. Below the column, a grey line counts the
questions asleep; a click lists them, each with what it waits for and a **Wake** button that brings it back now.

Djinn checks the conditions each time its scheduler looks at the plan. When they hold, the question wakes: the Djinn
is told first, checks that its facts still hold (a cost, the state of tasks and requests) and revises it if they
changed. It then comes first in its wish's list, its grey line saying when it woke, and a notification tells you.

When what it waits for can never come, the question does not wake by itself: the Djinn is told first, and why. It
waited for the request a task would open, and that task was cancelled, or it was an azima whose pull request was closed
without being merged. The question stays asleep while the Djinn decides: it withdraws it if it no longer matters, or brings it back to you.

When Djinn will never know whether it came, the question wakes, and the Djinn is told why: the task ended 5 minutes
ago without a request Djinn knows of. Put to sleep on either such request, a question is refused at once.

The Djinn uses it too: a question to bring back once the requests are merged, or after a date, sleeps until then
rather than waiting in its memory.

## Moving a question

**Move to another wish**, in the card's corner, moves a question that belongs elsewhere. Choose the wish; **Tasks
following this decision follow it** brings along the tasks that will follow its decision. The question takes the next
code in its new wish.

## Moves

A move is a question about something only you can do, through the window or outside Djinn: push a tag, open or merge a
pull request, start a release, check on a Mac or a Windows machine Djinn does not have, grant a right, install and
restart. Its context starts with the exact commands to run, in order, each with what it prints and what to expect. When
it names a page, a pull request or a CI run, the card and its line in the bar carry a button to it, **Open PR #12** for
instance.

Some moves are Djinn's own, asked when Djinn itself needs your go. A yes, their first option, then acts on its own:

| Move | What your yes does |
| --- | --- |
| Install and restart a build | Installs that build; the update banner then offers to restart |
| Push a tag | Pushes the tag |
| Open a pull request | Opens it as a draft, following the project's own way of opening one when it has a skill for it |
| Check an azima on a machine | Marks the [azima](#azima) done, once you answer **Verified** |

Any other move, asked by the Djinn or a worker, is noted: you make it, and the Djinn reads your answer.

> **Never asked of you:** a check, a measure, a log to read, the result of a CI run. An agent runs them and reports.
> A move is only for what a person must do.

## Questions outside the wish

- **Notifications.** In the window, a question asked in an active wish also shows as a system notification: a click
  shows the wish, and a button answers it, one per option letter, or **Yes**. None shows for the wish the window shows
  while it is in front.
- **The global shortcut**, set in Connections & preferences, brings Djinn forward from anywhere on the wish with the
  newest open question, else on the flying carpet: Ctrl+Alt+Space by default, Ctrl+Cmd+J on macOS. Empty turns it off.

## Common mistakes

- **Reading the options before the recommendation.** The recommendation is the Djinn's answer with its reasons; most
  of the time, rubbing the lamp is the whole of it.
- **Answering without a note when you have a condition.** A word with your choice ("only for invoices over 10 pages")
  shapes the tasks the answer leads to.
- **Treating a grey card as urgent.** A blocking question holds a worker, or work that cannot start; one that can wait
  can wait for tomorrow. The bar shows you only what holds a wish up.
- **Putting to sleep what you could answer now.** A question asleep holds nothing up while it sleeps; one a worker
  waits on should be answered, not put away.
- **Guessing rather than asking for light.** Enlighten me costs an investigator's time and a little of your agent's
  budget, not yours, and the question comes back better.

## Read next

- [Decision](#decision): what an answered question becomes.
- [Enlighten me](#enlighten): how an investigation runs.
- [The Djinn](#the-djinn): who asks, and how it turns your answers into work.
