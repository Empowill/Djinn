# The Djinn

The app is Djinn; its lead is the Djinn. It is one agent session, on Claude Code, Codex or Antigravity, that leads
every active wish at once: it reads where each wish stands, splits the work into [azimas](#azima) and
[tasks](#task-and-worker), sends the workers, turns your answers into work, and asks you what only you can give. The
workers are its hands; the Djinn is the one voice you talk with.

## Why one voice

With an agent per wish, you would follow three conversations, each with its own memory of what you said, and repeat
yourself in each. One lead for every wish sees them all together: it knows that a task of one waits on a decision of
another, that two wishes touch the same files, that you already answered the same question elsewhere.

The Djinn also keeps no memory of its own that matters. Djinn computes where every wish stands, its plan, its
questions, its decisions, and hands it to the Djinn at the start of each session. A new session, or the Djinn on
another agent, picks up exactly where the last one left.

## What the Djinn reads first

Every new session of the Djinn starts from its brief, which Djinn writes from its own records, no model involved:

- **Every active wish**: its title and description, its projects, where its work lands, its azimas, what runs and
  what waits, its open questions with how much each holds up, and what is being investigated.
- **The paused and granted wishes**, a line each.
- **Djinn's rules for leading**: how to ask, how to plan, what it may do alone.
- **The index of the [lead notes](#lead-notes)**: a line per lesson learnt, which it opens when it acts in that area.
- **The projects' own rules**: the instructions each project holds, which it reads before it works there.

When it turns to one wish, the Djinn reads that wish's own brief: its finished work, its latest decisions, what you
marked read, its latest blocks and its tilasms, and the open tasks that touch the same files
([overlaps](#dependencies-overlaps-what-runs-on-the-same-files)): before it sends a worker, new work on those files
joins the task that has them or comes after it, and every spawn warns it when the new task may collide with an open one
from its branch changes, write scopes, or the paths, packages and specs named in both prompts.

## Talking with the Djinn

The Djinn talks to you only in the window: by [questions](#question-and-move) when a choice or a move is yours, and in the
bubble held to **Write to the Djinn**, in one sentence that fades after 2 minutes, when it acknowledges your words or
tells a decision it took alone. No terminal needs
to run it: Djinn drives it by default, one batch of events at a time.

You have three ways to reach it:

- **Answer its questions.** This is the usual way: an answer goes to the Djinn, which turns it into tasks.
- **Write to the Djinn**, the pill at the bottom of a wish, or of the flying carpet. Ctrl+I (Cmd+I on macOS) opens it,
  Enter sends, Shift+Enter breaks the line, Escape folds it and keeps your draft. From a wish, your words reach the
  Djinn with the wish named, whole, in the next batch, and the Djinn's eye answers in the bubble held to the pill.
- **Talk to the Djinn**, at the top of a wish or of the flying carpet, is there only when the Djinn runs in its
  terminal: it opens that terminal in the window, focused on that wish. Driven by Djinn, the Djinn has no terminal to
  open: at the top, its running batch and journal show, and a batch that failed twice is retried from its line in the
  **Lead** journal.

## Djinn drives the lead

By default, Djinn drives the lead itself (decisions Q31, Q51), and no terminal runs it:

- **A batch, a fresh session.** When events wait for the lead (a task ended or failed, a merge, your answer, a move,
  a restart), Djinn lets them settle two seconds, then starts a new headless Claude Code or Codex session for that
  batch. It acts with Djinn's commands, ends its turn, and Djinn lets it go. One batch runs at a time; what comes
  meanwhile goes to the next one.
- **Everything in its prompt.** The short rules of the lead, shared with the brief and versioned, in its system prompt;
  then the events whole, the brief of each wish they are about, the active wishes, and the lead's journal, capped at
  1,200 tokens (at four characters a token, keeping the newest batches in chronological order). No session remembers
  anything: each batch ends with one line for the next batches (capped at 200 characters), and the next one reads what
  the last ones did.
- **The running batch, the lead's journal, and its transcripts.** Each batch is kept: who led it (agent, model,
  session), the events it took, the commands it ran (with any command whose tool call failed or was refused marked as
  failed), the one-line note that ended its turn, and what it cost. In [the window](#the-window),
  [the Djinn's eye](#the-window-the-djinn-s-eye) follows the batch by its colour and its gaze (emerald while listening,
  blue with a wandering gaze while thinking, two blinks and a flare of its golden flame when done, red under a lowered
  lid when it fails), and the **Lead** journal in [What runs](#the-window-the-workers-glance) writes one line per
  command as the batch goes, then its duration and cost when done, or the cause when it fails. At the top of a wish or
  of the flying carpet, the running batch shows since when it runs, how many events it took and its cost so far; the
  count beside it opens the journal of past batches. A wish's **History** tab shows the batches that touched that wish, and the command
  line prints the journal for every wish or for one. To read what a batch's session saw and did beyond the journal's
  summary, the command line (permitted to workers too, in read-only mode) lists the batches' sessions with their local
  time, state, cost, session, count of failed tool calls and transcript path, and shows any batch or session (by
  identifier or prefix) as a readable conversation from its Claude Code transcript (in the account's configuration
  folder when the batch ran on an account; Codex and Antigravity say not supported): every tool call, its truncated result with errors
  marked, and the assistant's text, plus on request the command to fork a copy of that session in the lead's folder in
  plan mode without touching the batch.
- **Write to the Djinn** sends your words to the next batch, whole. Nothing reaches a terminal: the Djinn answers in the
  bubble held to the pill, or asks a question when a choice is yours.
- **A failed batch** gets one new session, shown at the top while it retries. Failed again,
  it stays there and its events wait: the next event, or **Retry** at the end of its red line in the **Lead** journal,
  starts a session for them.
- **Where it runs.** The Djinn runs on a seat you choose in the [Summoning Circle](#the-window-the-summoning-circle),
  the one place for it (the top of the window has no selector): an agent (Claude Code, Codex or Antigravity) and a
  model on the Djinn's row, an account with **The Djinn's account**, above the accounts list. **Follows the order**
  lets each batch start on the sign-in of its agent the mode picks (dynamic or manual order), as a new task does, its
  agent and model kept; a sign-in of its agent pins the Djinn there, whatever the order, until you choose Follows the
  order again, which takes the pin off. A crown marks the sign-in where it runs. The command line does the same: djinn lead pin work pins
  it, djinn lead pin with no name pins it on its agent's own sign-in, djinn lead pin --unpin takes the pin off, and
  djinn lead move moves it (to an account, it pins it there). The next batch starts there with the lead's journal.
- **A limit moves the Djinn along the order.** When the Djinn hits its subscription's limit, that account stays
  limited for every worker too, and the batch goes on at once on the next free sign-in of its agent in the order. With
  none left, or pinned, the limit shows first in the attention bar, with a button for each agent or account signed in
  on this machine. One click sends the waiting events there. Without a click, they wait for the first limit of its
  agent to reset.
- **Several subscriptions on one machine.** An account is a folder of the agent's own, beside its default one, where
  it keeps its login: Claude Code's configuration folder, Codex's home. The agents' setup, in the Summoning Circle or
  the settings, lists each agent, then the accounts screen: every sign-in in the order of priority. Its last line
  adds one: the agent, a name such as
  work, a label such as Work, as djinn lead add-account takes them. Sign in there once with the agent's own command,
  from the account's line, in the panel's terminal; Djinn keeps no token and shows none, only the folder. Antigravity
  has no such folder. The cross on an account's line forgets it and leaves its folder as it is, as djinn lead
  remove-account does; djinn lead accounts lists them. Step by step, with the format of the name and the common
  errors: [Configure several Claude accounts](#several-claude-accounts).
- **The accounts have an order.** One list ranks the sign-ins of every agent, its own and its accounts, from the
  highest priority to the lowest. Until you change it, each agent's own sign-in comes first, then its accounts in the
  order you added them; an account added later goes to the bottom. The order never changes a task's agent: a Claude
  task reads the Claude rows only. In the accounts screen, each line carries its rank and a grip: drag it up or down,
  or focus the grip and press Alt+Up or Alt+Down; the screen says the new rank, and Djinn writes the whole order at
  once. Nothing stops: the order counts at each next start of a worker and each next batch of the Djinn. From the
  command line, djinn lead order takes the whole order, a --sign-in each (claude for an agent's own sign-in,
  claude/work for its account work); djinn lead accounts prints it. Above the list, **The Djinn's account** says
  whether the Djinn follows the order or is pinned on one sign-in; choosing Follows the order takes the pin off. A
  crown marks the sign-in where the Djinn runs, or ran last.
- **Every worker runs on one of them.** Each new task of an agent starts on the first sign-in of its agent in the
  order that is neither paused, limited nor known past 95 % of its 5 hours or of its week; a quota never read holds
  none back. A task that ran stays on the sign-in it ran on while that one may: its session is there.
- **When each one is full, the task overflows.** With every sign-in of its agent full, limited or paused, a task does
  not only wait for a reset: it starts past its limits on the first sign-in that may spend extra credits, when Djinn
  knows it, else on the first one not paused. Its start in the task's history says it runs in overflow, and its line
  in the accounts screen reads In overflow while a worker or the Djinn runs there past its limits. If the agent
  refuses, the task moves to the next sign-in not limited, or waits for the reset as before. Its task's card names
  the account it runs on, or ran on last, by its label, beside its model; where an agent has accounts, a task on the
  agent's own reads own sign-in.
- **Djinn knows each quota.** Every 5 minutes, for an agent with accounts, Djinn asks Claude Code the usage of each
  sign-in without a model turn, and each worker tells its own at each of its turns; a reading older than 15 minutes
  counts as unknown. djinn lead accounts shows, for each sign-in, its 5 hours and its week used, when the week
  resets, when it was read, and which one the next task takes.
- **The window shows each one.** In the Summoning Circle, under each sign-in's line, a second line says where it
  stands: Active (signed in, workers may start there), Paused, or Limited until its reset. Then its week: a gauge of
  the share used, the share in words, and when the week ends; its 5 hours, a gauge of the share used against their
  limit, with the hour the session ends and the time left until then; and Next task here, with the agent's name, on
  the sign-in a new task of the agent would take now. Hovered, the line tells when Djinn read it, by its probe or from a worker
  running there. A gauge past 95 % fills in a brighter tone: no new task starts there until its week resets. Quota
  not read yet waits for the first probe, within a minute of an account added; Quota could not be read says the probe
  failed, why on hover (signed out, no answer). The panel reads them again every minute while it is open, and at
  once after a pause. Every sign-in of an agent with accounts has this line; an agent without one shows it once a
  worker told its quota, or while it is paused. Djinn reads the quota of Claude Code only: a Codex account's line says
  its state alone.
- **A limit moves the task.** A worker that hits a limit of its whole account moves at once to another sign-in, chosen
  the same way, its session copied into that account's folder, without spending one of its resumes. The account stays
  limited until its reset, and the next workers start elsewhere. With no other sign-in free, the task waits for the
  reset, and moves as soon as another one frees. A session on an account keeps the memory of the agent's own folder.
- **A task takes its session along.** Claude Code keeps a session in the folder of the sign-in it ran on. A task
  resumed on the same sign-in, continued or past a limit, resumes its session there. Moved to another sign-in, its
  session goes first into that account's folder: its transcript, and beside it the transcripts of its subagents and
  its tool results, the newer copy winning when the task ran there before; never a login, a token or a setting. The
  worker then resumes it, and its event reads its session copied there. When the copy cannot be made, or Claude Code
  does not find the session where it resumes, the task fails nothing: its worker starts at once a new session, without
  spending a resume, on its first prompt and a relay of what came before, the prompts it was given after it and the
  last messages its workers wrote, and is told to read its worktree's history; its event says it starts a new
  session. The prompt cache does not follow an account: the first turn on the other one reads the whole context again.
- **Pause an account.** In the agents' setup, Pause on an account's line keeps every new worker off it, and Pause on
  an agent's own line pauses its own sign-in (Antigravity's too); the line under it reads Paused until Resume brings
  it back. A pause wins over a limit: a sign-in both paused and limited reads Paused.
  From the command line, djinn lead pause-account work and djinn lead resume-account do the same, with the provider
  flag and no name for an agent's own sign-in. A worker running there finishes its turn, the next ones go to another
  sign-in, and while each sign-in of an agent is paused its tasks wait, saying so. A pause leaves the Djinn's own seat
  where you put it.

A batch costs about $0.16 to $0.22 on Opus 5.5, as Claude Code counts it, measured on 16/10/2026: about 18,600 tokens
of rules, tools and system prompt read from the cache the last session wrote, and the batch's own message written to
it.

### Running the Djinn in a terminal instead

With the lead driven setting set to false in the settings file of Djinn's data folder, the Djinn lives in a terminal
instead: one long session that waits for what it must act on. Upgrading from a running terminal lead to the driven lead
switches cleanly: the lead terminal is dropped, no waiting event is lost, and the journal starts with the next batch.

- **At every start**, Djinn brings the terminal Djinn back on its session, in its terminal. **Talk to the Djinn** does
  the same if it does not run, or shows it if it does. A new Djinn starts on Claude Code, from its brief, in the first
  of your projects with a folder on this machine, never in your home folder.
- **Another agent** is chosen in the [Summoning Circle](#the-window-the-summoning-circle): when the Djinn's row names
  another agent than the recorded session's, **Start the Djinn on** that agent starts a new session there from the
  brief, which becomes the Djinn. While the terminal Djinn runs, it starts nothing: Djinn says to quit it in its
  terminal first. A small dot
  on **Talk to the Djinn** says the Djinn could not start, or that its program ended: its tooltip gives the error or the
  exit code, and its tab keeps its last output.
- **When its agent asks for approval** in its terminal (a command to run, a folder to trust), Djinn reads that choice
  from the screen and puts it first in **What waits for you**, on the flying carpet and in every wish, as **Approval for
  the Djinn**, with the agent's options as buttons. A button answers in the terminal as its keys would, and only while
  that very choice is still on screen.

### Its tone follows the theme

The driven Djinn speaks in the tone of the theme the window shows (decision Q36): the solar Djinn in the light theme,
warm, the good news first, with puns of light and lamps; the mocking demon of the lamp in the dark theme, dry and a
little ironic, its recommendations offered as pacts with no fine print.

- **What the window shows.** The window tells Djinn the theme it shows, the system's resolved: with the system's
  theme, the Djinn turns solar when your desktop turns light. The last window to say it wins, and Djinn keeps it
  across restarts. Until a window says it, the Djinn stays plain.
- **Read as each batch starts.** A batch speaks in the tone of the theme shown as it starts; a question already asked
  keeps the tone it was written in.
- **Only the tone changes.** The humour lives in a question's title, the end of its recommendation and one short
  aside; never in the facts, the numbers, the commands, the options, a right, an incident or bad news, nor in what
  leaves Djinn: a commit, a pull request, a message for a colleague or a customer. Workers stay plain.
- **Yours to edit.** Each tone is one line of its own file, in the lead folder of Djinn's repository, beside the lead
  notes: the solar one in the light file, the demon in the dark one.
- **What it costs.** Measured on Opus 5.5 on 17/10/2026: the tone in a batch's message is 127 tokens in light, 145 in
  dark, written to the cache once a batch; the rule that bounds both, 283 tokens of the rules, is read from the
  cache. Together, less than $0.002 a batch, about 1 % of one.

## What it decides alone

The Djinn runs the work without asking you for what an agent can do:

- **Planning.** It splits a wish into azimas and tasks, orders them so that workers do not collide, and keeps as many
  running side by side as the plan allows.
- **Checking.** A check, a measure, a log to read, the result of a CI run: it sends a worker or a watcher, and reports
  what they found. It never asks you to look.
- **Running the work.** Failed merges, held pushes, conflicts and corrections are its to sort out. A worker's refused
  calls are its too: you see them only if it needs a right only you can grant.
- **Damage control.** It may stop workers, withdraw a question or undo a faulty merge on its own, and tells you at
  once.
- **Your answers.** It turns each answer into tasks itself, in one pass. When it planned the task an option launches,
  your answer without a note launches it at once.

It does not read or change code itself: all the work goes to tasks.

## What it asks

- **A decision** that is yours: a choice of design, of scope, of order, with its recommendation.
- **A move** only a person can make: push a tag, open or merge a pull request, start a release, check on a machine
  Djinn does not have, grant a right, install and restart. Its question gives the exact commands, in order.
- **A right** its workers lack, asked narrowly, never broad by default.
- **A doubt about your answer.** When it does not fully understand an answer, it asks again before any work starts.
- **Granting a wish**, which is never its call: it proposes, you grant. See [Wish](#wish).

## A request that belongs elsewhere

When you ask the Djinn for something unrelated to the wish at hand, it does not slip it into that plan. It hands the
request to Djinn, and the window asks you **Where does this request go?**: file it in an existing wish, keep it where
it is, or open a new one, each option with its reason. Djinn ranks the wishes that could take it by their titles,
projects and latest notes, without a model. A request that matches a project's wish template makes a wish from that
template. See [Skills and templates](#skills-and-templates).

## What to expect

- **Silence in its terminal is normal.** The Djinn ends its turns without a word there; what it has for you is in the
  window.
- **Your answers are never lost.** Each event for the Djinn waits until it has taken it. An answer given while the
  Djinn does not run says **Waiting for the Djinn**, and reaches it once it starts.
- **It waits for events, not for you.** Between turns, the Djinn waits for what it must act on: an answer, a task
  that ends, a watcher that speaks.
- **It reads each event whole.** Task and question codes count within a wish, so two wishes can each have a W74:
  every event names its wish beside its code. A task's final note and the note of your answer come whole with their
  event, a very long note up to a screen or two, with the command that prints the rest. A task whose work Djinn merges
  ends with its merge: the merge event carries its final note, each under its task's code when several merge at once,
  so what a worker says to do once its work is pushed reaches the Djinn. To read one question and its
  answer, or the last words of a task that still runs, the Djinn has a command that prints only them, at once.

## Common mistakes

- **Talking to it in its terminal and waiting for an answer there.** It answers in the window. Its terminal is for
  when you want to see it work, or speak to it at length.
- **Asking it to do several unrelated things in one wish.** Each gets its own wish, through **Where does this request
  go?**: plans stay readable, and each decision stays with its work.
- **Expecting it to remember a correction.** A word in its session lasts for that session. A rule meant to last
  belongs in your project's instructions; how any lead should work belongs in a [lead note](#lead-notes).
- **Switching agents while it runs.** Picking another agent while the Djinn runs starts nothing; quit it in its
  terminal first, then pick the other agent.

## Read next

- [Question and move](#question-and-move): what the Djinn asks you, and how to answer.
- [Lead notes](#lead-notes): what the Djinn has learnt from past wishes.
- [Restarts and updates](#restarts-and-updates): how the Djinn comes back after a restart.
- [Usage and cost](#usage-and-cost): what the Djinn and its workers cost.
- [Configure several Claude accounts](#several-claude-accounts): a second subscription, step by step.
