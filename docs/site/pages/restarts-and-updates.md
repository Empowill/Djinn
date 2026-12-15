# Restarts and updates

Djinn can stop at any time: you quit it, your machine restarts, an update replaces it, it crashes. Nothing is lost.
Stopping Djinn interrupts the workers; the next start resumes each one by itself, in the same task, worktree and
session, and the Djinn comes back on its own session. After a stop that went wrong (a crash, a kill, the memory near
full) the next start resumes no worker, and says why. An update never restarts Djinn without your click.

## Why it matters

A wish lives for days, its workers for hours. A Djinn that lost its work at every restart would ask you to choose
between an update and your wishes, or to babysit each worker back to life. Djinn keeps everything in its data folder
and in the projects' worktrees instead, and takes each worker back where it was.

## What survives a restart

| What | After a restart |
| --- | --- |
| Wishes, plans, questions, decisions, blocks, tilasms | Kept whole: they are in Djinn's data folder. |
| A running worker | Resumed by itself, in its task, worktree and session, told that Djinn restarted and that its worktree is as it left it; left interrupted after a stop that went wrong (see a start that resumes no worker, below). |
| A worker that had not started yet | Still planned: it starts at its turn. |
| A watcher | Resumed, counted apart. |
| A paused wish's workers | Still paused: they resume once the wish is active again. |
| A worker you paused | Resumed at the next start. |
| A worker you stopped, or stopped for its budget | Stays stopped. |
| The Djinn | Its journal and waiting events kept; the next batch starts with the restart in its events (or back in its terminal on its session when the lead driven setting is false). |
| A lit [ifrit](#ifrit) | Out: a message lights it again. |
| Investigations you asked for | Picked up again. |

The workers resume in the order of the wishes' ranks, the first wish first, never more at once than the machine has
room for, and before any new task. A worker that never reported a session starts again from its first prompt.

### What is cut

A restart cuts what was running at that moment, and Djinn takes each piece back:

- **A worker's command in progress** stops with the worker; the worker resumes on its session and runs it again if
  it needs to.
- **A check cut midway** records nothing, so it runs again. A check that already passed on the same work is not run
  again.
- **A merge in progress** goes back to waiting, and Djinn integrates the work again.
- **A push in progress** is cut and starts again; one waiting for your go still waits for it.
- **Changes to a repository** get a few seconds to finish before Djinn stops, so that none is left half written.
- **The Djinn's turn** is cut; the next batch starts with the waiting events and the restart in its events (or it
  resumes on its session in its terminal when the lead driven setting is false).

After a restart, the Djinn is told in one line what happened: why Djinn resumed no worker when it held them, how many
workers were interrupted, which ones Djinn resumed and which ones are yours to decide, the watchers resumed, what the
stop cut.

### A start that resumes no worker

In October 2026 a worker's container ran a fork bomb and filled the machine's memory until it went down; the next start
resumed every worker, that one too. So a start resumes none of the workers the last Djinn left interrupted, nor replays
a task an environment failure stopped, when:

| Why | What Djinn reads |
| --- | --- |
| The memory was near full | The Hourglass's last reading before the stop had the machine's memory at 90 % or more. The threshold is the paused memory flag of djinn up, 90 by default, also read from the DJINN_PAUSED_MEMORY variable; 0 turns it off. A reading past it is written at once, not 30 seconds later, so that a crash keeps it. |
| The stop was not clean | The last Djinn left its address in its data folder: it crashed, was killed, or the machine went down. |
| You asked it | djinn up was started with its paused flag. Only that start is held: an update restarts without it. |

The tasks stay **Interrupted**, worktree and session kept. The Djinn hears it in its restart line, why first and, for
the memory or a crash, to find the cause before it continues a worker; it continues each one that may go on (djinn
task continue). The window says it too, in the banner at its top, with the tasks held, until you dismiss it. The tasks
waiting already (for a usage limit, a paused wish) and those no worker ever ran start as usual.

### Finding what ended it

