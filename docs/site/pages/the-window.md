# The window

Everything you do in Djinn, you do in its window: make a wish, answer a question, follow the workers, watch the
machine. From its very first frame, before its bundle and its first reads finish, it shows the seal and its lamp with
smoke and sparks turning around the flame and **Djinn wakes…**, in the system's dark or light theme; once the wishes
and projects are read, the interface takes its place and each panel's reading line follows what still loads. It has
four parts: the **side panel** on the left, with your wishes and projects; the **page** in the middle, a wish, the
flying carpet or the Hourglass; the **terminal** pinned at the bottom, with the Djinn's tab; and a thin **status bar**
below.

## Why it is laid out this way

Djinn runs several wishes at once, and you have one pair of eyes. The window puts what needs you first and keeps the
rest one click away: the side panel says where each wish stands without opening it, each page opens on what waits for
you, and the lists you read never move under you. A new item comes below the older ones, a revised one keeps its place.

## The side panel and the wish bar

From top to bottom:

- **New wish**, Ctrl+N (Cmd+N on macOS).
- **Flying carpet**, Ctrl+1, while a wish is active or the inbox has news: every active wish together. Its counts say
  how many questions wait for you across them, and how many cards and project lines wait in the inbox.
- **Wishes**, with how many are active out of three: the wish bar, below.
- **Projects**, with + to create one. Each project opens its settings page, in tabs, from its name or its gear; its terminal button
  opens a terminal at its root, and a line shows each of its branches out of step with its remote. The gear turns red
  with a small flame while the project has something for you to fix, and its tooltip counts them; folded to the rail,
  the flame sits on the project's folder.
- **Import a wish**, **Hourglass** (Ctrl+2), **Grimoire**, this documentation, **Summoning Circle**, and your profile,
  **Connections & preferences**. A yellow dot on the Summoning Circle says that no session of the Djinn can start yet:
  no agent that leads is installed and signed in. It goes once one is. The Grimoire is a page of the window, like the Hourglass, never a dialog over it: its
  navigation shows beside its splash page from the first view, each page is read when you open it, and back and forward
  move between the pages you read. Report a bug, at the top of the Grimoire, opens the repository's bug form in your
  browser.

### The wish bar

