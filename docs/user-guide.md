# Djinn user guide

How to get going with Djinn, then use its flying carpet day to day. Djinn is one command, `djinn`: a window, a local
server, and a command line your agents use to drive a wish. You say what you wish; its lead, the Djinn (Claude
Code, Codex or Antigravity), splits it into tasks; workers do them; you answer the questions and grant the wish.

> **Alpha.** Djinn is under development: see the warning at the top of the [README](../README.md).

<picture>
  <source media="(prefers-color-scheme: light)" srcset="screenshots/readme/questions-light.png">
  <img alt="A wish in Djinn: what waits for you, and a question with the Djinn's recommendation" src="screenshots/readme/questions-dark.png">
</picture>

## Install

The one-line install is in the [README](../README.md#install), with how to build Djinn from this repository
([`CONTRIBUTING.md`](../CONTRIBUTING.md#getting-set-up) has the details).

The Djinn and the workers run the agents you already have, as you installed and signed in to them:

- Codex: `npm install -g @openai/codex`
- Claude Code: `npm install -g @anthropic-ai/claude-code`
- Antigravity, optional: [`providers.md`](providers.md#antigravity).

**Connections & preferences** (bottom of the side panel) shows, one line per agent, whether Djinn finds it, its
version, and whether it is signed in (`claude auth status`, `codex login status`; Antigravity has no such command, so
its sign-in shows as unknown), with a button to install it or sign it in. The button runs the agent's own command in a
terminal of the panel, where you answer if it asks; once it ends, Djinn checks again. The same agents, and their
accounts in their order of priority, head the **Summoning Circle** page (below the Grimoire in the side panel): the
window opens there when no agent able to lead is ready, and a yellow dot marks its entry until one is (W578). The
Circle is the one place where the Djinn's agent, model and account are chosen: the top of the window has no selector. The agents are looked
for where the Djinn and the workers find them: Djinn's PATH, your login shell's, and the installers' folders. Djinn asks for no API key,
and stores none: the account each agent signs in with pays for it.

## Start Djinn: `djinn up`

```sh
djinn up              # the window
djinn up --browser    # no window: prints the URL to open in your browser
```

- **One Djinn per data folder.** A second `djinn up` brings the running window to the front.
- **The data folder.** It is `djinn` in your system's configuration folder (`~/.config/djinn` on Linux,
  `~/Library/Application Support/djinn` on macOS, `%AppData%\djinn` on Windows). `DJINN_HOME` sets another one.
- **Closing the window does not stop Djinn.** The Djinn and the workers go on. To quit: "Quit Djinn" in the tray menu,
  Ctrl+Q (Cmd+Q on macOS), or stop `djinn up`.
- **How many workers at once.** The machine decides: one per 2 cores and per 2 GiB of memory.
  `djinn up --workers 4` (1 to 16) sets it. The status bar shows `Workers 2/4`, and whether the page is `Live`.
- **Worker CPU and memory limits.** On Linux, workers run in systemd user scopes. CPU can be capped with
  `--worker-cpu` (e.g. `150` for 1.5 cores). Memory limits can be set with an expert static ceiling (`--worker-memory`)
  or an adaptive guardrail based on observed provider peaks (`--worker-memory-guard 2.5`): [worker memory](worker-memory.md).
- **Operating load slider.** Controls how much of the machine Djinn uses: five manual notches (**Minimal**,
  **Medium**, **High**, **Max**, **Overclock**), or **Auto** (`light` is accepted as an alias for `medium`). Click a
  notch's label or its round stop on the track (or Tab to a stop, then Enter or Space).
  Hovering the slider, or reaching it with the keyboard, shows a dual gauge forecast under it: CPU (how many workers run of the most the notch lets run, exactly what the
  scheduler allows there, every agent counted and watchers not, with the workers started by hand and those finishing
  their run above the limit, all at low CPU priority, below the window, at every notch but Overclock, where they run at
  standard priority) and Memory
  (peak memory Djinn may engage against current usage and total machine RAM). The **Overclock** notch pushes up to
  150 % of standard memory capacity with an amber visual pulse. In Auto mode, Djinn follows the load of the
  programs outside it, never its own: the machine's CPU and memory beyond the Djinn line of the Hourglass (djinn up, its
  window, its workers and every process they started, those a worker left behind and the browsers of its tests
  included). Your presence is no signal: you move the mouse to watch Djinn. Every 20 seconds it reads the last minute's
  average of that load; when it stays above 30 % of the CPU (or 70 % of the memory) for 2 minutes, the notch goes one
  level down; when it stays below 15 % (and 60 %) for 10 minutes, one level up, towards your chosen ceiling; in between
  it holds. Each step starts the wait again, so a short spike changes nothing and the climb back is slow. Hovering the
  slider shows why, in one line: `Outside load 12 % for 5m: up to Max`; `djinn load get` gives it as `auto_reason`.
  The lead hears nothing of these steps. In Auto, lowering the notch stops starting new workers, never
  pausing running ones (Decision Q124 (C)). From the command line: `djinn load get`, `djinn load set minimal` (or any notch),
  and `djinn load watch`.
  Each notch engages a worker's memory at a percentile of its readings (a running worker at its own, a new one at the
  median of the latest 10 finished workers' value), plus a margin; builds and tests spike a worker's memory, and the
  gates already run them one at a time. The memory Djinn may commit counts its running workers' own memory once, back
  into what it could use with no worker running. `djinn load get` and `djinn machine show` say it (`worker_engaged_at:
  engaged at p50 (overclock)`):
  - **Minimal**: p95, 512 MiB margin (`light`, an alias for `medium`, takes Medium's).
  - **Medium**: p80, 512 MiB margin.
  - **High**: p70, 384 MiB margin.
  - **Max**: p60, 256 MiB margin.
  - **Overclock**: p50, 256 MiB margin.

### The terminal

The window has a terminal at the bottom. It opens in the folder of your first project (the first of the side panel),
never in your home folder: an agent started there would ask you to trust all of it. With no project yet, the terminal
asks you to create one. `djinn up --terminal-dir <folder>` picks another folder, and
`djinn up --terminal "…" --terminal-dir <folder>` runs that command instead of your shell.

It holds tabs. The window's own terminal is always there; while the Djinn runs, its tab, **The Djinn**, is there too. The + of the tab bar, or Ctrl+Shift+T anywhere in the window, opens a new shell
(**Shell 1**, **Shell 2**…); the terminal icon next to a project in the side panel opens one at its root. Each tab you
opened closes with its ×, and comes back after a reload. The terminal folds away; **Restart** starts one again once
its program ended, and on the Djinn's tab it starts the Djinn again as **Talk to the Djinn** does. Ctrl+Shift+C and Ctrl+Shift+V copy and paste.

## A project

A project is a folder Djinn's workers work in. Git or not: a folder outside Git works too.

- In the window: **Create a project** (the + next to Projects), then the folder (**Choose a folder…** in the window;
  type the path in the browser) and, optionally, a name.
- From a terminal: `djinn project add <folder>`.

Click a project to see its configuration, as Djinn reads it on this machine: a page of the window, in tabs. What waits
for you comes first, above the tabs, in red ("To fix"): each thing in a sentence, the error as read, and what settles it
(a file to correct, a source to plug in or say no to, a skill to unsummon). Then its reference branch (the ref and
commit Djinn merges, and where its name comes from): in Git with a remote, Djinn reads the project's settings,
permissions and skills on it, at the last fetch, not in your copy; **Change** chooses another among the remote's
branches, written in your own file, never in the repository (`djinn project set-branch <project> dev`, `--unset` takes
it back). Djinn watches that branch: every 5 minutes, and after each of its pushes, it fetches it alone and compares the
digest of `.agents`, `.claude/skills` and `djinn.yaml` with its last look; when they moved, the **Changes on main** tab
tells each commit that changed them, who and when, in sentences ("New check e2e before a push", "Permissions: 1 more
command the workers may run: curl", "New skill open-pr, with a wish template"). A change is applied as soon as it is
fetched. One that gives the workers more (a command allowed, editing, the network, the auto mode), or changes what a
skill makes or runs for Djinn (a wish template, a babysit, the command of a source you plugged in), is a thing to fix
until you mark it **Seen** (`djinn project acknowledge <project>`, or `djinn project acknowledge <project> <commit>` for
one); a new source asks through its own line, until you plug it in or say no. A failed fetch is said there, as git said
it. The other tabs hold its checks and gates (**Gates and checks**), its skills with the role each has for Djinn (a wish
template, an inbox source, a babysit, or know-how for the workers alone) and the inbox sources of this machine
(**Skills**), its push cadence (**Integration and push**), and every other setting with where it comes from: Djinn's
default, the team's file or yours. In the **Summoning Circle** (below the Grimoire in the side panel), you choose one
model per kind of worker across all projects (Djinn the lead, investigation, mockup, ifrit, work, merge correction,
merge review, and question investigator), with **Same as lead** as the default for every row below the lead (`djinn lead
get-circle`, `djinn lead set-circle`). Skills summoned from another project show "from app". `djinn skill summon
app/babysit-mr --into infra` lets infra's workers use a skill of app without a copy.

## A wish

**New wish** (top of the side panel) opens **Make a wish**: what you wish, in a sentence, and the projects it works
on. Or from a terminal, or from the Djinn: `djinn wish make "…"`. Under the wish's title, a click gives it the few
lines it opens with: what it is for, its scope, where it goes (`djinn wish describe <wish-id> --text "…"`). Clicking
the title allows you to rename it (`djinn wish rename <wish-id> --title "…"`).

**Three wishes are active at most.** That guards your attention; the machine decides how many workers run. You may
have as many wishes as you like: with three active already, a new one is made paused (**Make it paused**). The side
panel lists the active wishes by rank, the first has priority: drag one by its grip, on its left, or Alt+Arrow, to change
its rank. The paused wishes follow, then the granted ones, each list in its own order, which every window shows and a
restart keeps: drag one within its list, or Alt+Arrow, to change its place. A wish paused or granted comes first in its
list. While you drag, a thin line shows where the wish will land.

At the top of a wish:

- **Pause** sets it aside: its workers stop, each on its own session, and its place frees up.
- **Resume** makes it active again: its workers start again where they were, without counting as a resume. With three
  active already, it takes the last place, and the last active wish is paused. Dropping a paused or granted wish among
  the active ones makes it active at that rank, the last active one paused when three are; **Make it the first active
  wish**, next to a paused one in the side panel, puts it first.
- **Reopen** brings back a granted wish.
- The bin, **Delete this wish**, deletes it for good after you confirm: its tasks and their events, its questions and
  its blocks. Its running workers stop first. A worktree with no work of its own goes;
  one with commits or changes not committed stays, and every branch stays.

From a terminal: `djinn wish pause <wish-id>`, `djinn wish activate <wish-id>`, `djinn wish move <wish-id> --to 1`,
`djinn wish reorder <wish-id> --to 1` (a paused or granted wish, first in its list),
`djinn wish rename <wish-id> --title "…"`, `djinn wish delete <wish-id>`. Wherever a command wants a wish, its title
works too, or the start of only one title: `djinn wish pause "Ship the docs"`.
`djinn wish add-project <wish-id> <project>` (or `--project-id <project>`) adds a project, by its name or identifier,
to a wish made without it: its tasks may spawn there, and its finished work goes to the project's reference branch, unless you choose
another.

## The Djinn

Djinn has a single lead for all active wishes, the Djinn: an agent that talks with you, splits wishes into tasks, asks
the questions and keeps the plans true. It drives Djinn with the `djinn` command. The app is Djinn, its lead is the
Djinn; the workers are its hands.

By default (`"leadDriven"` unset or `true` in `settings.json`), Djinn drives the lead without a terminal: when events
wait (a task ended or failed, a merge, an answer, a message, a restart), Djinn starts a fresh headless session on the
seat you chose (Claude Code by default, or Codex, with its model and account), hands it the events, the wish briefs and
the journal of recent batches, and lets it go when its turn ends. At the top of a wish or of the flying carpet, a chip
names the seat ("Claude Code · opus 5.5"); beside it, the window shows the running batch (since when, events, cost) and
the count of past batches in the journal; a wish's **History** tab shows the batches that touched that wish alongside
its commands, and `djinn lead journal` prints them in the terminal. A batch that failed twice keeps its events waiting:
**Retry**, at the end of its red line in the **Lead** journal under What runs, sends them to a new session, as `djinn
lead resume` does. The chip's menu, or `djinn lead move`, moves the lead to another agent, model or account for the
next batch; when it hits its subscription's limit, the attention bar offers each other agent or account in one click.
In a wish, the pill **Write to the Djinn** at the bottom sends your words whole to the next batch about that wish, and
on the flying carpet about no wish (Cmd/Ctrl+I opens it; Enter sends, Shift+Enter breaks the line, Escape, a click or
the focus elsewhere folds it and keeps the draft), or `djinn lead tell "…"` from a terminal.

With `"leadDriven": false` in `settings.json`, the Djinn runs in the terminal of the window instead: **Talk to the
Djinn** opens it and focuses it on that wish (or on no wish from the flying carpet), resuming its recorded session or
starting anew on Claude Code in your first project. Every new terminal session starts by running `djinn brief`; when its
agent asks for your approval in the terminal (a command to run, a folder to trust), the bar of what waits for you shows
it first with its options as buttons. From a terminal, `djinn lead resume` does what **Talk to the Djinn** does, and
`djinn lead set <session-id> --directory <folder>` records a session you started yourself. When the terminal Djinn
could not start or its program ended, a small dot on **Talk to the Djinn** gives the error or exit code, and at every
start the terminal Djinn comes back on its session. Upgrading from a running terminal lead to the default driven lead
drops the `"lead"` terminal cleanly, preserves the wish shown in the window, loses no waiting event, and starts the
journal.

The Djinn talks to you only in the window: everything it has to tell you, a report or "done as you asked" included, is
a question in the wish concerned or a reply in the bubble held to **Write to the Djinn**, and it withdraws a question as
soon as a task or Djinn does what it asked. When it does not fully understand an answer, it asks again before starting
any work.

## The flying carpet

**Flying carpet**, at the top of the side panel, or Ctrl+1 (Cmd+1 on macOS), shows every active wish together:

- a bar at the top while something waits for you, the most blocking first; a click takes you there;
- the [inbox](#the-inbox), when a source found something, one you plugged in fails, or a project has something to fix;
- each wish at a glance: its questions, what runs, or `READY`;
- what waits for you, in every wish: open questions, workers that wait for your answer before they edit, wishes
  Djinn proposes to grant, and the **Proofs you can give** (see [azimas](#azimas)). A worker that failed, refused
  calls included, never waits for you, nor notifies you: it is the Djinn's, which asks you a question only for a right
  it lacks, with the command that grants it;
- the questions you asked the Djinn to investigate.

Each line names its wish; an answer, a stop or a grant goes back to it. Like a wish, the flying carpet has a **Tasks**
tab and a **Decisions** tab, with the tasks and decisions of every active wish. An empty section is hidden.
Under them, one line says the machine's load, with a link to the [Hourglass](#the-hourglass).

## The Hourglass

**Hourglass**, near the bottom of the side panel, after Import a wish, or Ctrl+2 (Cmd+2 on macOS), has two tabs:
**Machine**, where the live metrics are, as time goes by, and **Statistics**, what the work has been. On Machine, first
the machine: its CPU and memory over the time you pick (10 minutes to 7 days), with Djinn's share,
the load limit and the gates held; each running worker, its facts and its own graphs (its eye opens the task in its
wish); where the time of the commands goes, by project and gate; and on the **Disk** tab, a bar of the whole disk above
**Djinn and its workers** and **Machine** (caches and Docker storage grouped by risk—**Safe**, **Rebuilds**, **Data
loss**—with each item's reclaimable space and cleanup command to copy). The page reads them only while it shows: leave it,
and its reads stop. A running task's card links to its worker's row (**Live in the Hourglass**).

**Statistics** reads the tasks and questions of every wish as [queries](#queries), one per figure or card, when the tab
opens and when a filter changes, never polled: Djinn computes each total, the window only draws it. Filters: a project
or all, the period (7 days, 30 days, all, from the tasks' creation), and day or week buckets. Six figures (tasks done,
azimas merged, the median run of a work task and its p90, from a task's end to its wish's branch, the developer's
answer time, the estimated cost), then the tasks created by type, the azimas merged on main, the time to the wish's
branch, the time of a task by type (waiting before its start, running, gates, pauses: median and p90), the answer
times, the prompt sizes (characters divided by 4) and a line per project, whose name filters the tab. Azimas and
watchers stay out of the times: an azima sums its parts'.

Ctrl+1 and Ctrl+2 are the keys' places, not their characters: on a French AZERTY keyboard, Ctrl with the key of &
and Ctrl with the key of the e acute next to it; the numpad's 1 and 2 work too. They work in a text field, never in
the terminal, which keeps its own Ctrl and digit keys. Each entry's tooltip names its shortcut as your keyboard writes
it, once the window knows your layout: at once in a Chromium browser, elsewhere once you typed on the digit row.

## Queries

`djinn query query <collection>` reads the tasks, questions, wishes or projects of every wish as a table, and
`djinn query schema <collection>` lists the refs a query can name: each one's type, label, unit, comment, and the
collection a jump leads to. Nothing is written: an agent runs them freely, through MCP too.

```sh
# Every task of a wish, the latest first
djinn query query tasks --filter "wish_id->title=Stats tab" --sort -create_time --limit 20
# Columns of your own, in CSV
djinn query query tasks --select code --select status --select usage.cost_usd --select wish_id->title --format csv
# How long questions wait for their answer, by bins: every bin shows, empty or not
djinn query query questions --group-by "answer::delay::bins(0s,1m,10m,1h,24h)" --measure count
# Tasks and cost per week, median time from a task's end to its commit
djinn query query tasks --group-by create_time::week --measure count --measure usage.cost_usd::sum \
  --measure integration::delay::median
# Tasks created per day by type, and how long the work ran, by bins
djinn query query tasks --group-by create_time::day --group-by type --measure count
djinn query query tasks --filter type=work --filter status=done --group-by "running::bins(0s,1m,10m,1h)" --measure count
```

- **Refs**: a field by its path (`code`, `usage.cost_usd`), across a field that holds an id (`wish_id->title`,
  `wait_question_id->answer::delay`), or one Djinn computes (`prompt::size`, of the task's first prompt, and `context::size`, in tokens,
  `answer::delay`, `integration::delay`, a task's `type`). Prompts, contexts and last lines are never columns.
- **Task times**: `running`, `waiting_gate`, `paused` and `waiting_before_start` are computed from the runs and gate
  waits as the task list does, as of the query; null for a task that never started (but its wait), an azima's the sum
  of its parts'. `type` is the task's kind, the one type of a task:
  `work`, `correction`, `review`, `investigation`, `mockup`, `ifrit`, `watcher` or `azima`; a spawn never asks the
  three Djinn makes alone (correction, review, watcher), which it stores as it makes them.
- **Filters** (`--filter`, all of them hold): `=` (text ignoring case; `a|b` one of), `!=` (none of, an absent value
  included), `>` `>=` `<` `<=` (numbers, times such as `2026-11-01` or RFC 3339, durations such as `90s`), `*=`
  contains, `^=` begins with; `null` is the absent value (`status=null`, `status=pending|null`).
- **Sorts**: `--sort ref`, `--sort -ref` descending; an absent value comes last, and a code follows its number (Q999
  before Q1000). Aggregated, a sort names a column of the table (`--sort -count`).
- **Aggregates**: `--group-by ref`, `ref::day`, `ref::week`, `ref::month` (the machine's time zone), or
  `ref::bins(b1,b2,...)` for a number or a duration: a value goes to the greatest bound at or below it, the first
  bound's when below them all. `--measure count`, `ref::count|sum|avg|min|max|median|p90`, `name=ref::fn` to name a
  column. Absent values are skipped; an empty period never shows, an empty bin does.
- **Formats**: an aligned table with its row count (the command line's and MCP's default, `--format text`),
  `--format csv`, or `--format arrow` (the API's default and the window's: an Arrow IPC stream in the `table` field of
  `--json`, each column typed from the proto with its ref, label and unit in its `djinn` metadata). An absent value is
  empty in text, null in Arrow, never 0.
- **Typed requests**: over the API, a filter is a message typed by its ref (`string`, `string_in`, `number`, `time`,
  `duration`, `bool`, `null`, or a `group` joined by and, or, not), a sort an `Order` (ref, desc), a group a `GroupBy`
  (ref, and a period or bins), a measure a `Measure` (ref, function, name). The command line and MCP read the texts above into
  these messages themselves, a filter typed by its ref from the collection's schema: QueryService reads typed messages
  only.

The questions keep their short word: q is an alias of the question command, beside query.

## A wish's view

The **Wish** tab: what waits for you (**Your move**), the questions being investigated, and the
**Rights** of its workers in each project. Beside it, the **Tasks**, **Review**, **Decisions**, **History**
and **Tilasms** tabs, and last, discreet, **For agents**.

**Rights** says what the wish's workers may do in a project, for every task to come: **The project decides** (its
own configuration), **Edit the files**, or **Edit, in auto mode**. A worker in a folder outside Git with no rule
reads until you say it may edit: it shows as **Waits for your answer**.

### The Tasks tab

What moves or waits for someone first (running, failed, then waiting and paused, the planned ones last), then the
finished work part of no azima, folded under **Finished**, then the azimas with the work part of them, the done ones
folded, with what they spent. Finished work part of an azima shows under it.

Each task is displayed as a two-line row:
- The first line displays the status badge first (**Running**, **Waits for your answer**, **Planned**, **Done**,
  **Failed**, etc.), its code `W1`, `W2`…, and its title, with the full prompt on hover.
- The second line gives its project, agent provider and model, duration (or waiting time: for a slot, dependency,
  or gate), its model turns against its seal's limit (`37/500`, its run's; it turns orange past 80%, and its
  hover gives the total over its runs), token counts and cost estimate, and for a running worker its live CPU and
  memory usage (not measured on Windows yet).

Clicking a task opens its card body: when it started and ended, the files it writes, its budget, its folded prompt,
diffs, its worker's last word, where its work stands, its events, and folded terminal logs with **See logs** (or
**Hide logs**).

- **See the diff** opens a drawer from the right of the window with the task's committed work: its files in a column,
  each file's diff beside them. **See uncommitted files** opens it on its other tab, what the task's worktree holds not
  committed (changes to tracked files, staged or not, and new files), read only; it says when the worktree is clean or
  gone, and the button is off for a task with no worktree. The refresh button reads the diff again; the close button,
  Escape or a click beside the drawer closes it. `djinn task diff <task> --uncommitted` gives the same from a terminal.

- **Send** an instruction to a running worker, in the box under its events. "Received" shows once the worker said
  something after it.
- **Pause the worker** holds a running worker where it is and frees its slot; **Resume the worker** lets it go on.
  None on Windows yet.
- **Stop the worker** ends it.
- **Mark done** closes a task no worker runs (planned, cut short, failed, stopped, imported) once its work is done,
  with why, in a few words.
- A task that comes from a decision links to it in the Decisions tab.

The calls a worker's permissions refused, with nobody to approve them, never show in the window (Decision Q273): they
go to the Djinn, in the event that tells it the task ended, with the commands and the right that would allow them. The
Djinn decides: it continues the task otherwise, starts it again where a right the wish or project already grants
covers them, or closes it as seen. Rights stay explicit: when the Djinn concludes a new one is needed (auto mode on a
project, a permission line), it asks you in a question to act on that names exactly that right, the command that
grants it, and why.

The status is one colour, one icon and one word: Running, Waits for your answer, Planned, Done, Failed,
Interrupted, Stopped, Paused, Waiting for the limit, Resuming, Resumed as another task, Watching.

### Usage and cost estimates

Every task, wish, and the flying carpet show token breakdowns (input, output, cache read, thinking) and an estimated cost computed from an embedded price table (`internal/usage/prices.yaml`), marked "estimated, prices of <table date>".

- **Estimated vs. reported**: Claude reports monetary cost directly in its stream, which Djinn preserves and shows labelled "reported" alongside the estimate. For providers without stream costs (Codex, Antigravity), Djinn converts tokens to cost using the price table.
- **Comparable across providers**: A switch in usage views toggles between currency ($) and tokens, so comparisons across models and providers remain consistent without flattening when a model has no price.
- **Missing prices**: Models without public verified pricing in the table show tokens and "no price in the table". Wish and provider totals note how many tasks have no price.
- **Local overrides**: The embedded table loader leaves a clear seam for local overrides from `~/.config/djinn/prices.yaml` (or `$DJINN_HOME/prices.yaml`) without requiring configuration UI today.

`djinn task pause <task-id>` holds a worker where it is and frees its slot; `djinn task resume <task-id>` lets it go
on (not on Windows yet). A worker that holds a gate alone, or waits for one, is not paused; one that only shares its
gates (a light command under a gate's name) is, since no one waits for them.

A task done loses its worktree and scratch as soon as it ends, its branch kept, whether its work merged, brought
nothing to merge, or was dropped (`djinn task done --drop`); a cancelled one, as it is cancelled; granting a wish
removes those of its tasks done or cancelled even with changes not committed. A failed or stopped task keeps them: it
may be continued. `djinn task clean-finished` says how many finished tasks of every wish, done or cancelled, still
hold folders and how much they take; `--yes` removes them, branches kept, and prints the space freed; `--force` removes
those holding changes not committed too.

<picture>
  <source media="(prefers-color-scheme: light)" srcset="screenshots/readme/tasks-light.png">
  <img alt="A wish: its tasks and what they cost" src="screenshots/readme/tasks-dark.png">
</picture>

_The two screenshots show a demonstration wish, with fictional data._

### Azimas

The Djinn's plan is a graph of azimas, coded `T01`, `T02`…: parts of the plan that no worker runs, which work is part
of. The Tasks tab displays the azimas in a single column from top to bottom, each row taking the full width to show
its code, goal, state, progress (parts done, running, and waiting), time, and dependencies, with the work part of it
folded underneath. The tasks inside an azima may flow in columns on a wide screen, but the azimas themselves stay in
a single list. The top of the wish counts the azimas done before the tasks.

The order of azimas is stable between renders and between days, so an azima stays at the same place: first the azimas
that move (a worker running, in progress or watching), then those waiting for the developer (awaiting proof / to
validate), then the ready ones not started, then blocked ones, then drafts, and last the done ones folded at the end. Within each group, azimas follow
the plan's code order, never an order by time or by counts that change every minute.

An azima is **Draft**, **Open**, **In progress**, **Watching**, **To validate** or **Done**. It is **Watching** when a
watcher is its only live work, such as the babysit of its pull request: no work task part of it runs, waits or is left
to merge. Like in progress, it is not done: what depends on it still waits, and it moves with the ones in progress.
A draft azima holds tasks planned for later: **Open this azima** (`djinn task open <azima>`) turns it open, ready for
parts to be spawned, and notifies the Djinn. **Move** (`djinn task move <azima> --wish <wish>`) moves an azima (a draft, or an azima no worker runs with parts that have
not started) to another wish.

Each wish has a **Push strategy**: **Per wish** (one integration branch per wish and project) or **Per azima** (one
branch per azima, named `djinn/<code>-<slug of its title>`: `djinn/T07-the-orchestrator`). In the wish header, the push
strategy can be switched, or set from a terminal with `djinn wish push-strategy <wish-id> --strategy wish|azima`. For an
azima with its own branch, status badges show **PR proposed**, **PR open** or **PR merged**, with buttons to open or
merge the PR. An individual **Push** button (`djinn project push <project> --wish <wish>`) pushes the branch on demand
when you choose.

**Where work lands.** Per wish, a wish's work lands in its integration branch, in each project the project's reference
branch when the wish was made, whatever your copy has checked out: the chip beside the push strategy names it (with the project, when the wish has several),
and a click on it changes it to another local branch or to a new one made from it (`djinn wish set-integration <wish>
--branch feat/x`, `--create-branch` for a new one), refused while a merge into it runs. Per azima, each azima's work
lands in main through its own branch and pull request, which its card shows once opened; work spawned with no azima gets an
azima of its own, made for it with its title, since Djinn never pushes the wish's integration branch per azima (a watcher,
an investigation or a mockup, which merge nothing, stay of none), and work whose worker started from an azima's branch, or
from the head of the pull request an azima carries, joins that azima and lands on its branch; `djinn wish brief` and
`djinn brief` say it in a line for each wish.

An azima's branch works like a wish's integration branch. Djinn cuts it from main when the azima is made (an azima made
before its wish was switched gets its branch when its first part starts), and records it on the azima: its card, opened,
shows the branch, the commit of main it was cut from, and that it lands in main. The azima's work merges into it, and Djinn keeps it up with
main by the same rules as a wish's branch ([keeping up with main](team-settings.md#keeping-up-with-main)). It lands in
main: its pull request, opened as a draft by Djinn at the branch's first push (or when you say yes to its proposal,
when that failed), targets main and follows each push of
the branch; Djinn never re-targets it.

A project whose branches follow a convention (a ticket's key) names an azima's branch with `djinn task update <azima>
--branch <name>`: a branch that exists is adopted as it is; one only the remote holds (an open pull request's) is made
from the remote's; one that does not exist is cut from main under that name. A wish
whose work already lives on its integration branch switches to per azima once the azima carrying it adopts that branch;
before, Djinn refuses the switch, which would strand that work, and says how
([naming an azima's branch](team-settings.md#pushing)).

Under the per-azima strategy no azima waits for another: each branch holds main and its own work, nothing else. Djinn
refuses an azima after another, directly or through their work (`djinn task spawn --after`, `djinn task depend`,
`djinn task update`, `djinn task group`, an `after:` line of a plan file at `djinn plan sync`), saying which azima
would wait for which and what to change: drop from `--after` the tasks part of another azima, or spawn the task part of
that one (W117). It refuses switching a wish to per azima while its azimas depend on each other: the window says which
in a line, and the switch stays on per wish. Tasks inside one azima wait for each other as usual. A branch made before, stacked on the branch of the azima it
depended on, keeps working as it is: Djinn never cuts it again nor rewrites it.

Once every task part of an azima is finished, it is **To validate**: nothing is left for Djinn. Its card says what
validating it takes, box by box of its plan file (a person, a machine, a release or a real model gives each proof), and
its **Validate** button marks it done. An azima whose plan file says done stays **In progress** while work part of it
still runs or waits. The flying carpet lists the proofs a person can give among the **Proofs you can give**.

### The Review tab

The wish's merged work, a line per task, the merges Djinn started under the task they serve; the tab counts what is
left to review. A click on a line opens its diff, with the comments on its lines; its box marks it reviewed, kept with
who checked it and when, and the Djinn reads it in its brief and with `djinn mark list`. What is reviewed folds at the
end. **See the diff** stays on each task's card in the Tasks tab.

### The Decisions tab

Every decision, the latest first, read only: an answered question, or a block of kind `decision`. Each row says who
took it (you, the Djinn, or a worker) and the tasks it led to.

### The Tilasms tab

A tilasm is the material that explains a wish: a folder with an `index.html` (a page, a diagram, a demonstration),
coded `L01`, `L02`…, versioned, and kept in Djinn's data folder, never in a project. The Djinn makes them with
`djinn tilasm put`; you may drop a folder or a `.zip` on the tab.

**Open it here** shows one in a frame of its own: its scripts run, the network and Djinn stay out of its reach. The
tab searches the tilasms' titles and text, lists each one's **Versions** (**Restore this version** makes an older one
the latest again), and **Export as a .zip** writes one to your Downloads folder. Each tilasm says what it explains:
the azimas and tasks it cites. Its agents draw its diagrams by hand, in SVG, and keep in its folder all it needs, its
fonts and scripts: it reaches no network.

A tilasm's link, `djinn://tilasm/<id>`, opens Djinn on it from a browser, a chat, a terminal or a Markdown file, and
starts Djinn if it does not run; so does `djinn://wish/<id>` for a wish. Inside the window, such a link in a block, a
question or the brief opens in place. A tilasm's link in a question opens it full size over the page you read, without
leaving it: close it, or press Escape, and you are back on the link, ready to answer.

## Questions

The Djinn asks you rather than guessing. A question card, coded `Q01`, `Q02`…, gives the Djinn's
recommendation first, then the options A to D, then what is at stake. Its colour says how much it holds up: red
when a task waits for the answer, orange under the words the Djinn gave ("before the merge"), grey when it **Can wait**.
The cards and the brief list them in that order. The bar of what waits for you, at the top of the flying carpet and of
a wish, lists only what keeps a wish from moving forward: the red and orange questions (a move of yours needed before
something among them), the tasks waiting on you, the wishes ready to grant; a question that can wait is in the
questions column alone.

When work leaves a move only the developer can make (push a tag, open or merge a PR, start a release, check on a Mac or
Windows, install when needed), Djinn or the agent asks it as a question, the exact command in a code block at the top
of its context. A check, a measure, a log or a CI result is never asked of you: an agent runs it and reports.

- **Rub the lamp** answers with the option selected and your note: the recommended one is selected first, so one
  click takes it; pick another and the lamp sends that one. With no option recommended, pick one first. The Djinn
  turns your answer into tasks itself, in one pass, holding the plan's graph. A question without options takes a written answer, sent the same way.
- **Enlighten me**, on its left, starts an investigator worker to dig first, in one click (`enlighten_workers: false`
  lets the Djinn investigate itself): the note you typed says what to dig into (empty, it digs in general). The question
  folds to one line, **Being investigated** with what you asked, out of the way of the questions that wait for you; a
  click opens it, and you may still decide now. Revised, it opens again and waits for your answer. Its context
  is its current version only: **Versions (3)**, a small button in the card's corner, opens the earlier versions
  below the question, to read, the last one first, each with what you asked to investigate about it; a second click
  closes them. `djinn question revise` prints the current version too, its rounds with `--history`.
- **Keyboard shortcuts.** Focus on the card, or in its note field, drives it from the keys:
  - Enter in the note field rubs the lamp: answers with the option selected. An input method composing does not
    answer, nor does Enter answer before an option is selected.
  - Enter or Space on an option, like a click, only picks it: elsewhere on the card, Enter alone answers nothing.
  - Shift+Enter makes a new line in the note field.
  - Ctrl+Enter (Cmd+Enter on macOS) answers from anywhere on the card, never a new line.
  - Ctrl+Shift+Enter (Cmd+Shift+Enter on macOS) triggers Enlighten me from anywhere on the card, the note included,
    sending what the note asks.
  - Arrows (Up/Down/Left/Right) or 1–4 pick an option when focus is on the card and not in the note.
  The shortcuts stay on the card: they never intercept keys from the terminal or other inputs.

Your answer goes to the Djinn and the workers. An answered question is a decision. When the Djinn planned the
task an option launches, picking that option without a note launches it at once; a note goes to the Djinn first,
which adjusts the task to it before launching. From a terminal, `djinn question answer <question> <choice>` answers a
question; a session of the Djinn is marked with `$DJINN_LEAD`, so an answer run by the Djinn is attributed to it
without echoing back to itself, whereas an answer typed in a plain shell is attributed to the developer and reaches the
Djinn. By default (`"leadDriven"` unset or `true` in `settings.json`), there is no lead terminal and no watch: the
answer goes to the next batch's session, whole; at the top of a wish or of the flying carpet, the window shows the running batch
(since when, events, cost) and the journal of past batches (with retries when a batch fails), the wish's **History** tab shows
the batches that touched that wish alongside its commands, and `djinn lead journal` prints them in the terminal. The
lead runs on the agent, model and account you choose, in the Summoning Circle or with `djinn lead
move`, until you move it; when it hits its subscription's limit, the attention bar offers each other agent or account
in one click, and Djinn moves it nowhere by itself. An account is a folder of the agent's own where it keeps its login
(`djinn lead add-account`, then its sign-in once): see [the lead's seat and the
accounts](providers.md#the-leads-seat-and-the-accounts). When `"leadDriven": false` is set in `settings.json`, the
answer is queued for the terminal Djinn on `djinn lead watch` (or Djinn types one short line in its terminal if no
watch runs), and if the terminal Djinn does not run, the question is marked **Waiting for the Djinn** until it
acknowledges it.

An open question can be moved to another wish (`djinn question move <question> --wish <wish>`), with `--follow` to
bring tasks following this decision along with it. A question no longer relevant can be withdrawn without an answer
(`djinn question withdraw <question> --note "…"`), marked **Withdrawn**. There is no Later any more (W1398): a question
you will take later sleeps for a while.

A question that matters only once something happens sleeps until then: the moon in its top right corner, next to Move,
asks what it waits for, all of it to hold. Its dialog offers a time in one click (In 1 h, Tonight, Tomorrow 9:00,
Monday 9:00, In 3 days, each with its exact time; **Pick…** for another), then one search for the wish's tasks over (an
azima closed) and its pull or merge requests merged (as their babysit watcher says), which also reads what you type as
`--until` does (a delay, a date, an hour, a request's address; anything else is sent as typed). What you pick shows as
tokens, and a line says when it wakes. By the command line, conditions are typed (`djinn question sleep <question> --until W12,merged:W45,2026-10-20`; a
delay like `3d` works too; `djinn question ask` and `revise` take `--sleep-until`). Asleep, it leaves the questions
column and the bar: a grey **N questions asleep** below the column lists them on demand, each with what it waits for
and **Wake**, which wakes it now (`--wake`). Djinn checks the conditions at each pass of its scheduler; once they all
hold, the question wakes: the Djinn is told to check that its facts still hold (costs, tasks, requests) and revises it
if they changed, and it comes first in its wish's list, its grey line saying when it woke. A notification tells you.
Once one can never hold, it does not wake by itself: it waited for a request a task would open, and that task was
cancelled, or it was an azima whose pull request was closed without being merged. The Djinn is told why, and decides
while it sleeps on: it withdraws it (`djinn question withdraw`), or puts it to you
(`djinn question sleep <question> --wake`). Once Djinn will never know whether one holds, the task ended done 5 minutes
ago with no request Djinn knows it opened, it wakes, and the Djinn is told why.

**From anywhere.** In the window, a question asked in an active wish also shows as a system notification: a click
shows the wish, a button answers it (one per option, or **Yes**). The browser shows none; on macOS, notifications need
the app bundle. The **Global shortcut**, in Connections & preferences, brings Djinn forward on the wish with the
newest question (Ctrl+Alt+Space by default, Ctrl+Cmd+J on macOS; empty turns it off).

**A request that belongs elsewhere.** When something unrelated comes up, the Djinn hands it on and the window asks you
"Where does this request go?": file it in an existing wish, keep it where it is, or open a new one: the window opens it,
and the Djinn is told of it. Djinn ranks the wishes by their titles, projects and latest blocks, without a model.

## Everything for you is a question

Whatever the Djinn needs from you comes as a question, even without options when it really does not know what to
think: its analysis is in the card's context. A question you answered is resolved: the Djinn does not bring it back,
and asks a new one only on a real doubt.

### The For agents tab

What the Djinn and the workers write down for one another is a block: a hand-off, a reference, a report. Blocks are
not for you: they wait in the last tab of the wish, **For agents**, with their count, each folded under its title. A
click opens one: Markdown, shown as written, where a `mermaid` code block is drawn as a diagram, which **Expand**
enlarges. A block of kind `decision` shows in the **Decisions** tab instead.

A report (a block of kind `report`) is one of these notes: nothing counts it nor asks you to read it. When one
concerns you, it comes as a question that names it, by its title or its id: the card then shows **Report: …** with the
report's title, which opens it in place.

## Grant a wish

When every task is finished, none done with refused calls the Djinn has not decided about yet, and no question is
open, Djinn proposes to grant the wish:
**My wish is granted**. Only
you grant a wish; you may grant it earlier. From a terminal: `djinn wish grant <wish-id>`.

## Share a wish

**Share**, at the top of the wish, exports it to a `.djinn` file in Downloads: its plan, questions, decisions, blocks,
tilasms and journal. Never code (it travels through Git), never a secret, never a local path.

**Import a wish** (side panel), or `djinn wish import <file>`, opens it on another machine. Each project is found by
its remote, then by its name; one not found waits for `djinn project add <folder>`. Check its projects before you
resume it.

The wish's page, one HTML file standing alone that runs no script, comes from a terminal: `djinn wish render
<wish-id>` writes it once, `djinn wish sync <wish-id>` keeps it up to date while `djinn up` runs (delete the file to
stop).

## An ifrit: a worker that stays lit while you are there

When you want to iterate live, on changes you judge by eye or on a stack you try by hand, ask the Djinn for an
*ifrit*. It is a worker of a project, with its worktree and branch like any task, that does not end after its answer:
between two of your requests its process waits on its input, taking no slot and spending no token. One is lit per
wish; for work a task does alone with its checks, the Djinn spawns a task.

- **Lighting it.** The Djinn runs `djinn task spawn <wish> --kind ifrit --title "…" --prompt "…"`, on Claude Code or
  Antigravity (not Codex yet), in a project. It starts at once, beyond the slots, pausing no one; it takes a slot only
  while it works on a turn.
- **Talking to it.** You talk to the Djinn, which relays each request with `djinn task send W12 "…"`; you may also
  write in the box under its events. After each request the ifrit makes the change, says in three lines at most what
  changed and how to see it, then ends its turn. The Djinn does not repeat its answer, and asks you questions about it
  only for a decision (`--about W12`): they show in the ifrit's band.
- **Its processes.** It runs what lasts, a dev server or a stack, through Djinn, never in the background of its shell:
  `djinn serve run front "npm run dev" --port 5173=front` (`--gate stack`, `--stop "…"` for containers), `djinn serve
  list`, `djinn serve logs front`, `djinn serve stop front`. Djinn finds the ports they listen on and shows them as
  links. A serve's command must be allowed: listed in the permissions of the wish or the project, or allowed by you
  with `djinn project allow <project> --serve '<command>'` ([team settings](team-settings.md)).
- **Its gates.** A gate it holds stays held while it is lit, with no hour limit: a task that waits for it says "given
  back when you leave", and the Djinn offers you to finish or stop the ifrit.
- **In the window.** It shows in vermilion with a flame: its band comes first in what waits for you, with its state,
  its links, its questions, and **Keep lit** once Djinn warned that it goes out; its wish counts "1 ifrit lit"; the status bar counts the gates ifrits
  hold.

**When you leave.** Djinn keeps it lit while you are there: a key, a click or a scroll in the window in front, a key in
a terminal of Djinn, an answer, a mark, a message, a `djinn` command you type. The Djinn, the workers and the watchers
do not count, nor does the window left untouched. After 30 minutes without you, Djinn warns you with a notification,
"W12 goes out in 5 min", and its **Keep lit** button; 5 minutes later, once its turn under way ends, Djinn puts it
out: its input closes, its serves stop, its gates and slot go back. Its task is stopped, out, its worktree (uncommitted
changes included), branch and session kept, and the Djinn is told. `djinn up --ifrit-idle 1h` changes the delay for
this machine, and `--idle-minutes 60` at the spawn for one ifrit, from 5 minutes to 4 hours. A Djinn restart brings a
lit ifrit back out: no turn is paid for nothing.

**Lighting it again.** A message, from the Djinn (`djinn task send`) or yours under **Relight** on its card, resumes its
session in its worktree, starts its serves first, and tells it how long it was out. The Djinn never relights one
without your word.

**Finishing it.** Once its work is good, **Finish**, or the Djinn's `djinn task done W12 --note "…"`: its input closes
once its turn ends, its serves stop, its gates go back, and its work integrates like any task's, through the commit
checks. `djinn task stop W12` stops it and keeps its work without integrating it.

## Watchers and wish templates

A *watcher* is a task that runs a command, with no agent and no model: a pipeline, a merge request, a queue. Each new
paragraph it prints wakes the Djinn. Its card shows the first line of its last paragraph; **Pause the worker** holds it,
**Resume the worker** lets it go on. Its command runs when the project lists it in `.agents/permissions.txtpb`, when a
skill of the project declares it (a template's or a babysit's watcher, as Djinn builds it), or when you allow it for
yourself on the Permissions tab of the project's settings ("Watcher commands you allow") or with `djinn project allow
<project> --watch '<command>'`: [what a watcher may run](wish-templates.md#what-a-watcher-may-run).

A *wish template* turns a request that comes back (babysit a pull request, a QA run) into a wish that already knows
how to work: a skill declares it in its `SKILL.md`. When a routed request matches it, the new wish starts its watcher
and the Djinn follows the skill. When the watcher prints its "done" line, Djinn asks whether to grant the wish; it never
grants one itself. How to write one: [wish templates](wish-templates.md).

## Babysitting pull requests

When a task opens a pull or merge request (`gh pr create`, `glab mr create`), Djinn watches it at once, in the same
wish: once the task ends, a watcher task starts on it, part of the task's azima, and the Djinn hears `W5 opened MR
!123: W7 babysits it`. Each change the watcher prints (a failed pipeline, a comment, a conflict) wakes the Djinn, which
follows the project's babysit skill; the watcher ends when the request is merged. A conflict gets a resolution task in
the same pass, part of the request's azima: it merges the target branch in (never a rebase), after the worker already
running on that branch if one is, and before the azima's planned tasks (lead note `babysit-conflict`). A request already babysat is not
watched twice, even by a watcher the Djinn spawned by hand on the project's babysit command: it hears
`W2 already babysits it`. The project names its watcher in one of its skills (`metadata.djinn.babysit`); without one, nothing
starts. `babysit: false` in the project's settings turns it off. The Djinn can start one by hand: `djinn task spawn
<wish> --title "Babysit W5's MR" --babysit --after W5`. How to declare it: [babysitting what a task
opens](wish-templates.md#babysitting-what-a-task-opens).

## The inbox

The **Inbox**, at the top of the flying carpet, holds what waits for you outside any wish; empty, it is hidden. A skill
may declare a *source*: a command that prints what comes from outside, like the merge requests assigned to you. Each
item becomes a card. Every card says three things, in this order: its kind (**Request**, **Djinn's configuration**)
and the fact; what Djinn will do once you hand it over (a wish that follows it with its skill's watcher, a block filed
in a wish, a new wish); and, under each choice, what that choice changes. A request's choices are where Djinn proposes
to send it, the recommended one first and marked, then **Dismiss**, which sets it aside for good. The side panel counts
the cards, and the window shows each new item as a system notification. Nothing is made until you click; **Rub the
lamp** takes the recommended choice. Djinn only reads a source: it never comments, reacts or replies. `djinn inbox
list` lists the items.

The sources live in their project's settings, on the Skills tab, under "Inbox sources", on this machine: what each
reads, how its last run went, and **Plug in** or **Unplug**, with what it does written under the button. A source runs
only once plugged in, on this machine; one this machine has not decided on is one of the project's things to fix, until
you plug it in or unplug it to say no. One you plugged in that fails gets a card of the kind **Djinn's configuration**:
the error, since when, how many runs failed in a row. Djinn runs it again on its own, and the first run that goes well
takes the card away; its other choice unplugs it. A skill whose `metadata` Djinn cannot read is not listed as a source:
it is one of the project's things to fix, at the top of its settings page and in `djinn project show`. Until it is
fixed, Djinn ignores what it declares. Another line that breaks the YAML, like `argument-hint: [a] [b]`, which Claude
Code reads anyway, is only an information there, with the line at fault: Djinn reads `metadata` apart from it. Details:
[the inbox](wish-templates.md#the-inbox-what-comes-from-outside).

A project with things to fix has its gear, beside its name in the side panel, red with a small flame (on its folder when
the side panel is folded), its tooltip counting them, and one line in the inbox under the cards: **Project** and its
name, how many things, the first of them in a sentence, and **Open its configuration**. The gear and the line open the
same settings page, as a click on the name does; the detail stays there. Once nothing is left to fix, the gear turns
grey and the line goes. A change on the reference branch lights the gear only when a decision comes back to you (a
permission given, a wish template or babysit changed, a source plugged in here that runs another command, a new source);
a new check, a skill's new instructions or a setting changed are applied and only told on its **Changes on main** tab.

## Team settings and integration

A repository may share defaults for its workers under `settings:` in `.agents/djinn.yaml`: which agent runs them, which model, how
much one may spend. Your own file, in Djinn's data folder, wins over the team's; a task's own flags win over both.
`djinn project show <project>` says where each setting comes from. Details: [team settings](team-settings.md).

A repository also tells Djinn about itself in `djinn.yaml`, at its root or in `.agents/djinn.yaml`, read on the
reference branch like the permissions, so that a worker never changes what bounds it. With both files, the root's is
read and a warning under "To fix" says the other is not; a field Djinn does not know is ignored, the rest of the file
applies, and a warning under "To fix" names the file and the field, the gear left grey; a file that does not parse, or
a value of the wrong type or out of range, is a thing to fix, Djinn's defaults then holding. Its `version:` (1 when it
is missing) is the version of its schema: a higher one than this Djinn knows refuses the file the same way, the error
naming the version read and the highest known, rather than read it wrong. Today it holds the runaway ceilings of the containers the workers start
(`docker run`, `docker create`): without it, 4 GiB of memory (a quarter of the machine's when that is less) and 1024
processes per container. Djinn's `docker`, first on each worker's path, brings a higher limit down to them and names
the file to raise them in.

```yaml
version: 1
containers:
  memory_mib: 8192 # memory of a container, swap included, in MiB (64 at least)
  pids: 2048       # processes and threads of a container (16 at least)
gates_options:
  admit: false     # the workers' commands wait for no admission by the gates (W139); true when not set
```

`admit: false`, under `gates_options:`, gives the project's Claude workers no `djinn gate hook`, and its other agents
no wrapper on their heavy heads: their commands run with no admission, whatever they cost. A gate the project declares is then taken only by `djinn gate
run` with its name; the checks of Djinn's merges and pushes still go through theirs; Djinn's `docker` still bounds the containers. It
counts from the next worker that starts.

When a project's settings name its checks, Djinn brings finished work into the wish's branch by itself: the tasks
ended and waiting go as one batch, their branches merged one on top of the other in a worktree of its own (made ready
by the `setup` command), the checks named for `commit` run once through their gates, and the branch moves when they
pass. Each task says where its work stands: waiting to be committed, committed, conflict, red, corrected by another
task. A branch that conflicts leaves the batch and merges alone after it; a conflict in code or a red check start a
correction worker, one for a whole red batch, and when that one fails, Djinn merges the batch one branch at a time to
find the culprit. One correction repairs a branch at a time: meanwhile nothing else merges into it, the work ended
waits in line, and merges once the correction is in; no new worker of the wish starts in the project either (urgent
tasks, reviews and investigators aside), each saying `waits for W225 to settle the conflict in feat/qol`. A correction
or a review takes a slot at once: on a full machine Djinn pauses the work task of lowest priority for it, and resumes
that task once it ends. Past two
attempts, Djinn hands it to the Djinn, which decides what follows.

Each project defines its push cadence: **Standard** (pushes at an azima's end or after an hour and three tasks committed)
or **On demand** (pushes only when you click **Push** or run `djinn project push <project> [--wish <wish>]`). You can
switch cadence in the project view or with `djinn project set-push <project> standard|on_demand`. A push due waits for the work in line to be
merged and checked (pending merges, a correction, a review of work left not committed), however long, no push check
running meanwhile. Before it pushes the branch,
it runs the checks named for `push`, apart from the merges, in a worktree of their own, on the commit the branch was at:
the merges go on meanwhile, and work in line for the branch stops the checks Djinn started at once (nothing pushed, nor
held, nor recorded red; Djinn checks the new tip once nothing is in line). A push you asked for or approved is not
stopped: a merge that lands during its checks has them run again on the new tip. Red, the push is held, and Djinn starts a correction worker; if that fails or attempts
are spent, it tells the Djinn. `djinn project show` and the project's configuration in the window list the checks and
how each last ran.
When the settings also name an install command, the window proposes the build it pushed, one per integration branch:
on one line, its commit, the branch and wish it comes from, and against the running Djinn the tasks it adds, or "older
than the running Djinn on 3 commits" when the running Djinn holds commits it lacks; **Details** unfolds the tasks merged
since, each with its title and folded summary, and the commits' titles, folded. The build of the branch the running
Djinn was built from comes first; the other branches' builds are folded under one line that names them, each with its
own **Install and restart** and ×. Nothing of another branch installs before your click; × hides that build until a
newer one comes. A build of the running Djinn's own line (its branch, or one that carries it on), pushed past the
push checks, installs by itself, at a check's priority, once no gate runs and the machine is not under pressure: the banner
then says "Djinn local-abc1234 is ready" with what it adds, and **Restart** stays your click (the project setting
`install_builds: false` turns it off). While an install runs, the banner says what it waits for, then which step of
the install command runs; an install that fails, or works past its deadline (20 minutes), says why with the last lines
its command wrote, and **Try again**. With `install_questions: when_needed`,
Djinn raises no routine install question: the banner and post-push install are enough, and it asks only when necessary
(e.g. a build carries a fix for a task you are waiting on, a change that takes effect after restart and matters now, or
the running build is broken), saying why in the question; with `install_questions: never` (set in Djinn itself), no
install questions are asked. Details: [integration](team-settings.md#integration).

Djinn also keeps the wish's branch up with the project's main branch: it fetches main at most hourly, and once main
holds a release the branch lacks, it merges main in the same way, tested, never rebasing; a conflict starts a
correction worker. The wish's head shows the last merge, "origin/main merged into feat/x: 4 commits, v0.2.0". The
settings `main_branch`, `merge_main` (at each release, at each commit, or never) and `merge_main_minutes` change it;
`djinn project set-branch <project> <branch>`, or **Change** in the project's configuration, sets `main_branch` in your
own file. Details: [keeping up with main](team-settings.md#keeping-up-with-main).

## Gates

Workers share one machine. Heavy commands (tests, builds, code generation) run through a gate of the running Djinn:

```sh
djinn gate run test -- go tool task test
```

A gate is granted only while the machine is not under pressure; a command measured before waits until the machine
has the memory it peaked at, with three bounds (W139): a command that no measured command holds a gate or an admission
beside goes whatever its peak, since waiting would free nothing; a peak counts for half of the machine's memory at
most; and a command waits for the memory 5 minutes at most, then is admitted all the same, its worker reading
`admitted after 5m0s waiting for memory, the most a command waits for it: …`. What the command cost, not the gate's name, says how it holds it: a command measured heavy
(below) holds its gate alone, one holder at a time; a light one, or one never measured, shares it, as many at once as
the machine holds, and waits only for one that holds the name alone. A gate the project declares goes by its patterns
instead: there, a command no pattern names holds the gate alone, unless `djinn gate run <name> --beside` says it only
reads (W1082, L106). A lit ifrit holds its gates alone whatever its
server costs. The status bar shows how many gates are held. `djinn
command list` shows what each command cost (CPU time, peak memory, duration). The peak the gates hold a command to is the
95th percentile of its last 20 measured runs (`machine.Peak`), not the most it ever used, and a lone peak above four
times the median of the others is left out once three runs were measured (W197): a run measured wrong stops counting as
soon as two others ran. A command never measured borrows the median of its head's commands, each read by the median of
its own runs, so that an old key whose runs hold a peak measured wrong lends no more than its usual run. `djinn command forget <project> --command <key>`, `--head <words>` (every key that starts with
them: `--head cat`) or `--all` forgets costs learned wrong, journaled; the next run is measured anew.

Who gets a gate first: Djinn's own requests to merge a task's work into its branch (its wish's or its azima's), to
settle such a merge, or to run a push's checks, the first come first; then the others (a worker's `djinn gate run`, a
lead, your terminal), the first wish by rank first, then the first come. A merge or a push waiting for a gate keeps it
from the others, even when the memory would hold a lighter command; a gate already held is never taken back for it.
Each waiter says why it waits: `a merge or a push, served before the workers: held by W12 (…)` for Djinn's, `held by
W12 (…), for 40s, then 1 merge or push goes first` or `a merge or a push goes first: …` for the others.

Every other command of a Claude worker's Bash or Monitor that neither reads nor edits is admitted by the gates before
it runs: Claude's PreToolUse hook (`djinn gate hook`, in the settings Djinn passes to its workers) waits for the
admission, then lets the command run unchanged, so the worker's permissions judge it as before. Reading and editing
commands (`ls`, `cat`, `rg`, `sed`, `cp`, `git status`, `git diff`, Djinn's own commands, and the like) go at once.
An admission is shared: it waits only while the machine is under pressure or lacks the memory the command peaked at, in the gates'
order. Djinn finds the command's shell among the worker's processes (Linux and macOS), reads what it uses, and records
its cost (`djinn machine commands`, gate `commands`, exit code `-1`) when it ends. It reads the shell each second for
its first five readings, then every 5 seconds: a command too short to be read twice (under about a second), or to be
found within 3 seconds, is counted asked only; its peak is the highest reading, not the kernel's own count. The task's events say `gate commands: asked`, `taken`, `given back`; a worker
whose command waited reads why beside its result.

A command measured heavy, past 2 GiB of peak memory or 60 s of CPU time, goes one at a time: it waits while another
task's heavy command holds its gate or its admission (`heavy commands go one at a time: W12: go test ./... runs one,
for 40s`), a merge or a push keeping its place before the workers. `heavyCommandMemoryMib` and
`heavyCommandCpuSeconds` in `settings.json` of Djinn's data folder change both limits; `djinn up` reads them as it
starts. A command that holds its gate alone, or the heavy turn, for 30 minutes is made shared: it runs on, the next in line
passes, its task's events say `held alone … past the limit of 30m0s: now shared` and its lead is told; a lit ifrit is
not bounded so. `gateAloneLimitMinutes` in `settings.json` changes the limit. A heavy command under a gate's name holds that name alone: a light command of the same name waits for it, but it
does not wait for the light ones already sharing it. Two light `stack` or `paid` runs may overlap: a gate's name no
longer keeps two stacks off the same ports, nor two paid runs apart, unless their commands are measured heavy.

A worker holding or waiting for an admission is neither paused for a slot nor judged silent; you may still pause it.
Likewise a worker whose light command shares a gate's name, a `lint` beside others: no one waits for a gate held shared,
so you may pause it; one that holds a gate alone, its command heavy, is refused.

A command's cost is kept and found by its key, so the same command run by another task finds the cost measured
before: the folder it runs in becomes `.`, a worktree of Djinn `$WORKTREE`, a scratch folder `$DJINN_SCRATCH`, a file
under `/tmp` `/tmp/*`, any other UUID `$ID`; a variable set for it keeps its name only (`GOFLAGS=*`); `sh -c '…'` is
the command it runs; what only sets the shell up (`cd`, `export`, `echo`…), wrappers such as `time`, `nohup`, `env` or
`timeout 600`, redirections and the filters a pipe ends with (`| tail -50`) are left out. Arguments stay: `go test
./...` and `go test ./internal/gate` are two keys. A here-document is a word of its command, `<<` and a digest of its
body (`python3 - '<<d287bb7f'`): two inline scripts are two keys; a file `cat` or `tee` writes from one before the
command that runs it is left out, and the commands after its body stay (W82: they were cut, and the keys `cat` and
`python3 -` kept the peaks of whatever followed). A command that only reads or edits, `cat <<'EOF' > notes.md`
among them, needs no admission; a substitution in a here-document whose delimiter is not quoted does. A command never measured is given the median cost of the others of
its head in its project (`go test`, `go tool task lint`, `npm run build`, `npx playwright test`), else none. A key of
a light program (`sed -i`, `cat`, `mv`) has no head: it neither lends its cost nor borrows one (W139). A key of several
commands (`gofmt -l . ; go build`, `mv a b && pnpm build`) has no head either and lends its cost to none, but never
measured as a whole it borrows its parts' cost: each part's own, else its head's, the parts read from the
command, not its key, which a long chain cuts (W1271: a chain ending in a jest measured at 9 GiB was admitted at no
cost), never its key's head. Steps after `;` or `&&` count the highest peak and the highest CPU time among them; the
sides of a pipe add up, and a command a `&` leaves in the background adds to every step after it, past the `;` and
`&&` that follow, until a `wait` (PR 53). A cost
kept under a command from before the keys were normalized is found too, and takes its key once counted again.

A gate or an admission is never taken back from a holder that lives: it goes back when its holder gives it, its
connection ends or its process ends. Only a timeout its holder asked for (`timeout_seconds` of `GateService.Hold`), or
a lit ifrit going out, takes it back. Past 3 times its command's usual hold (the 95th percentile of its last runs, 10
minutes at least), or an hour when its command was never measured, the lead of its task hears it once (`Djinn: W12:
go tool task e2e has held gate e2e for 1h0m0s, its command never measured; nothing is taken back: see whether it
hangs.`), and the task's events say it.

Every gate and admission held is kept in Djinn's database three months as it is released, and survives a restart: when it
was asked, granted and released, its mode (exclusive for a gate held alone, shared for an admission or a light command under a gate's name), whether its command
was heavy or had no measured cost of its own, what it waited for last (another holder, the pressure, the memory, a
merge first, a heavy command) and why, the highest memory its holder used, and whether it took a slot outside a
worker. The Hourglass reads them (`MachineService.Series`): the gates, shared or alone, and the admissions that waited a second or more
or ran a heavy command; every admission with `all_admissions`.

A gate held alone outside a running worker (a merge's, a push's, your terminal's) takes one of the machine's slots; a
worker's own gate is in its slot. A gate held shared takes none: an admission, or a light command under a gate's name.
The list of gates (`GateService.List`) shows a shared gate under its first holder, or the one holding it alone.

On a machine of more than one slot, one stays free for the merges and pushes: a new
worker waits (`5 workers run, 1 slot is kept for merges and pushes, the most this machine holds`), and a merge's gate
takes that slot. On a machine of one slot, none is kept: only the order above applies.

### The memory brake

The gates share the machine; what escapes them can still fill its memory: a process a command left running, a command
run through an absolute path, an agent without a hook, or simply the sum of the workers. The kernel's ceilings stop a
runaway (a worker's scope and containers); the memory brake catches a slower growth, which no ceiling sees. It never
cuts a command the gates admitted.

- **When.** Under 5 % of the machine's memory available, or a PSI full of 20 (every task waited for memory a fifth of
  the last 10 s), two readings in a row, a second apart. The PSI threshold is fixed. The brake reads the machine in a
  loop of its own, every second, apart from the scheduler and from Djinn's database: under such pressure Djinn itself
  slows down, and a scheduler pass may wait a minute on the database; the brake still freezes within its
  two readings. What it did is recorded at the scheduler's next pass: the task shows paused, and the lead hears it,
  then.
- **Its percent.** Chosen at the end of the **Summoning Circle** (Memory brake), or `djinn load set-brake 3`, for this
  machine: it applies at once and is kept in `settings.json` for the next launches; **Off** (0) turns the brake off, and
  what it froze thaws. `djinn load get` shows the percent in effect, or `brake_off: true` when the brake is off. On a
  16 GB laptop where the browser leaves Djinn 2 or 3 GB, 5 % comes fast: choose 3 %, or Off.
  `djinn up --brake-memory 8` (or `DJINN_BRAKE_MEMORY`) fixes the percent for that run instead: the Circle shows it and
  `djinn load set-brake` refuses until Djinn starts without it.
- **Whom.** Among the running workers, the one whose memory grew most over the last minute (256 MiB at least) while
  holding no gate nor admission: its scope's anonymous memory and its task's containers', not the page cache. Never
  Djinn, its merges, pushes and checks, the lead, a watcher, a question worker or an ifrit; a worker a `git` runs in
  waits for the next reading, so that no repository lock stays frozen.
- **How.** It freezes the worker where it is (its scope's `cgroup.freeze`, as a pause) and its containers (`docker
  pause`); the task shows paused, `memory brake: 6% of memory available (1.9 GiB); it grew 1 GiB in 1 min outside the
  gates`, and its slot stays its own. One freeze every 10 s at most.
- **Then.** Still frozen after 30 s with the memory short, it is interrupted (`resuming: memory brake: frozen 30 s, the
  memory stayed short…`), its containers removed. Its task resumes in its session once calm, after the workers the
  brake froze thawed (`waiting: memory brake: interrupted, it resumes after 1 min of calm…`): resumed at once, it would
  grow again into the memory still short. **Start anyway** (`djinn task start`) resumes it before; the brake turned off, it
  resumes at once. An agent that cannot resume its session (Antigravity) stays frozen until calm instead.
- **Admitted commands.** A worker whose command a gate admitted is never interrupted, nor frozen while anything else
  grows, nor while a worker frozen for a growth outside the gates waits for its interruption. Only when admitted
  workers alone grow does the brake freeze the last one admitted, and that one only thaws: its command lives on, its
  admission is not taken back, and the gates keep the peak it reached as its command's cost, which its next run waits
  for. It may hold a named gate meanwhile: under such pressure the gates grant nothing to anyone.
- **Calm.** Above the percent plus 5 and a PSI full under 5 for a minute, the last frozen worker thaws, its containers
  first, then the one before after another minute.
- **Told.** The lead of each worker's wish hears every freeze, interruption and thaw (`W12 thawed: the memory is calm
  again (40% available). Frozen 3 min at 6 GiB, its command's peak kept by the gates, left out of its budget.`).
  Resumed by hand (**Resume**, `djinn task resume`), a frozen worker thaws with its containers, and the brake forgets
  it.
- **Budget.** A frozen worker's time is left out of its 2 hours, as a pause's is, and a worker just thawed is judged
  neither silent nor stalled for its frozen time.

On Windows, where a worker cannot pause, there is no brake.

## When Djinn stops and starts again

Nothing is lost. Stopping Djinn interrupts the workers; the next `djinn up` resumes each one by itself, in the same
task, worktree and session, in the order of the wishes' ranks and within the machine's slots. It does not resume a
task imported from another machine, a task of a granted wish, a task whose worktree is gone, or a task already
continued in a fork. Such a task is history: it shows among the finished parts of its azima, never in what waits for
you; **Mark done** closes it, and `djinn task spawn --fork` starts a new task from its context. Only the resumes after
a usage limit count: after three of them, a task fails; a restart, a pause or a lost process spends none.

A worker stopped by its provider's usage limit shows "Waiting for the limit", then resumes once the limit resets.

The Lamplighter, Djinn's watchdog, wakes before it fails. A worker that prints nothing for 15 minutes, with no
process busy and no gate held or awaited, a worker whose stream goes idle, or whose process is lost, is ended and
continued on its session; only after three wakes in a row does its task fail, saying so, the Djinn told once. A
watcher (`--provider watch`) is supervised apart, for as long as its wish needs it: never ended for its silence,
which is its normal state, nor for a budget; a command of it that dies starts again in the same task, and only five
deaths in a row fail it, the Djinn told why. A budget is no wake: a task is stopped, "budget exceeded", past 2 hours
of work across its runs, or a worker past 500 model turns in one run, and stays stopped; `djinn task
continue` gives a stopped worker 2 hours and 500 turns again. These budgets are part of the task's
[seal](providers.md#a-tasks-seal). A Claude worker's count grows as it works; Antigravity
reports its own at the end of each answer, Codex none.

At every start, the Djinn comes back on its session, in its folder, however Djinn stopped. The other terminals come
back after an update, on the same sessions; not after a crash or a quit. When a newer release is ready, a banner
offers **Update**, with its **Release notes** when it has some; a newer Djinn already installed where it runs from
offers **Restart**: nothing restarts without that click. A Djinn
built from a checkout is named as a build is (its commit, branch and wish, what it adds and lacks); × hides it until
another version is installed. After the
restart, it lists the terminals that did not start again.

A Djinn you built from your checkout of Djinn (`go tool task install`) watches the releases too. With your checkout
on main, a newer release that holds your build installs by itself (the project setting `install_releases`, on by
default), and the banner then offers to restart on it; on a branch with work of its own, a release is never installed
over it: Djinn merges main into the wishes' branches instead, and proposes their build once the release is in
([releases of Djinn](team-settings.md#releases-of-djinn-for-those-who-build-it)).

`djinn backup` copies the data folder, even while Djinn runs: [backups](backup.md).

## What leaves your machine

Djinn has no telemetry and sends no crash report. On its own, it reaches the network for three things only:

| What | Where | When | Turn it off |
| ---- | ----- | ---- | ----------- |
| A newer release | `api.github.com` (the releases of Empowill/Djinn) for a release binary or a build from a checkout; the first proxy of `go env GOPROXY` for one installed with `go install` | At start, then every 6 hours; it reads a version, and downloads only when you click **Update** or run `djinn update` | `djinn up --update-check=false`, or `DJINN_UPDATE_CHECK=off` in its environment: only a newer binary installed at its path is offered then |
| A network probe | One `HEAD` request to the API host of the agent whose worker failed: `api.anthropic.com`, `api.openai.com` or `generativelanguage.googleapis.com` | Only after a worker's error that looks like a network outage, to tell when it ends | Not needed: no worker error, no probe |
| A tilasm published on claude.ai | Your own Claude account, through Claude Code | Only when you click **Publish**; the first publish of each tilasm asks you first | Never click it |

Everything else goes through the tools Djinn starts for you, under their own settings and accounts: the agents (Claude
Code, Codex, Antigravity) talk to their providers, Git fetches and pushes your projects' remotes, and `gh` or `glab`
open and watch pull requests. Each uses its own sign-in.

## When Djinn is stuck

Djinn logs what it does in `logs/` of its data folder (`~/.config/djinn/logs` on Linux,
`~/Library/Application Support/djinn/logs` on macOS, `%AppData%\djinn\logs` on Windows):

- `djinn.log`: one line per event, with its level: each call to the server (its method, how long it took, its error;
  over a second, a warning; an internal error, an error with its whole message), each command Djinn runs (git, gh,
  glab, the projects' checks: the program and its arguments, its folder, how long it took, its exit code, and whether
  it was killed at its deadline; one that succeeds within a second only at debug), each error of Djinn's loops (the
  scheduler, the integration, the pushes, the watchers: which one, which task or wish), each panic with its stack, each worker
  started and ended, the Lamplighter's acts, waits for the database or a lock over a second, a restart asked, and
  each step of a stop. It never holds a prompt, a message you wrote, or a secret. It rolls over at 10 MB and keeps
  4 older files (`djinn.log.1`, the most recent, to `djinn.log.4`): 50 MB at most, on every system. `DJINN_LOG=debug`
  adds the scheduler's and the integration's passes and the window's streams; `warn` keeps only what went wrong.
- `console.log`: what a Djinn started in the background prints (the window's toolkit, a crash), rolled over at a start
  past 10 MB.
- `crash.txt`: what Djinn died of, written by Go itself when a panic or a fatal error ends it; empty while Djinn
  runs. A start after a stop that was not clean adds to it the last 40 lines of the last Djinn's standard error (from
  the journal on Linux, or `console.log`) and the core it found, then renames it `crash-<time>.txt`, logs it in
  `djinn.log`, and keeps the last 5.
- `run.json`: the process, start, systemd unit and console offset of the running Djinn, which the next start reads
  after a crash to find its standard error.
- `../cores/`: on Linux, the core of the last Djinn that crashed, or of its web process, copied from where the core
  pattern sent it (apport's folders on Ubuntu); one is kept, and a backup leaves it out. Djinn asks the kernel for cores
  up to 2 GB, for itself and what it starts; when the core pattern names a folder relative to the process, it sets the
  limit to 0 instead.
- `goroutines-<time>.txt`: where each part of Djinn waits, written on demand; the last 5 are kept.

A panic in a call to the server, or in the window, is logged with its stack and Djinn goes on (the call fails with an
internal error). Elsewhere, Djinn logs it with its stack and that it stops, then exits; the crash file says the rest.

When Djinn freezes, or does not quit, do not kill it first: run `djinn debug dump`. Djinn writes where each of its
parts waits to a new `goroutines-<time>.txt` and the command prints its path. It asks Djinn's server; a server that
does not answer finds a request file in `logs/` within a second. On Linux and macOS, `kill -USR2 <pid>` does the same.

A stop that takes more than 10 seconds dumps its goroutines by itself and logs the steps it still waits for (the
workers, the terminals, the database, the window and the server); after 30 seconds Djinn logs them again and exits
with code 3 instead of hanging. A restart that hangs starts the newer Djinn before it exits.

Killing Djinn leaves nothing running behind it: its workers, watchers and checks, and the commands a worker runs
under a gate, die with it. On Linux the kernel kills each worker at once; a small shell of Djinn's, the sentinel,
asks what they started to stop, and kills it 5 seconds later (on macOS, the workers too); on Windows a job object
kills them all. Djinn records each of them in `run/` of its data folder while it runs. Should one survive all the
same, the next start stops it before it resumes any task (its start time tells it from a later process with the
same number: Djinn never touches a process it did not start), and the restart line tells the Djinn: "2 orphans
stopped: W488's watcher ×2".

A task's end stops what its worker left running, however the task ends (done, failed, stopped or cancelled): a dev
server started in the background, a daemon that left its terminal (`setsid`, a double fork). Djinn asks them to stop,
and kills them 5 seconds later. It finds them by their process group, their systemd scope, and a mark Djinn puts in
each worker's environment, `DJINN_MARK`, which what the worker starts inherits; on Windows, a job object per worker.
What clears its environment, or what another service runs for the worker (a container that `docker compose up -d`
asks Docker for), escapes it.

To report it, send `logs/djinn.log` and the latest `goroutines-*.txt` (and the latest `crash-*.txt` and `console.log`
if Djinn crashed). They
name your projects' folders and branches and your tasks' codes; nothing else of yours.

## More

- **Grimoire**, Djinn's documentation, in the side panel under the Hourglass: a page of the window, like the
  Hourglass, in the window's theme and text size, its navigation in the window's language and beside its splash page
  from the first view: Introduction, Getting started, a page per concept, and the command line. Each page is read
  when you open it, and back and forward move between the pages you read (also served at `/docs/` while `djinn up`
  runs). **Report a bug**, at its top, opens the issue forms of the repository in the browser: the bug form asks for
  `djinn version`, the system, a `djinn debug dump` and the logs; a security flaw goes privately, as
  [SECURITY.md](../SECURITY.md) says.
- [Agent protocol](agent-protocol.md) · [Providers](providers.md) · [Adaptable wishes](adaptable-wishes.md) · [Worker memory](worker-memory.md)
- The language follows the system (English or French); change it, the theme and the text size (Large, Default,
  Compact, Very compact: the whole window scales, its spacing with its text) in **Connections & preferences**.
- To build Djinn, or work on it: [`CONTRIBUTING.md`](../CONTRIBUTING.md).