A start after a stop that was not clean looks for what ended the last Djinn before it starts anything, and keeps it in
the logs folder of the data folder, in the crash file of that stop:

- **Go's own report**, when a panic or a fatal error ended it: what it died of and where each part of it was.
- **The last 40 lines of its standard error**, with their time: from the journal on Linux (a Djinn started from the
  desktop menu writes there, and so does the window's web process), or from the console log for a Djinn started in the
  background. On 9 December 2026 a glibc abort, "corrupted double-linked list", ended a Djinn, and only the journal had
  that line.
- **Its core**, on Linux: Djinn asks the kernel for a core of itself and of what it starts, the window's web process
  first, up to 2 GB each. The next start copies the latest into the cores folder of the data folder, one kept, and the
  crash file names it; when the system writes it after the start looked, Djinn looks again for a minute and adds it.
  Only a core of that Djinn or of a process it started is taken, never another program's. A core holds the memory of
  the process: it shows which C call broke the heap, and it may hold what your projects and workers held in memory;
  a backup leaves the cores folder out, and never send one outside your team.

Where the kernel writes a core depends on the machine's core pattern. On Ubuntu, apport takes it: it writes the core of
Djinn into its own folder under /var/lib/apport, and the report of the web process, which comes from a package, under
/var/crash; Djinn finds both. With systemd-coredump, the crash file says how to list them with coredumpctl. When the
pattern names a folder relative to the process, Djinn sets the core limit to 0 for itself and what it starts: each
worker that crashes would leave one in its worktree. Install apport or systemd-coredump to get them.

### What does not resume

A task is not resumed when it was imported from another machine, when its wish is granted, when its worktree is gone,
or when it was already continued in a fork. It stays **Interrupted**, among the finished parts of its
[azima](#azima), never in what waits for you; **Mark done** closes it. A task whose worktree is gone tells the Djinn,
which can start a new task from its context.

### A session Claude Code cannot keep

Claude Code keeps a worker's session in its own folder, in a folder named after the folder the worker runs in. Some
file systems take short names only: eCryptfs, an encrypted home folder on Linux, takes 143 characters. Past that
length, Claude Code writes nothing and says nothing, and a worker that stops cannot resume its session: it starts over
on a new one, told what came before. Djinn measures the longest name the file system takes, and says it twice: the
worker's start line says its session is not kept, and the project's configuration lists it under To fix, with the
length and the limit. A project's worktrees live in Djinn's data folder: move it to a shorter path, or Claude Code's
folder to another file system.

### Nothing left behind

Killing Djinn leaves nothing running behind it: its workers, watchers and checks, and the commands its workers run,
die with it. Djinn records each process it starts while it runs; should one survive all the same, the next start stops
it before it resumes any task, and the Djinn hears how many were stopped. Djinn never touches a process it did not
start.

### One Djinn per data folder

A Djinn holds a lock on its data folder from its start to its stop, taken before it writes anything there; the
system lets it go when Djinn ends, cleanly or not. A second djinn up on the same folder finds it held:

- **The first Djinn answers.** The second brings its window to the front and ends.
- **The first Djinn does not answer.** It is starting, or runs where the second cannot reach it: a Windows Djinn under
  wine, one in a container. The second ends at once, its address, logs and database untouched, and says so: stop the
  other one, or give this one a data folder of its own with the DJINN_HOME variable.

The lock holds whatever the version of the second Djinn, and between Linux and a Windows Djinn under wine. Once the
first Djinn is gone the lock goes with it: an address it left is then a stop that was not clean, as below. A restore
refuses a held folder the same way, before it touches anything: stop the Djinn that holds it, then restore again.

## The Djinn and the terminals

By default, Djinn drives the Djinn without a terminal: its journal is kept in Djinn's data folder, and any event waiting
at the stop is taken by the first batch after the restart. Upgrading from a running terminal lead switches cleanly: the
lead's terminal is dropped, the window shows again the wish it showed, no waiting event is lost, and the journal starts.
When the lead driven setting is set to false, the Djinn comes back in its terminal on its session at every start. The
other terminals depend on how Djinn stopped:

- **After an update**, every terminal comes back, on the same sessions, and the window shows again the wish it showed.
  Those that could not start again are listed in the banner, **These terminals did not start again:**, until you
  dismiss it.
- **After a crash**, the Djinn's terminal comes back when the lead runs in a terminal.
- **After you quit**, only the Djinn's terminal comes back when the lead runs in a terminal.

The terminals that install or sign in an agent never come back.

Djinn's log, djinn.log in the logs folder of its data folder, names what stopped it, on its line **shutdown begins**:
Ctrl+Q in the window (on macOS, Quit Djinn in the Djinn menu, Cmd+Q), Quit Djinn in the tray, Ctrl+C or a kill in the
terminal that runs Djinn (SIGINT, SIGTERM), an install or a restart from the window, or a restart from the command line.

## Limits and wakes

A few things stop a worker without a restart, and Djinn handles them the same way:

- **Your agent's usage limit.** The worker shows **Waiting for the limit**, with when the limit resets, and resumes a
  minute after, told that the limit has reset. A limit that names a model holds only the tasks of that agent on that
  model; one that names none holds only the task itself (djinn task start passes it). When the reset time is unknown,
  Djinn tries again after 15 minutes, then waits longer each time, up to 2 hours. Sign the agent in with another
  account meanwhile and Djinn sees it within a minute: the tasks the limit stopped resume at once. Either way, the
  Djinn hears once which tasks resume. With several accounts named, a limit of the whole account moves the worker at
  once to the next account neither paused nor limited instead, and a task waiting for its reset moves as soon as one
  frees, its session copied there, or on a new session told what came before (the Djinn's seat and its accounts).
- **A silent worker.** The Lamplighter, Djinn's watchdog, wakes a worker that printed nothing for 15 minutes with no
  process busy and no gate held or awaited, or whose process is lost: it ends it and continues it on its session. After
  three wakes in a row the task fails, saying so, and the Djinn is told.
- **A model that answers nothing.** A worker whose model call returns nothing in the middle of its turn is cut and
  continued on its session: after 5 minutes on Claude Code; after 8 on Antigravity, which retries such a call by itself
  after 5 and keeps its session that way. Antigravity says nothing while one of its commands runs, in the foreground
  or in the background, until it ends: its silence then is cut after 30 minutes only.
- **A worker silent after its result.** A worker whose turn ended, silent since for ten minutes with its processes
  idle and no gate held or awaited, is stopped: done if it wrote its final note, its work then integrated; otherwise
  continued once, told to finish its task and write its final note, and failed if silent so again. One line to the
  Djinn either way. On 17/10/2026 a correction hung so for eleven minutes after its final note, a wait it had sent to
  the background still alive, and every task of its wish waited for it.
- **A watcher** is never ended for its silence, which is its normal state. A command of it that dies starts again; five
  deaths in a row fail it, and the Djinn hears why.
- **A budget.** A task is stopped, "budget exceeded", past 2 hours of work in total across its runs (automatic resumes
  keep counting), or a worker past 500 model turns in one run. Continuing it gives it a new 2-hour and 500-turn budget.
  Only the time a worker ran counts: the time it waited, held or paused does not, nor the time Djinn was down. A run
  cut short by a Djinn that did not stop cleanly ends where its worker was last seen at work (its last event, or its
  last reading of what it uses, taken every minute), not when Djinn starts again.

Only the resumes after a usage limit count against a task, and those after a network error when no outage was
confirmed: after three of them, it fails. A restart, a pause, a lost process or a confirmed network outage costs it
nothing.

## A network outage

When the network goes down, Djinn holds what needs it and takes it all back once the network returns, by itself. On
17/10/2026 an outage turned a wish's push checks red: a correction would have repaired code that was not broken, and
every task of the wish waited.

- **It notices from what fails.** The errors that mean no network: a worker's agent that cannot reach its provider (a
  connection error, a request timed out, a reply cut off mid-stream, the API's 5xx or overloaded), git that could not
  resolve its remote's host, gh or glab that could not connect, a name the machine could not resolve. A connection that
  broke in a browser test (network changed, failed to fetch) counts only beside another sign, at the same time: a busy
  machine says it too.
- **It asks once, then every 30 seconds.** Such an error makes Djinn probe the network: one light request to the
  provider's address. Failed, the outage is confirmed; answered, it was not one, and nothing changes. While all goes
  well, Djinn probes nothing.
- **While it is down,** no worker starts; the running ones are paused once the command they run ends, never failed for
  their silence; pushes, fetches and the questions to the forge wait. A worker the outage cut is not failed, nor
  paused as it ends on its error: it shows **Resuming**, network down since 15:12. The status bar says **network down since 15:12**.
- **When it comes back,** Djinn resumes the work one task per pass, repairs first: the paused workers, then the tasks
  the outage cut, each told that the network came back. Push checks that failed on the network run once again instead
  of starting a correction: a network failure is never a code failure. Red again once the network is up, they hold the
  push as any red check does.

The Djinn hears one line as the network goes down, one as it comes back, and has nothing to do in between.

## A worker's health

On each of its passes, Djinn's scheduler judges every worker from what it already knows of it: its last word, what its
processes use of the processor, the gates it holds, its usage limit and its error. A worker is:

| Health | What it means | What follows |
|---|---|---|
| Well | It spoke within ten minutes, or a command of it works the processor, or it holds a gate | Nothing |
| Stalled | It said nothing for ten minutes and its processes stay idle, under 5% of a core | A mark beside it; the Djinn hears it |
| Waiting for its limit | Its agent's usage limit stopped it | It resumes at the reset |
| Limit lifted | The reset passed, or its agent's account changed | Djinn resumes it by itself; the Djinn hears it |
| Can be relaunched | It failed for a reason a new turn may get past: its agent or its stream broke, a stop of Djinn cut it, a usage limit since lifted | A mark beside it; the Djinn hears it |

A worker whose turn ended may still wait for work it started in the background: busy, it is well; idle for ten
minutes, Djinn stops it (see a worker silent after its result, above), and it is stalled only
after thirty minutes when its turn ended on an error or a usage limit. A task stopped on request, or failed for good (its budget, its permissions, a dependency, an error Djinn does
not know), is never flagged.

A flagged task shows a small circular arrow beside its code, on its card and in the tree, amber when stalled, salmon
when it failed; its tooltip says why and how to relaunch it. The Djinn hears it once, in one line with the command
that relaunches it, until its health changes again. Continuing the task relaunches it: a stalled worker is ended and
continued on its own session, as the Lamplighter wakes one.

The thresholds come from nine days of this machine's workers: of 330 817 pauses between two words of a worker, 64 passed
ten minutes; every one whose processes worked 5% of a core or more was a command at work, and the idle ones were an
outage of the agent's service, workers the Lamplighter woke, and workers waiting for their background work after their
turn. The ten minutes after a result come from the runs of one wish of three days, 315 results: the waits after a
result that went on were busy (tests at about two cores, up to 23 minutes), or waited for a usage limit, or, once, idle
for nine and a half minutes before going on; the worker that hung stayed idle for eleven.

## Updates

When a newer Djinn is ready, a banner shows on its own row at the very top of the window:

- **A release to download**: **A new version of Djinn is ready**, with **Update** and, when it has some, **Release
  notes**.
- **A newer Djinn already installed** where Djinn runs from: a line naming its version, **Djinn … is ready**, with
  **Restart**.
- **A build of your checkout**, for those who build Djinn themselves: **New Djinn ready:** with its commit, its
  branch and its wish, what it adds and lacks, **Details**, and **Install and restart**.

Nothing downloads nor restarts without your click. The click stops Djinn as a quit does, workers interrupted and
nothing lost, and starts the newer one, which takes everything back as above. **Dismiss**, the ×, hides an item until
another version comes.

To look for a release, Djinn asks GitHub at start and then every six hours: it reads a version number, nothing
more, and it is the only thing Djinn sends on its own besides a network probe after a worker's outage. Start Djinn
with its update check turned off, a flag or a setting of its environment named in the user guide, and it asks
nothing: only a newer Djinn installed where it runs from is offered.

When an update fails, the banner says why, with **Try again**.

### For those who build Djinn

A Djinn built from a checkout of Djinn watches the releases too. With the checkout on its main branch, holding no work
the release lacks, a newer release installs by itself, and the banner then offers **Restart**; a project setting turns
this off. On a branch with work of its own, a release is never installed over it: Djinn merges main into the wishes'
branches instead.

A build Djinn proposes may also come as a question, **Install and restart**: your yes installs it, and the banner then
offers to restart on it. See [Question and move](#question-and-move).

### Going back to an older Djinn

Djinn's database, djinn.db in its data folder, carries the number of its schema: the version of its tables, raised by
each Djinn that adds a column or a table. A Djinn opens a database of its schema or an older one, raising it. A newer
one, written by a newer Djinn, it opens too, and goes on: it writes a warning in its log, with the schema of the
database, the release that wrote it and the schema this Djinn knows, and leaves the database's schema as it is.

Djinn saves what it holds in a form made to change without breaking: a field this Djinn does not know is kept and
ignored, a field it lacks reads empty. So going back to an older Djinn never forces you to reinstall a version. What
the newer Djinn added may read stale until you install it again; to get the data of before the update back instead,
restore a backup taken then (djinn backup restore), which loses what was done since. A schema Djinn cannot read or
record is a warning too, never a stop.

### A migration that fails

At each start Djinn makes the parts of its database it lacks, one step per part: the journal of commands, the
machine's samples, the gates' intervals, then each kind of thing it keeps (wishes, tasks, questions and the others),
its table, columns and indexes. A step that fails, on a database hurt by hand or by a disk, is undone alone and
written as a warning in the log, naming the part and why; Djinn starts all the same.

Only that part is missing then: each use of it fails with an error that says it was not migrated at start, and
why, while the rest reads and writes as usual. Without the journal, nothing can change, since every change is
journaled first; the rest still reads. The next start tries the step again, so once its cause is fixed, the part is
back.

What Djinn does as it starts skips the missing part the same way, each step with a warning: the workers the last
run left are still marked interrupted, without their event when the task events are missing, but not when the tasks
or the journal are; the lead is not told of the restart without its events or the journal; the Statistics tab
answers on the other kinds, and a query of the missing one says it was not migrated.

### The local settings

Djinn's settings outside the database (the window's settings and your own project files) migrate at start too, each
change once: Djinn notes it in its settings when it applied, and never runs it again. A change that cannot apply leaves
that file as it was, writes a warning in the log, and is tried again at the next start; Djinn starts all the same. One
of them drops the provider and model lines an older Djinn left in your project files: the Summoning Circle chooses
every worker's agent and model now, and those lines only showed a wrong agent in the project's settings.

## Common mistakes

- **Killing Djinn to fix a freeze.** Nothing is lost either way, but what Djinn was waiting on is lost with it: have
  Djinn write where each of its parts waits first, a dump its debug command makes, so that the freeze can be fixed.
  A kill is a stop that was not clean, too: the next start resumes no worker until the Djinn continues them.
- **Expecting an update to start by itself.** It never does: the banner waits for your click, so a restart never cuts
  your work by surprise.
- **Restarting to hurry a worker.** A restart interrupts every worker, each one's command in progress included; a
  worker that seems stuck is the Lamplighter's to wake, or the Djinn's to relaunch once its card shows it stalled.
- **Looking for an interrupted task in what waits for you.** A task that could not resume is history: it is among the
  finished parts of its azima.

## Read next

- [Machine and load](#machine-and-load): how many workers resume at once.
- [The Djinn](#the-djinn): how the Djinn comes back.
- [Task and worker](#task-and-worker): a worker's states.