The wish bar lists the active wishes by rank, the first first, then the **Paused** ones, then the granted ones,
folded under their count. Each wish shows its own icon, then its title. The icon is an illuminated drawing, a fine
line and its small filled ornaments, in two colours of the logo (emerald, saffron, mint, or the title's ink); a paused
or granted wish's icon is grey. The Djinn chooses it for the wish's subject from a bank of 108 icons, in twelve
families, and its lead can change it with the wish icon command; the wish icons command searches the bank by a word, in
English or in French. Until it has one, a wish shows its mark, a small grey sigil drawn from its identifier, the same
in every window.

An active wish takes a second line, its signs in one order, each left out when it is zero, each in its state's colour:

| Sign | What it says |
| --- | --- |
| Vermilion flame | An ifrit is lit; a number when more than one is |
| Small yellow hand and a number | Questions waiting for your answer |
| Blue dot and a number | Workers running |
| Merge | Work waiting to merge, no worker running |
| Violet dot and a number | Questions being investigated |
| Wrench | Merges being fixed: agents correct them, nothing to do |
| Grey pause | Workers paused: stopped by you or the lead, put out, or cut short by a restart or a usage limit until Djinn resumes them; their work is kept |
| Grey seat | Workers waiting, whatever holds them: every planned or resuming task of the wish that waits, and the workers waiting for a [gate](#gates), who still count as running. Its tooltip splits them by reason: a place (a free slot, the machine's load or memory, a gate), the push checks of the branch, a dependency, a usage limit or the network, a question. An azima, a watcher, or a worker waiting for your answer is not counted |
| Teal eye | Watchers watching |
| Ready to grant | The wish is done for you to grant |
| #3 | Its rank, never a count |

Hovering a wish tints it; the wish shown keeps its ground, its title bolder.

A click on a wish opens it on its first tab, its questions, the page at their top; even the wish already shown, from
another tab or a tilasm open full size, which closes. Its first question opens with the focus: answer it, or scroll it,
from the keyboard at once.

Drag a wish by its row, or press Alt+Up or Alt+Down on it, to change its rank; a thin line shows where it will land.
Drop a paused or granted wish among the active ones to make it active at that rank: the last active wish is then
paused. **Make it the first active wish**, beside a paused wish, does it in one click. See [Wish](#wish).

Ctrl+\ (Cmd+\ on macOS), or the button at the top, folds the side panel into a rail of icons; Djinn remembers it. In a
narrow window, under 820 pixels, the panel keeps only its icons by itself, the same way. Each wish's icon stays where
it is, at the same size, when the panel folds or unfolds; only its signs move, from the second line onto the icon's
corners, and back. On the rail, never on a background:

| Sign | What it says |
| --- | --- |
| Small yellow hand and a number, upper right | Questions waiting for your answer |
| Vermilion flame, upper left | An ifrit is lit |
| Blue dot, under it | Workers running, or work merging |
| Violet dot, under it | Questions being investigated |
| Grey seat and a number, lower right | Workers waiting, whatever holds them |
| Grey pause and a number, lower left | Workers paused |

### The Summoning Circle

The **Summoning Circle**, below the Grimoire in the side panel, is a page of the window, like the Grimoire: who works,
on which account, with which model, in a first tab **Agents and models**; a second tab, **Workers' instructions**, says
what every worker is told. It is the one place where the Djinn's agent, model and account are chosen: the top
of a wish or of the flying carpet has no selector of its own. It is also the first step of the onboarding: a window that
opens with no agent able to lead opens on it, its entry marked with a yellow dot until one is set up. At the top, the agents: each one's version, where it stands, and the button that
installs it or signs it in, its terminal opening below its line; **Check again** runs their status commands again.
Then **Accounts · order of priority**: every sign-in of every agent in one list, with the switch between **Dynamic**
(the week that ends soonest first, unlimited sign-ins last) and **Manual order** at the right of its title,
each with its rank and grip (drag it, or Alt+Up and Alt+Down), its pause, its Unlimited switch, its gauges for the week and the 5 hours with
when each ends, the workers and the waiting tasks on it, where the next task of its agent starts and where the Djinn
runs; [several Claude accounts](#several-claude-accounts) tells it line by line. Then the models: it chooses for each
kind of worker which model answers the call across all projects: **Djinn (lead)** first, then **Investigation**, **Mockup**, **Ifrit**, **Work**, **Merge
correction**, **Merge review**, and **Question investigator**. Each dropdown lists only models from providers installed
and signed in on this machine (unsigned providers appear greyed out with their sign-in command), taking each
agent's models from the agent itself, so that a new model shows up without a new Djinn: Claude Code tells its list
when Djinn asks (no turn, no cost), Antigravity prints its own; Codex's come from Djinn's shared price table. Djinn keeps
each list an hour, and keeps the last one for when the agent cannot answer (offline, say); with none kept, the price
table serves. Claude's list holds its aliases, such as **Claude Opus 5.6, always the newest**: a row on one follows each
new Opus, as Claude Code resolves it at each start, while a pinned model (**Claude Opus 5.6**) stays put. Each model is
shown once by human-readable label (such as **Gemini 4 Argon (High)**) while storing and sending the model identifier.
A model an agent lists but the price table lacks runs all the same; its cost reads "no price in the table". The lead row offers
Antigravity when the lead runs in a terminal, and shows it greyed out with a tooltip when a driven lead cannot run it.
Changing the lead row moves the driven Djinn there for its next batch. A Djinn in its terminal keeps its recorded
session: when the lead row names another agent, the row says which session **Talk to the Djinn** resumes, and
**Start the Djinn on** that agent starts a new session there from the brief, which becomes the Djinn.
Every row except the lead offers **Same as lead** by default, following the lead's choice when it changes. Same as lead
is a model choice of its own, written in the circle once you set any row or move the lead: the project's settings never
choose for a row set so. Below the rows,
the bulk model switcher (also in each wish's header, and on the command line with the task command update-models)
previews and switches every open work, investigation, correction, review, and question worker task—plus defaults for
future spawns—in one gesture, skipping watchers and finished tasks, and changing running tasks at their next start or
restarting them immediately.

The **Workers' instructions** tab holds this machine's text for each kind of task, the default of every project: a
**General** text, then **Work**, **Investigation**, **Mockup** and **Ifrit**, each with its field, **Save**, and
**Remove** once set. A kind left empty takes the general text. A project's djinn.yaml wins over it, then your own
settings of the project, kind by kind: see [the project's configuration](#project-and-settings).

### The personal space

The **personal space**, at the bottom of the side panel, keeps your own settings: the language, the theme, the text
size and the Djinn's eye. Compact and Very compact shrink the whole window, its spacing with its text, to see more at
once; Large grows it. The documentation opens in the window's theme and text size.

**The version.** Below Personal space, **Local app** names the version of the running Djinn, in grey: v0.1.0 for a
release, local- and its commit for a Djinn you installed from your checkout, dev for a development build. A long
version ends in an ellipsis. The tooltip of the personal space gives it whole, with where it comes from: the release's
tag, the commit of a local install, marked modified when its tree had changes not committed, or a development build.
The **EARLY ACCESS** tag under the logo says the same under the pointer. With the side panel folded, the avatar's
tooltip alone says it. Give it in a bug report.

## The flying carpet

The flying carpet shows every active wish at a glance. Its head holds the load gauge and the Djinn's own control: its
running batch and its journal while Djinn drives it, **Talk to the Djinn** when it runs in its terminal. Where the Djinn
runs is chosen in the Summoning Circle. Below:

- **What waits for you**, the bar at the top, while something does: what keeps a wish from moving forward, the most
  blocking first. A click takes you to it. See [Question and move](#question-and-move).
- Its tabs: the flying carpet itself, then **Tasks** and **Decisions** of every active wish together.
- The [inbox](#inbox), when a source found something, or one of yours fails.
- The questions column on the left, the workers glance on the right.
- A last line, how many workers run and the memory used, with **See it live in the Hourglass**.

When nothing waits and nothing runs, the questions column says so, beside the Djinn asleep above its lamp: **Nothing
waits for you, and nothing runs.**

A wish's own page has the same layout for that wish alone, under its tabs: Wish, Tasks, Review, Decisions, History,
Tilasms and For agents. See [Wish](#wish).

## The questions column

The **Questions** column holds every open question that waits for you, those that can wait included, the oldest first:
a new question comes below, a revised one keeps its place, one woken from its sleep comes first. On the flying carpet they
are grouped by wish, the first wish first, each under its title and count; a click on the title opens the wish.

One question is open in full, the others fold to two lines. Left and Right move from one to the next, across wishes,
Up and Down from one option to the next, and the keys answer it. When the open one is answered, the one below opens. Below the column come **Your move**, the
workers that wait for you and the wishes ready to grant, then the questions **Being investigated**. The keys and the
levels are in [Question and move](#question-and-move).

With no open question, the column shows a drawing of the Djinn's world above its sentence, which always starts with the
fact: **No open question**. The window draws one of five at its start (the lamp, a blank scroll, the Djinn's eye, a clear
sky over the dunes, the seal and its flame) and keeps it until it closes, on the flying carpet as in every wish. The
Djinn sleeps there only when nothing waits and nothing runs.

## Empty places

A tab or a panel that has room and nothing to show draws a drawing of the same family above its sentence: the first
launch and a window with no wish yet, a wish with no task, the Tasks with nothing moving (the lamp at rest), no
decision, nothing to review, no block for agents, no tilasm or none that holds a search, no comment on a tilasm, the
terminal with none open or no project, and the diff drawer with a clean worktree or none any more. One line weight,
the theme's colours, nothing that loops: the smoke rises once as the place shows, then the drawing holds still. A line
inside a bigger panel keeps its text alone.

On the flying carpet and a wish's page, the machine at the top right shows the seal's flame on its screen; while workers
run, smoke rises from its top.

## The Djinn's eye

The seal at the top of the side panel is the Djinn's eye, drawn from it: its eight-pointed star for the iris, its
saffron flame for the pupil. Solar and wide open in the light theme, a mocking demon with a half-lowered lid in the
dark. The eye opens and rests by what has the focus, the element your keys act on, and only there:

| Where it rests | When |
| --- | --- |
| In the margin of a question, reading it | The question has the focus: the first one when you click the wish, the one you go to by a click or the arrows |
| Under a tab, looking up at it | The tab has the focus |
| On **Write to the Djinn**, in the round porthole on its left | An unseen reply or decision from the Djinn waits in its bubble, the pill or its field has the focus, or nothing that has a place does |
| Home, in the seal | A page with none of those; closed while the lead is stopped; pale while Djinn's stream is cut |

When the driven Djinn runs a batch, the eye follows the batch by its colour and its gaze: emerald while listening; blue
while thinking (its contour, the porthole on **Write to the Djinn** and its iris turn blue, and its gaze wanders in a
slow loop, jumping to the side, holding, moving on, and returning to the centre); two blinks and a flare of its golden
flame when the batch finishes; red under a lowered lid when a batch failed.

When the Djinn answers a message you sent from **Write to the Djinn** or tells a decision it took alone, the eye comes to
the porthole on **Write to the Djinn**, blinks once, and holds a speech bubble to the left of the pill (or above the box
when open or in a narrow window). At rest, the bubble shows two lines and a count when several messages wait; hovering
over it unfolds the full text and, for a reply, the line you sent; clicking it marks the message seen and shows the next
one in line, or closes the bubble. Each message is one sentence, an acknowledgement; it fades on its own 2 minutes
after it shows, held while the pointer rests on it, and a faded message counts as seen. Unseen messages from the last
twenty-four hours come back after a reload.

From one place to the next it flies on a curve, slowly enough to be followed, and lands in the margin: at rest, it
covers nothing and scrolls with what it watches. It flies under Write to the Djinn, never over it: there its porthole
opens, the eye behind it blinks, and the message icon comes back when it leaves. Open, the pill keeps the porthole on
the left of your text. It never moves while you type in a field, but to that field's place, press a mouse button,
scroll or read a dialog, nor while the window is in the background: it waits, then goes to the last place asked. It
never takes the focus or a click. Its flame shines while something waits for you: a question a worker waits for, a worker waiting,
a lit ifrit. With less motion asked by the system, it fades out and in, without flying.

In the personal space, **The Djinn's eye** chooses **Alive**, **Discreet**, where it stays in the seal and only
changes its state, or **None**.

## The workers glance

**What runs**, beside the questions and on a wish's page, says what is active and what is on its way into the wish's
branch, from top to bottom.

On top come the wish's [watchers](#watcher), a line each: an eye, what the watcher said last (GREEN, CI_FAILED,
NEW_NOTES) and since when, and the request it watches, which opens in your browser. A paused watcher shows the grey
pause.

Below the watchers, each wish shows the work on its way into its branch, and the workers that repair it:

| Mark | What it means |
| --- | --- |
| Blue merge arrow | A batch being merged: which tasks, into which branch, the check it runs (lint, test) through the gate of its name, and for how long; or that it waits for its gate |
| Grey merge arrow | A task's work waiting in line, in the order Djinn merges it, with why when something holds it |
| Blue cloud | The push checks running, or the push itself, and for how long |
| Salmon cloud, crossed | A push its checks hold: which branch, at which commit, which check went red, and which tests failed; one line per held branch, however often Djinn checks it again or restarts |
| Wrench | A repair worker: blue at work, grey to come; it settles a conflict, makes red checks or the push checks pass, settles main's merge, or commits work a worker left not committed |

A click on a line opens its task in the Tasks tab. A held push opens what failed: the check, its command, the end of
its output, and the correction at work, which opens in turn. See [Merges and corrections](#merges-and-corrections).

Below them come the wish's workers, in a line each: a mark, the task's code and title, and what it waits on. A click on
a line opens its task. An urgent task carries its **Urgent** label, an investigation its **Investigation** label, as in
the Tasks tab. Every worker comes in one order, whatever its kind: what is in progress first (work, investigations,
investigators, lit ifrits), then the paused workers, then what waits on a task, then what is planned. Within each, the
worker that began first comes first, so a worker that starts or ends never moves the others. The panel reads every live
task of the wish from the start: a task waiting far down a long wish shows without opening the Tasks tab.

| Mark | What it means |
| --- | --- |
| Filled blue dot, pulsing | Running |
| Filled violet dot | Investigating a question, named after "on" |
| Flame | A lit [ifrit](#ifrit) |
| Grey pause | Paused: stopped by you or the lead, put out, or cut short by a restart or a usage limit until Djinn resumes it; why shows on hover. Its work is kept; continued, it goes back among the running |
| Hollow blue circle | Waiting on a task, under that task when it waits too, else naming it |
| Dotted grey circle | Planned |

Below the workers, while a batch of the driven Djinn runs or after it ends, its **Lead** journal writes one line per
command as the batch goes, in chronological order (the running command marked by a blue dot, a command on another wish
prefixed by that wish's code in brackets), then a gold line with the duration and cost when the batch finishes, or a red
line with the cause when it fails. When a batch failed twice, its events wait, and its red line ends with **Retry**: a
click sends them to a new session.

On the flying carpet each wish has its title and counts, "1 running, 2 to come, 1 merging, push held, 1 repair"; a
legend names only the marks shown. It stays in view while a long question scrolls. In a narrow page it shrinks to a
line per wish, a dot per worker, a wrench per repair worker, one arrow for the merges and one cloud for a held push,
and comes before the questions. Nothing in it loops. With another window in front, what loops elsewhere in the
window pauses, never what it shows: times count on, the load bar and the counts stay current. A hidden or minimised
window reads them about once a minute, and catches up as it shows.

## The Hourglass

**Hourglass**, Ctrl+2, has three large tabs under its title, each with its icon drawn as a wish's: **Machine**, the
live metrics, as time goes by; **Gates**, what the gates do now and what the commands under them cost; and
**Statistics**, what the work has been. It opens on the tab you left.

**Machine.** The machine total stays at the top, with the time range from 10 minutes to 7 days, above two tabs.

- **Resources.** The CPU and memory of the whole machine (one under the other: the whole machine, Djinn with everything
  it started, and Djinn alone, with the load limit), then CPU and memory heatmaps side by side (one cell per running
  worker, its code on hover, stacked in a narrow page) and the running workers grouped by wish, watchers last in each
  group: each worker's project, model, time, turns, cost, gate, and its own CPU and memory graphs. Its eye opens the
  task in its wish; the gate it holds, or held, opens the **Gates** tab on that gate.
- **Disk.** At its top, in grey, when the disk was last measured (a measure holds 5 minutes), and a button to measure
  again now. A bar of the whole disk (Go, Docker, Djinn, other caches, home, system, unmeasured and free space, with
  the 30 GB and 10 GB disk-guard marks). Below it, whichever tab is open, **Clean finished workers**: one click counts
  the worktrees and scratch folders of every wish's tasks done or cancelled and what they take, one line asks to
  confirm, then it says how many went and how much space came back. Their branches stay; a worktree holding work not
  committed or not pushed stays, counted, and a running, paused, planned, failed or stopped task is never offered.
  Then three tabs, each with its icon and its size: **Djinn and its workers** (worktrees and scratch per
  project, with what tasks done still hold, the folders Djinn frees as they end but kept for changes not committed or
  commits saved nowhere else, and what it frees once their azima is validated or their wish granted, those of the other finished
  tasks, both summed above the list,
  Playwright, tilasms, logs, and any isolated Go build caches),
  **Machine** (Go build cache, Go module and download caches, golangci-lint, Docker build cache, images and volumes
  when Docker is present, pnpm, uv, pip, npm, and JetBrains), grouped by risk (**Safe**, **Rebuilds**, **Data loss**)
  with each item's size, reclaimable space, and cleanup command to copy—plus **All “safe” at once** at the bottom—and
  **Rest of the disk** (each entry of the home and the system folders, measured every 6 hours). A size that ran out
  of time to be measured shows as a floor (≥). Djinn never runs those commands itself: it displays them to copy.

A running task's card links to its row, **Live in the Hourglass**, on the Machine tab. The page reads its figures
only while it shows: leave it, or fold its panel, and the reads stop. See [Machine and load](#machine-and-load).

**Gates.** What the [gates](#gates) do, for every project of the machine.

- **Four figures**: the gate requests and how many ran to their end, the wait for a gate (median and 90th percentile),
  the waits over 5 seconds, and the highest peak memory of a command.
- **Now**, read live while the tab shows: each gate held or waited for, who holds it and since when, what its holder
  uses, who waits, the next one first. A holder's or a waiter's code opens its row on the Machine tab. A free gate says
  its last hold.
- **Gates and workers**, over the last hour, 6 hours or day: on top, the workers that run, stacked by their task's
  kind, and a gold line of the requests waiting for a gate; under them, one lane per gate, each band a request, hatched
  while it waits, plain while it holds, in its task's colour: blue for code, correction and review, then the
  investigations, the mockups, the watchers, the ifrits, and grey outside a task. The named gates show by default;
  **With admissions** adds the lane of the workers' commands admitted one by one. Point at a moment for who runs, holds
  and waits then; click a band to open its command below. Djinn keeps this history three months, past a restart.
- **The flows**: the named gates' requests of the same period, from their task's kind to their gate, then to what they
  waited: at once, 1 to 5 seconds, longer. A flow's width is its number of requests. The admissions are left out: nine
  requests in ten, nearly all at once, they would crush the rest.
- **Commands admitted under a gate**: one line per command of a project, the most total time first (runs times mean
  duration), the top one marked as the one worth making faster, with its gate, peak memory, CPU time and wait. A line
  opens on its recent runs: when, which worker, duration, peak, CPU time, wait and exit code.
- **Waits by gate**: per gate, its holds, the median and 90th percentile of the wait, the longest, and those over 5
  seconds, over the last 200 runs Djinn keeps of each command.

**Statistics.** The tasks of every wish, granted ones included, read as [queries](#queries): each figure and each card
asks Djinn for its own total, computed by Djinn, and the window draws it as it comes; the cards asked together share
one read of the tasks, under a second on thousands of them. The tab reads them when it opens
and when you change a filter, never in the background. Its filters, in one line: a **project** or all, the **period**
(7 days, 30 days, all), counted from the tasks' creation, and the buckets of the time charts (**Day**, **Week**).
Then six figures:

- **Tasks done**, azimas aside, with how many were cancelled or failed.
- **Azimas merged**, of the azimas created in the period.
- **Run of a work**: the median time a work task ran, pauses and gates excluded, and its p90.
- **End → wish branch**: from a task's end to its commit into its wish's branch.
- **Developer's answer**: how long a question waited for your answer.
- **Estimated cost**: the tokens of every task, priced.

And the cards: the tasks created by day or week, by type (work, correction, review, investigation, mockup, then the
others in one series); the azimas merged on main; how long work took to reach its wish's branch; the time of a task by
type, waiting before its start, running, held by a gate, paused, each as a median and a p90, never a sum nor a mean;
how long your answers took; the size of each task's first prompt, the text it was given, in tokens estimated as
characters divided by four; and a line per
project, whose name filters the whole tab. A time is drawn from zero, or on a scale that says it is logarithmic; a
chart shows six series at most, the smallest folded into **Others**; and a value Djinn does not know shows a dash,
never a zero.

## The load gauge

**Operating load**, in the middle of each page's head, sets how much of the machine Djinn may take: **Minimal**,
**Medium**, **High**, **Max** or **Overclock**, each allowing more workers and more memory, and **Auto**, which steps
down while the programs outside Djinn take the machine and climbs back once they leave it. Hover a notch, or reach it by the keys,
to see what it would allow before you choose it: how many workers, how much memory, and which workers would pause.

Lowering the load pauses the newest workers above its limit, and new tasks wait; the paused ones resume first once a
place frees. In Auto, or on Windows, they finish their run instead. Overclock warns that other applications may slow
down. See [Machine and load](#machine-and-load).

## The terminal

The **Terminal**, pinned at the bottom, holds tabs: **The Djinn** first, then the shells you open, Ctrl+Shift+T from
anywhere. A click on its title folds it, its top edge resizes it, and Djinn remembers both. A shell opens only when you
ask for one. When the Djinn's program ends, its tab stays, with its exit code and a button to start it again.

The window's own keys never take a key typed in the terminal.

## The status bar and the update banner

The status bar says whether the window is live with Djinn, or reconnecting, how many workers run of how many may, and
the gates held. When the machine is under pressure, it says why. While the network is down, it says so quietly,
**network down since 15:12**; see [a network outage](#restarts-and-updates).

When a newer Djinn is ready, a banner takes its own row at the very top of the window, over nothing. See
[Restarts and updates](#restarts-and-updates).

## When the window loses its page

When the process that draws the window's page ends, nothing in the window can say so. On Linux, Djinn watches for it
from outside. When the drawing process ends, Djinn:

- writes it in its log, djinn.log: why it ended, how far the page loaded, the memory and processor its drawing process
  used, and the hangs and resets of the graphics card the kernel logged from ten minutes before Djinn started;
- says it outside the window, on the terminal that started Djinn and in a desktop notification, in your language:
  **Djinn's window lost its page**;
- loads the page again, once; if the drawing process ends again, opens the window again with a new view, once. Nothing
  else stops: the workers, the terminals and the Djinn go on.

After a hang of the graphics card, the new view draws in software rendering, without the graphics card: slower, until
Djinn restarts; the next start draws on the graphics card again. A window whose drawing process ends again after both is
only told: quit Djinn and start it again. At every start, djinn.log also follows the page's loading, and the page's
console goes where Djinn's output goes. On macOS and Windows, the window is not watched.

The page can also load and then wait, its loader on screen, with nothing to tell why. On Linux, a page that has made
no call to Djinn 3 seconds after its load finished is silent: a healthy page calls within half a second. Djinn then
writes in djinn.log what the page answers when asked how far it went, if it answers at all, and what its drawing
process waits on, then loads the page again, once per start of Djinn. It says nothing else: no notification, no line
on the terminal. If the loader stays after that reload, quit Djinn and start it again.

## Text fields

Every field you write free text in behaves the same: **Write to the Djinn**, a new wish's request, a question's note,
a comment on a tilasm and the last word of its comments, a comment on a diff, a note to withdraw a question or to mark a
task done, an instruction to a running worker. A key you type stays in the field: the page around it draws nothing again, so typing stays fluent on a long wish
and under load. The page changes only when what it shows depends on your text, as the send button that your first
letter enables. A note keeps up to 8000 characters; its count shows from 6400, and turns warm from 7600.

### Files joined to Write to the Djinn

Join a screenshot or a file to **Write to the Djinn** three ways: paste it into the box (Ctrl+V, Cmd+V on a Mac), drop
it on the box or on the folded pill, which opens under the drag, or choose it with the paper clip beside the send
button. A veil over the box, edged in the accent, says what a drop joins: so many images, so many files. Each file
becomes a chip above your text, a thumbnail and the size in pixels for an image, the name and size for any other file,
and its cross removes it before you send; the row ends with the count against the limits. Up to 10 files of 20 MB each
go with one message; a larger file, or one past the tenth, is left out and the box says so. The same content joined
twice is joined once: the box says it is already attached. A file alone is sent too, without a word. A message sent
while a file is still being prepared, a screenshot pasted just before Enter, waits for it and takes it along.

Before an image leaves the window, Djinn prepares it for the agents. An image they do not read as it is (BMP, TIFF,
whatever the window decodes beyond PNG, JPEG, WebP and GIF) becomes a PNG. An image larger than they read gets a copy
of at most 1568 pixels on its longer side, kept beside the original with -agent.png at the end of its name, and linked
to it in the folder's index: the agents read the copy, which costs fewer tokens, and the original stays whole. An image the window cannot read goes as it is.
The window prepares one file at a time, and none past the tenth: a large drop decodes no image it leaves out.

Djinn keeps each file in the wish, in the files folder of the wish in its data folder (the lead's own files folder for a
message about no wish), once per content: the same content sent again in the wish writes nothing, and its line names
the file already there. A block of kind file on the wish names each: its path, type, size and pixels, the copy for the
agents, the sha256 of its content, and the Djinn's description once written. The Djinn's message then ends with a line
per file, Files: the path to read, its type, its size and its pixels; whatever its agent, the Djinn opens it with its
own file tool. Once it opened an image, it writes what the image shows in one line (djinn lead describe, with the path
and the text), for an agent that cannot see it: in the file's block, or in the index of the lead's files folder for a
file sent about no wish. It names the path in a worker's prompt when the worker needs it: the
worker is given that folder to read, and its first prompt ends with the files given as context, each line with the
Djinn's description; the path counts wherever it stands in the prompt, in quotes, a link or bold, even when the data
folder's own path holds a space. An agent that cannot open an image acts on that description, and says so in its note when there
is none. The files live and die with the wish: deleting the wish removes its files folder. From the command line,
djinn lead tell takes the same files, a path each.

The note of a question's answer takes files the same way, with the same chips, veil and paper clip, and Djinn keeps
them alike: the line of the answer the Djinn reads has a Files: line under it for each. An answer with a file is one
with a note: a planned option goes to the Djinn instead of launching at once. From the command line, djinn question
answer takes them too, a path each.

## Keys

| Keys | What they do |
| --- | --- |
| Ctrl+N (Cmd+N) | New wish |
| Ctrl+1 (Cmd+1) | The flying carpet |
| Ctrl+2 (Cmd+2) | The Hourglass |
| Ctrl+Up, Ctrl+Down | The wish above or below in the wish bar, the active ones then the paused ones; the granted ones are skipped |
| Alt+Left, Alt+Right | Back to the view before, forward to the next, as in a browser, the focus in a tilasm's page too |
| Cmd+[, Cmd+], Cmd+Left, Cmd+Right | The same on macOS |
| Ctrl+\ (Cmd+\) | Fold or unfold the side panel |
| Ctrl+I (Cmd+I) | Write to the Djinn |
| Ctrl+Shift+T | A new terminal |
| Ctrl+Q (Cmd+Q) | Quit Djinn |
| Alt+Up, Alt+Down | Move the wish in focus in the wish bar |
| Escape | Close a dialog or a menu |

A view is where the window stands: a page, a wish, the tab it shows, the tilasm open in its Tilasms tab or over the
page. Back from a tilasm opened by a question's link closes it, on the page you came from; forward opens it again. A
view you go to after going back drops the ones ahead, as in a browser. Moving from one question to the next is not a
view: the arrows do that. Ctrl+Up and Ctrl+Down open a wish as a click on it does, its first question focused. None of
these keys acts in a text field, where Alt and the arrows move the caret, nor in the terminal; a key pressed inside a
tilasm's page stays in that page, but back and forward: with the focus in the page, out of its text fields, they move
the window as anywhere else.

Ctrl+1 and Ctrl+2 are keys' places, not characters: on a French keyboard, the keys of the ampersand and of the e with an
acute accent; the numpad's 1 and 2 work too. They work in a text field, never in the terminal. Each entry's tooltip
names its key as your keyboard writes it.

On macOS, the **Djinn** menu holds **Hide Djinn** (Cmd+H), **Hide Others** (Cmd+Option+H) and **Quit Djinn**
(Cmd+Q). Beside it, the **Edit** menu holds Undo (Cmd+Z), Redo (Cmd+Shift+Z), Cut, Copy, Paste, Paste and Match Style,
Delete, **Select All** (Cmd+A) and Speech; the **Window** menu holds **Minimize** (Cmd+M), Zoom, Bring All to Front and
the list of open windows. The menu reads the keys as your keyboard writes them: on a French keyboard, Cmd+A selects
all, it never quits.

The **global shortcut**, set in Connections & preferences, brings Djinn forward from any application.

## Common mistakes

- **Looking for a question that can wait in the bar.** The bar holds only what holds a wish up; the questions column
  holds them all.
- **Reading the rank as a count.** The last figure of a wish's line, #3, is its rank.
- **Leaving the Hourglass open to keep figures.** It reads only while it shows; Djinn records the machine's history
  anyway, for a week, across restarts. The Statistics tab reads the past: open it again, or change a filter, to read
  it anew.
- **Adding up times.** An azima's times sum its parts': the Statistics tab leaves azimas and watchers out of the
  times it draws.
- **Waiting for the eye to move while you type.** It waits on purpose: it stays by the field you type in.
- **Taking a slower window for a bug.** After a hang of the graphics card, a new view draws in software rendering until
  Djinn restarts: restart Djinn to draw on the graphics card again.
- **Closing the window to stop the work.** Closing the window pauses nothing: active wishes go on while Djinn runs.
  Pause a wish to stop its workers.

## Read next

- [Wish](#wish): a wish's page and its tabs.
- [Question and move](#question-and-move): the bar, the column and the keys.
- [Machine and load](#machine-and-load): the Hourglass and the load in depth.
