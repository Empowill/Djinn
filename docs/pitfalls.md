# Known pitfalls

Traps Djinn's code has set for those who work on it, each learned the hard way by a task (the `W…` names it). One
entry each: what goes wrong, how to recognise it, what to do, where. Add one when an incident teaches you something
the code does not say by itself; remove one when a change makes it false.

## Go tests and CI

- **A test over the time limit is a failing test.** `test-go` fails a Go test over 10 s on Linux (15 s elsewhere), and
  the project counts one over 1 s as a bug. *Do:* a fake clock, a short tick, a wait on an event; keep git merges
  and spawned processes few. *Where:* `tools/slowtests`.
- **A slow test with an idle CPU waits on fsync.** Djinn's store syncs each commit (`synchronous(FULL)`), ~20 ms on a
  machine busy with workers: `TestEventsBesideTheRun` took 8.3 s alone, 0.8 s of it on the CPU (W124). Tests now
  open their stores with `synchronous(NORMAL)` (`durability`, under `go test` or `DJINN_TEST=1`). *Sign:* a CPU
  profile far shorter than the test; `-test.trace`, then `go tool trace -pprof=syscall`, shows `Tx.Commit`. `strace
  -c` hides it: it counts the CPU time of a syscall, not its wait. *Where:* `internal/store/store.go`.
- **The harness tests run in parallel; a few cannot.** W182 made 171 serial `internal/harness` tests parallel (the
  package from about 110 s to about 55 s, `-race` from 8 min to 5). Stay serial: a test that sets the environment
  (`t.Setenv` panics after `t.Parallel`: a fake `gh` on `PATH`, `HOME`), one that sets a hook every worker reaches
  (`setPriorityFn`), and one with parallel subtests: queued behind the whole package, `TestReleaseFit` took 17 s.
  *Sign:* passes alone, red in a loaded full run under `-race`: a wait on a duration, or a fake clock started before
  something made with the real time (an integration test's clock now starts once its wish is made: the first task
  merged looked older than the wish, and no push was due). *Where:* `internal/harness`.
- **The scheduler reads a copy of a run's task.** The pump changes `r.task` without a lock; a reader apart from the
  pump (`lowestWorkTask`, `resumeNotchPaused`, `lowestPausedWorkTask`) reads `r.shown`, the copy `writeAs` publishes
  under `h.mu` (W182: a data race under `-race`). *Do:* a new reader outside the pump reads `r.shown`; a test that
  changes what the scheduler sees replaces `r.shown` (`shownAs`), once the worker said its session. *Where:*
  `internal/harness/harness.go`.
- **The probe of quotas reads the agents while a test sets one.** `Schedule` starts the probe, which reads the
  harness's agents by kind at once, in its own goroutine; a test that wrote `h.providers` after `up` raced it, and
  `-race` then failed every test running beside (W37: ~150 red from 14 races). *Do:* read an agent with
  `h.provider`, set or drop one in a test with `h.setProvider` (nil drops it), never the map. *Where:*
  `internal/harness/harness.go`, `internal/harness/quota.go`.
- **`jq` is slow in test fakes.** jq 1.6 costs ~57 ms a run: a fake `gh`/`glab` that runs it per call made a test
  last 1.5 s (W148). *Do:* run jq once per command over all its data files (`input_filename` before each line) and
  cache the answers, or answer in Go with no jq at all. *Where:* `internal/harness/babysit_pr_test.go`,
  `fakeForge` in `internal/harness/babysit_test.go`.
- **French outside `locales/fr.json` fails the tests, not the lint.** `TestNoFrench` refuses any French letter in every
  tracked or new file, quoted blocks, plan files and Go test data included (W156, W162). *Sign:* lint green,
  `go tool task test` red on `French (…)`. *Do:* paraphrase in English; to show Unicode passes, use an em dash, not
  a French word; run `go test -tags headless ./locales/` (about 1 s) after writing non-ASCII text. *Where:*
  `locales/french_test.go`. Under a loaded full run it may report ~2 s although it takes 0.6 s alone: rerun it alone.
- **protojson output depends on the binary.** protojson adds a space after a colon, or not, from a hash of the
  running binary: a test binary built in another folder (Djinn's integration worktree) prints `"comments":  [`
  where yours printed `"comments": [` (W187). *Sign:* a test on JSON text green in your worktree, red in the push
  check. *Do:* print through `indentedJSON` (compact protojson, then `json.Indent`), or compare parsed JSON;
  reproduce by appending a few bytes to a `go test -c` binary. *Where:* `internal/cli/cli.go`.
- **A deadline on a watch ends it on the server first.** connect sends a context's deadline to the server, whose
  handler then ends the stream cleanly a moment before the client's own timer fires: a test that checks `ctx.Err()`
  after a watch with `context.WithTimeout` reads nil about one time in three (W201, `TestTaskWatchLastReturns`).
  *Sign:* a watch that "returned before the task ended" with no stream error, the test as long as its timeout. *Do:*
  `context.WithCancel` and `time.AfterFunc(d, cancel)`: a cancel stays on the client. *Where:* `internal/harness`.
- **A test goroutine that outlives its test kills the package.** A tick that called `t.Error` after the test returned
  hit a closed store, then panicked ("Log in goroutine after … has completed"), ending the test binary (W530,
  `TestLeadWatchSettleIsCapped`). *Sign:* `FAIL <package>` with no `--- FAIL` line; slowtests names the tests left
  running and prints the raw output. *Do:* wait for every goroutine that calls `t.*` before the test returns;
  reproduce with `go test -c`, then `-test.run X -test.count=150 -test.cpu=1`. A provider hook in harness tests runs
  on the harness goroutine: return an error there, never `t.Fatal` (`Harness.Close` then hangs to the package
  timeout).
- **A process a task's end stops can be gone before the test looks at it.** A done or failed task ends at once, and
  stops what its worker left (stopLeft): a test that polled `/proc/PID/environ` of such a job raced that end (W135,
  `TestTaskEndStopsWhatItsWorkerStarted`). *Do:* let the process write what the test checks to a file before its
  PID, and read that file. *Where:* `internal/harness/leftover_linux_test.go`.
- **A fake worker idle after its result is stopped at ten minutes.** A script that ends a turn (`usage …`) then
  waits (`wait`), given idle CPU readings (`readCPU`) and a clock moved `SilentAfterResult` on, ends done (with a text
  before the usage) or is continued once (without), at the scheduler's next pass (W272): a test that expected it to
  run on, or to be stalled at thirty minutes, sees it ended. *Do:* give it busy readings, or end its turn on an error
  (`error …` before `usage`), as `TestHealthAfterTurn` does. *Where:* `internal/harness/silent.go`.
- **Go tests have no git identity.** `testx.Main`/`testx.Guard` hide the machine's (`HideGitIdentity`), as on a CI
  runner (W2). *Sign:* "empty ident name" on a commit in a test. *Do:* set a repo-local `user.name`/`user.email` in
  any test repository that commits or where Djinn merges (`gitRepo` does; worktrees share it). *Where:*
  `internal/testx/testx.go`, `internal/harness/worktree_test.go`.
- **Local git is older than CI's.** Git 2.34 resolves `refs/tags/local-g<hex>` as a describe name; 2.55 (CI runners)
  does not. *Sign:* a test around refs passes locally, fails on CI. *Do:* suspect the git version first.
- **Tests that read the home folder need a fake one.** Code that calls `os.UserHomeDir` (the plan scrubber turns the
  home into `~`) sees the CI runner's home, `C:\Users\runneradmin` whose short name is `RUNNER~1` (W494). *Do:*
  `t.Setenv("HOME", …)` and `t.Setenv("USERPROFILE", …)` (Windows reads only the latter), with a name no machine has.
  To run a test binary under another home, build it (`go test -c -tags headless -o /tmp/x.test ./internal/plan`)
  and run that: `go test` under a fake `HOME` fails (relative GOMODCACHE) and leaves a telemetry folder in the
  worktree. *Where:* `TestScrubberShortNames`, `internal/plan/exchange_test.go`.
- **CI builds a stamped version, a worktree builds `dev`.** CI's checkout has no tags: `go build ./cmd/djinn` gets a
  pseudo-version `v0.0.0-<time>-<sha>`, while a worktree's build is `dev` and has no updater. Code keyed on the
  version runs on CI only: the e2e djinn once offered a release whose banner covered a slider (W8). *Do:* test
  builds look for no release (`stampedTestBuild`, `cmd/djinn/release.go`); reproduce with
  `-ldflags "-X github.com/empowill/djinn/internal/ui.isTestBuild=true -X main.version=v0.0.0-20261012122000-97dd90d8abcd"`
  (check with `go version -m`).
- **The harness's run copy of a task overwrites fields stored while it ran.** `writeAs` and the sampler `Put` the
  run's `r.task`, taken when the worker started; `Task.comments` stored meanwhile were erased at the run's end (W7,
  W471). *Sign:* a field set by another call is gone after the worker ends; tests that read only the call's response
  pass. *Do:* a Task field written from outside the run goes through `carry(tx, t)`, and so does any new writer of
  `r.task`; its test reads the task after the worker ends. *Where:* `internal/harness/harness.go`,
  `internal/harness/measure.go`.
- **Harness integration tests: the clock does not move inside one pass.** In `in.pass`, a push records `now`, and
  `committedSince` keeps only work committed strictly after it: a task merged later in the same pass is invisible to
  the push rule, so a "must not push" case placed after a push passes vacuously (W153). *Do:* put it before the
  push, and run a new case once against the reverted fix. Each merged task costs ~0.3 s: keep merges few and move
  edge cases to unit tests (`TestPushDue`). Test repositories with a remote set `maintenance.auto false` and
  `gc.auto 0`. *Where:* `internal/harness/integrate_test.go`, `internal/harness/push.go`.
- **Harness integration tests: pushes run apart from the pass.** Since W180 a push due starts in a goroutine of its
  own (`pushApart`); `in.pass` waits for it (`waitPushes`), `in.passApart` does not. *Sign:* a test that calls
  `pushIfDue` or `pushPass` itself sees no push; a test that waits for a task to start sees it start before the push
  checks end, so the held push starts no correction yet (`workLeft`). *Do:* call `in.h.waitPushes()` after them; hold the
  push check with `in.testWait` to order a scheduler step before it. *Where:* `internal/harness/push_apart.go`.
- **Harness integration tests: work queued stops the push checks.** Since W281 a push Djinn starts is cancelled as soon
  as work is queued for its branch (`stopWhenQueued`): a task's work settled pending or integrating, a review or a
  correction at work. *Sign:* a test that holds a push check (`holdTest`) and then merges a task sees the check stop,
  `in.testCut` counting it, and no moot event; a task made with `in.finished` after a merge branches from the new tip
  and never conflicts. *Do:* wait for the stop event rather than releasing the hold; make a task that must conflict
  before the first merge, with `Integration` nil, and queue it later (`putTaskInDB`). *Where:*
  `internal/harness/push_apart_test.go`.
- **Harness integration tests: push checks never run twice on a tree.** Since W245 push checks red on a tree do not
  run again on the same files (`seenRed`): the next push due starts the correction instead, even within the same pass
  (`pushPass` after the merge's `pushIfDue`). *Sign:* a test that flips `in.testCode` to 0 and expects a green push
  after a correction, a cancel or a hand commit that changed no file sees a new correction or "left to the lead"
  instead; a test asserting "held, no correction yet" flakes when the push ends before the pass's own look. *Do:* make
  the fake fix change a file (`fixTests`, `handCommit`); hold the first push check with `in.testWait` and
  `in.passApart` until the pass is over. *Where:* `internal/harness/check_output.go`.
- **A done fake worker now tells the lead, and may babysit.** Since W492 a work task done reaches the lead once: its
  MERGED line, or one ENDED (`tellDone`, `tellNothingMerged`); since W498 a project with no checks integrates into a
  wish's own branch, so such tests see MERGED, not ENDED; since W499 a task ending done in a project with a babysit
  skill looks for its PR (forge calls through `WithCommands`). *Do:* count lead events with that in mind, fake the
  forge with `fakeForge`, and record `main` on the wish after `git branch -M main` (`uncheckedDew`: `twoProjects`
  records the init branch, `master` on some machines). *Where:* `internal/harness/refusals.go`,
  `internal/harness/integrate.go`, `internal/harness/babysit.go`.
- **Lead digest lines are cut at 160 characters.** Each queued `LeadEvent` is printed cut to `digestLineMax`; two
  UUIDs and two commands overflow, and the lead loses the second (W24). *Do:* put the command that matters first,
  test the length (`plan.DigestKeeps`). Events are queued with `Notify` after the change commits, in their own
  transaction: a test reading `store.OnCommit` for "committed together" keeps the first commit. *Where:*
  `internal/plan/leadwatch.go`.
- **A watcher repeating itself wakes no one.** A paragraph equal to the last one (or, first after a start, to the
  task's `last_line`) is dropped. *Sign:* a check that fails again on a new push goes unreported. *Do:* make each
  paragraph name what it is about (head commit, job link). *Where:* `internal/harness/watch.go`.
- **A watcher's paragraphs are cut by a silence, on the clock.** `Watch.Quiet` (50 ms in `fastWatch`) of silence ends
  a paragraph: two lines a fake prints 100 ms apart came as one paragraph on a busy macOS runner, its first line the
  task's `last_line`, so nothing changed (W270, `TestWatcherResumedSaysItOnce`, 1 failure in 41 macOS runs). *Sign:*
  a task "stays" on its old `last_line` until the test's timeout. *Do:* print two paragraphs of a fake at least
  300 ms apart. *Where:* `internal/harness/watch_test.go`.
- **The command line fills a field from one input only through a oneof of scalars.** A message member in that oneof
  silently breaks the command (help says "Expects an RFC 3339 time"); and any string field named `file`, `path`,
  `directory` (or `*_file`…) is made absolute from the caller's folder (W9). *Do:* add a scalar member with a
  validate pattern; check `djinn <cmd> --help` after adding a request field. *Where:* `ref` and `onMachine` in
  `internal/cli/args.go`.
- **A test that pushes must be a Go test.** In a worker, Bash refuses any command holding `git push`, and the
  worker's git config makes pushes from the project's repository and worktrees fail (W281); other repositories push
  fine. *Do:* prove push behaviour with a temporary repository in a Go test. *Where:* `internal/harness/guard.go`.
- **A Go build cache emptied under a run fails it with no failing test.** The machine's `~/.cache/go-build` is shared
  by every worker and grows to hundreds of GB; when it is emptied while `go test` or `go vet` runs, packages fail to
  build (W299: a red push check on feat/qol, no code at fault). *Sign:* `package runtime/pprof is not in std`,
  `could not import fmt (open …/go-build/…-d: no such file or directory)`, on standard or third-party packages.
  *Do:* `du -sh ~/.cache/go-build` (a few MB after a wipe), then `go vet -tags headless ./...` again once nothing
  deletes: green, the code is sound. Never empty the cache yourself: other workers build from it.
- **A cgo package breaks the lint of every worktree once the one that built it is gone.** Workers build with
  `-trimpath`, so worktrees share their Go build cache entries, but cgo's output there names its source by the absolute
  path of the worktree that built it (W1976). *Sign:* `can't run linter goanalysis_metalinter: … cabort.go: no such
  file or directory`, a path in another worktree, a rerun too. *Do:* put `#cgo CFLAGS: -I${SRCDIR}` in each file that
  imports `"C"`: the flag is in the cache's key, so each worktree gets its own entry. On a branch without it, `go build
  -a -tags headless` on the package named. *Where:* `TestCgoCachedPerFolder` in `cmd/djinn/guard_test.go`.

## Interface tests

- **A copy change breaks tests that quote it, HTML-escaped.** The screens tests (`tests/<component>.test.mjs`, on
  `tests/screens.mjs`) match rendered HTML, where an apostrophe is `&#x27;` (W457). *Do:* after editing
  `locales/en.json`, grep `e2e/`, `tests/` and Go tests for a fragment of the old text without its quote, and run
  `go tool task test-ui`.
- **A Node test runs an old bundle.** `tests/bundle.mjs` keeps each bundle under `node_modules/.cache/djinn-tests`
  with the size and time of every file it read, and builds again when one changed; a file changed by a tool that
  keeps both (a copy with its times) goes unseen (W318). *Do:* delete that folder. *Where:* `tests/bundle.mjs`.
- **A CSS rule no component uses fails `test-ui`.** "Classes no component uses: remove their rules"; lint and e2e
  pass regardless (W17). *Do:* drop a component's rules with the component. *Where:* `tests/styles.test.cjs`.
- **`node --test tests/data-store.test.mjs` never ends, silently.** A store retry loop that never stops keeps it
  alive: the fake server lacks some services. *Do:* a retry skips unimplemented calls and stops after the store's
  stop. *Where:* `src/data/store.ts`.

## End-to-end specs

- **A worker's specs share one djinn.** `e2e/global-setup.ts` starts one `djinn up --browser` per Playwright worker
  (three on a developer's machine, two on CI, W306, one on CI's Windows, W36); the specs spread over the workers, so
  which specs share a djinn, and in which order, changes from one run to the next. Specs leave wishes and terminals
  behind (W32). *Sign:* a spec passes alone and fails in the full run, or in one run out of three. *Do:* the fixture of `e2e/test.ts` names the
  test that left an active wish or an open question: fix that one. Reproduce with the spec before it on one worker
  (`npx playwright test --config e2e/playwright.config.ts --workers 1 e2e/decision-log.spec.ts e2e/<spec>`), and
  make the spec create its own state (`djinn wish make --json` through `bin/djinn-e2e`) and delete it before it
  ends. A spec that fails half way leaves its state too: `project-config` failed on Windows before it said no to its
  source, and the flying carpet of every later spec held an inbox line for it (W270). Fix the first red spec before
  the ones after it. A lead's state leaks too: `lead-message` expected "djinn lead resume" while an earlier spec's
  lead was still recorded (W246); `dropLead` (`e2e/lead.ts`) before and after.
- **Content that grows above a read item moves the scroll offset.** The browser keeps the item on screen
  (`overflow-anchor`), so `scrollTop` grows by what was added above: the inbox line of a project fetched its sentence
  after its first paint, and on Windows the longer sentence took a second line, 21 px (W270, `tilasms.spec.ts`). *Do:*
  render an item with its final text (`Project.first_fix`); to reproduce, delay the call with `page.route` and narrow
  the viewport until the text wraps.
- **A reload gets the last minute's show.** `ui.Service` replays the last `Present` (wish and terminal) to a window
  that starts watching within a minute; since W501 not one whose wish was deleted, but another spec's live wish
  still lands (W477). *Do:* `djinn open djinn://wish/<id>` before `page.goto`; to switch themes, set
  `localStorage djinn.theme` and `documentElement.dataset.theme` in one `page.evaluate` and await the
  `CSSTransition`s' `finished`, each with `.catch(() => {})`: a transition another one replaces is cancelled, its
  `finished` rejects, and the spec fails on "AbortError: The user aborted a request" (W263, `tilasms.spec.ts`). On a
  wrong page, read the error context's headings first ("Flight plan" has an attention bar and a Tasks tab too).
  *Where:* `replay` in `internal/ui/ui.go`.
- **Live comes before the wishes are loaded.** The status bar says Live once the watch answers; the store's `loaded`
  follows 30–200 ms later, and the main view is an empty `.wish-view[aria-busy]` until then (W496). *Do:* wait on
  the element you act on (`toBeVisible`, `toBeFocused`), never on Live; to catch a remount, record elements with a
  MutationObserver in `addInitScript`. *Where:* `src/wish-app.tsx`.
- **A loaded machine starves the page's first script.** Under a busy push check, the page sent its first call
  5.6 s after `goto` returned while the djinn answered in milliseconds, and the first Live wait of 6 s failed on
  "Reading your wishes…" (W440, `question-shortcuts.spec.ts`). *Spot:* in `djinn-logs/<n>/djinn.log`, no
  `GetEnvironment` until the deadline. *Do:* give the first wait after `goto` 15 s, as `azima-cli-worker.spec.ts`.
- **Playwright's trace makes the page look slow.** A trace that snapshots the DOM at every action took ~800 ms a step
  on a big diff, while the window rendered in ~230 ms (W8); the config keeps no DOM snapshot since W249. *Do:* measure
  a budget inside one `page.evaluate` (act and poll with `requestAnimationFrame` there); profile with a CDP session
  (`Profiler.start/stop`) before blaming the interface. *Where:* `e2e/diff-chunks.spec.ts`.
- **A transition holds while the page draws no frame.** A change of text size or theme starts CSS transitions (the
  sidebar's width eases in 180 ms); a reading taken before they end sees their start, and on a loaded machine Chromium
  drew no frame for over a second: text-size read a card laid out narrower, its buttons on two rows, 48 px taller
  (W212, W249). *Do:* await the page's `CSSTransition`s (`document.getAnimations()`, their `finished`) before a
  measure. *Where:* `choose` in `e2e/text-size.spec.ts`.
- **The terminal panel is empty before its tabs come.** It lists the shells djinn up keeps (`running`) after it
  draws: `if (await empty.isVisible()) click` raced a shell another test left, the button gone under the click
  (W249). *Do:* open a shell of your own (`.lead-terminal-tab-new`) and close it before a reload. *Where:*
  `e2e/theme.spec.ts`.
- **The terminal panel covers the lower half.** `page.mouse` does not scroll: `scrollIntoView` first, and drag
  across `getClientRects()` (a wrapped span's box centre falls between lines). For screenshots, set a tall viewport
  (1366x2400) or the shot is cut (W497).
- **The e2e djinn has no git identity.** `GIT_CONFIG_GLOBAL` points at a file without one, as on a CI runner (W5).
  *Sign:* a task's integration stays PENDING with "git has no identity". *Do:* a spec whose task Djinn merges sets
  `user.name`/`user.email` in its project repository. *Where:* `e2e/global-setup.ts`, `noIdentity` in
  `internal/harness/worktree.go`.
- **With no agent ready, the window opens on the Summoning Circle.** A CI runner has no claude, codex or agy; the
  developer's machine has one, so it never shows there (W487; a setup dialog until W578). *Sign:* the page a spec
  expects is not shown, the Circle is, on CI only.
  *Do:* a spec that starts its own `djinn up` passes `withAgents(process.env)`; reproduce with
  `env -i HOME=$(mktemp -d) PATH=<node, go, /usr/bin, /bin> PLAYWRIGHT_BROWSERS_PATH=~/.cache/ms-playwright npx playwright test …`.
  *Where:* `e2e/agents.ts`.
- **A time budget measures the machine as much as Djinn.** The cases tagged `@budget` (the Grimoire's scroll, a
  terminal key, a typed note, a diff's chunks) fail when other workers load the machine, whatever the change (W177,
  W181): the push check leaves them out. *Do:* run them on a quiet machine, `go tool task e2e -- --grep @budget`, or
  with their spec named; a red one that passes alone on a quiet machine was the load. Such a run holds the gate e2e
  of `.agents/djinn.yaml` alone: the workers' other end-to-end and test runs wait for it, and it waits for them.
- **A djinn under pressure starts no worker.** Over the notch's CPU or memory pressure, a djinn holds every new worker
  and gate ("the machine is under pressure" in the task's wait reason): the fake tasks of a spec stayed pending past
  its wait while other workers loaded the machine (W181). The e2e's djinns and `djinn up` in the Go tests read the
  machine calm (`machine.Calm`, `DJINN_TEST_MACHINE=calm` on a test build). *Do:* a spec or test that starts a djinn
  of its own keeps it; one that tests the pressure gives a fake reading instead.
- **Each step of a spec costs, a long spec passes its 30 s under load.** The trace kept a DOM snapshot before and
  after each action and assertion: the Grimoire's splash spec, ~95 steps on a document of ~10 000 elements, took
  ~70 ms a step quiet, 300-600 ms under other workers' load (W248). Since W249 the trace keeps none (a red test keeps its
  actions, screencast, screenshot and `error-context.md`), yet under a load of 40-60 a page load takes 5-7 s and a
  screenshot of a blurred dialog 8 s: the theme spec, one test for every screen, took 22-31 s with no trace at all.
  *Sign:* a timeout with no failed assertion, each step in the trace hundreds of ms. *Do:* one assertion over a list
  (`expect.poll` on a role locator's `allInnerTexts()`) rather than one per item, a test per screen, one load a test
  (the theme set by `addInitScript`, not a reload); measure with `--trace off` against the default.
- **Every spec after one point refuses: the specs' djinn ended.** `ERR_CONNECTION_REFUSED`, "djinn is not running
  … no …/server.addr": the djinn of that worker is gone, and each spec after it on the same worker fails (W248: a
  push check at 56a98a21, from the tilasms spec on). *Do:* read `test-results/e2e/djinn-logs/<worker>/` (`exit.txt`
  says when and how it ended; its `djinn.log` and `crash.txt`, which the teardown keeps).
- **A red part of `go tool task test` and the output of another.** The three parts run at once (`tools/testall`),
  each to `test-results/<part>.log`; a red part's log prints at the end, after the green ones', and the last line is
  `Failed: <parts>`. *Do:* read `test-results/test-go.log`, `test-ui.log` or `e2e.log` whole; the e2e's traces stay
  in `test-results/e2e/`.
- **Two Playwright runs in one worktree erase each other's traces.** `go tool task test` runs the e2e too; beside
  `go tool task e2e` (or a second agent in the same worktree) both write `test-results/`. *Sign:*
  `ENOENT … .playwright-artifacts-0/traces/*.trace`. *Do:* one run at a time.
- **The binary embeds `dist/`.** `go build ./cmd/djinn` serves whatever `dist/` holds: build the interface first
  (`go tool task ui`, which the tasks do), or the e2e binary serves a blank page.
- **A linked `node_modules` gets emptied.** In a scratch worktree, the tasks run `npm ci`, which empties a symlinked
  `node_modules` (yours) and installs a real one there (W29). *Do:* run `npm ci` in the scratch worktree itself (or
  `cp -al`), and count `ls node_modules | wc -l` in yours afterwards.

## Windows and macOS

- **Windows test time follows the processes a test spawns.** ~0.05 s a process on a normal runner, ~0.11 s on a slow
  one (runner speed varies 2x between runs), `sh` more; a test under 1 s on Linux can pass 15 s there (W523).
  *Do:* count them on Linux: build the test binary, run it under
  `strace -f -qq -e trace=execve -e signal=none -o out.s`, then `grep -c execve out.s`; cut spawns (`passMemo` keeps
  git answers for an integration pass). Mark tests that only check Djinn's logic portable (`testx.Portable`,
  [CONTRIBUTING.md](../CONTRIBUTING.md)).
- **`fstest.TestFS` on `os.DirFS` checks the disk, not your `fs.FS`.** On the Windows runner a folder's listing says
  size 0 and its `Stat` 4096 (`docs/site/fonts`, `pages`): `TestFS` failed there only (W270). *Do:* test an `fs.FS`
  wrapper on the files read into an `fstest.MapFS`, as Djinn embeds them (`embedded` in `internal/docsite`).
- **A file without build tag may use helpers that do not build on Windows.** `prompt_test.go` used helpers of a
  `//go:build !windows` test file: the Windows test package did not compile, Linux and the lint saw nothing (W484).
  *Do:* after a merge or a test move, run `GOOS=windows go vet -tags headless ./...` and
  `GOOS=darwin go vet -tags headless ./...` (without `headless`, darwin fails in Wails' cgo: only macOS CI proves
  the window build).
- **On macOS a priority set after `Start` can be lost.** `/bin/sh` execs at once and xnu's exec copies the process
  while `setpriority` lands: the child kept the parent's nice (macOS CI, Linux cannot reproduce it). *Do:* set a
  child's priority before exec (`nice -n`, `lowCommand`); never combine `nice` with a `setpriority` on the same
  process. *Where:* `internal/harness/process_unix.go`.
- **On macOS `t.TempDir()` is not the path Djinn stores.** It gives `/var/folders/…`, a link to `/private/var/…`;
  on Windows CI it gives `C:\Users\RUNNER~1\…`, a short name. A project's folder is stored with its links resolved
  (`ProjectService.Add`), and a shell that finds `$PWD` wrong prints the resolved path from `pwd` (W159: a test
  compared a notice's file to the raw temporary folder; a serve's `pwd` printed `/private/var` until `startCommand`
  set `PWD`; W208: git names a worktree by its resolved path; an e2e spec's `realpathSync` keeps `RUNNER~1` where
  Djinn stores `runneradmin`; W270: `project-config.spec.ts` made the same mistake after W208's fix; W495: a command given its own `Env` keeps Djinn's `PWD`, exec sets it only when `Env` is nil: set `PWD` beside `Dir`). *Sign:* passes on Linux, fails on macOS and Windows with the same path written two
  ways. *Do:* compare to `project.GetDirectory()`, or the path Djinn gave; resolve a folder you make with
  `filepath.EvalSymlinks`; to reproduce on Linux, set `TMPDIR` to a symbolic link (only `/private/` gets the macOS
  treatment in `aliases`). In e2e, never put a path in a CSS attribute selector: a Windows path's backslashes are CSS
  escapes (`\A` is a newline), it never matches; use `getByTitle(…, { exact: true })`. *Where:*
  `internal/plan/plan.go`, `internal/plan/exchange.go`.
- **On macOS a login shell puts the system's folders first.** `/etc/profile` runs `path_helper`, which moves the PATH
  it was given after `/etc/paths` and `/etc/paths.d` (Homebrew's `/opt/homebrew/bin`). A lead's terminal is a login
  shell there (`terminal.Shell`): a test's fake claude, first on the PATH, lost to the developer's real one, whose
  trust prompt the test waited on. *Sign:* a lead or terminal test shows Claude Code's "Accessing workspace" on a Mac
  with claude installed. *Do:* a test build turns `terminal.LoginShell` off (`up.go`, `cmd/djinn` `TestMain`); a test
  that needs no agent of the machine checks it is not found before it runs (`TestExtendPath`).
- **The developer's git and home leak into a test.** `init.defaultBranch = main` made `git init` give a `main` a test
  then created (`testx.HideGitIdentity` sets `master`, git's default, as CI has it); the e2e djinn wrote a shared
  wish to `~/Downloads`, which macOS guards with a prompt at each new build (`global-setup.ts` gives it a home of its
  own).

## Processes

- **A glibc abort under djinn.desktop is not always djinn up's.** The journal names the stream (`djinn.desktop`) and
  the process that wrote the line: on 27/11, 08/12 and 09/12 the "corrupted double-linked list" came from the window's
  `WebKitWebProcess`, a child in the same scope, and apport logged it (`/var/log/apport.log`: "called for global pid").
  *Sign:* the pid in `djinn.desktop[<pid>]` is not the one in `djinn up starts pid=` (`logs/run.json` since W1817).
  *Do:* read `crash-<time>.txt` of that stop, whose journal lines keep each pid, and the core kept in `cores/`; check
  `_COMM` with `journalctl -o json`. *Where:* `internal/crashdump`.
- **A process just started reads 0 memory.** `/proc/<pid>/stat` rss is 0 right after `Start` about half the time
  (kernel 6.8), and always for a child stopped at exec with `SysProcAttr{Ptrace: true}` (a deterministic way to
  reproduce it; needs `runtime.LockOSThread`). `ReadWorker` returns an empty `Group` then (W537). *Do:* loop over
  fresh processes to reproduce races: `-count=N` in one process hides them behind the 1 s listing cache. *Where:*
  `internal/machine/group.go`.
- **A process a loop starts again is not always there.** A worker's tree counted from its cgroup (`cgroup.procs`) holds
  a `sleep 0.05` of a shell loop only between its starts: one reading in a few fell between two and counted 2 processes
  of 3 (W212); reading for 300 ms fails every time. *Do:* count a process that lasts (a long `sleep` started once).
  *Where:* `TestScopeTakesTheTree`.
- **A `djinn-sentinel` shell per running harness is expected.** Since W514 Djinn records each child under
  `$DJINN_HOME/run/`, stops a dead djinn's leftovers at start, and a `/bin/sh … djinn-sentinel` kills the groups
  when Djinn dies: it is not an orphan. *Where:* `internal/harness/orphans_unix.go`.
- **What a worker starts dies with it.** Since W68 the end of any process Djinn starts (a worker, each run of a
  watcher's command) stops what it left: its group, its scope's cgroup, and every process whose environment holds its
  `DJINN_MARK` (a `setsid` daemon). A test or a watcher that expects a background process to outlive its command
  fails: nothing may outlive it until `djinn serve` (W63) lands. On Linux the process stays a zombie (waitid
  WNOWAIT) until its leftovers are gone, so its group ID cannot be reused meanwhile. *Where:* `internal/harness/process_unix.go` (stopLeft), `orphans_linux.go` (procsOf).
- **A git that changes a repository must not stop half way.** A stop cancels the harness's context; a git killed
  mid-reset left its `index.lock` and every later reset there failed, and `moveBranch` moved a branch but not the
  checkout that follows it (W52). Since W84 `gitx.Command` stops git with SIGTERM (SIGKILL `WaitDelay` later), and
  steps that change a repository (merge and its abort, reset, worktree add, a branch move and its put back) run under
  `gitx.Uncut`, `Finish` at most past the stop. *Do:* wrap a new sequence of changing gits in `Uncut`, after checking
  `ctx.Err()`; reads stay cancellable. To hold a git mid-checkout in a test, `testx.HoldCheckout`. *Where:*
  `internal/gitx/gitx.go`, `internal/harness/locks.go`, `internal/harness/cut.go` (what the restart line says the stop
  cut).
- **Finding a freeze in a goroutine dump.** `djinn debug dump` (or `kill -USR2` on djinn up, found by its socket,
  not `pgrep`: from the desktop menu it runs as `djinn open`) writes the goroutines to the log folder. Every waiter
  shows `lockSlow(0xADDR)`; ADDR minus the base address of a `Harness` method's receiver is the field offset, which
  names the mutex. No holder outside `Lock` means a self-deadlock: a stack where one function appears twice on its
  way to `Lock`. `logx.Lock` logs "lock waited" for the scheduler's lock. *Where:* `cmd/djinn/debug.go`,
  `internal/logx/logx.go`.
- **A Djinn a worker starts under wine, in a container or over ssh takes the real data folder.** It inherits the
  worker's `DJINN_HOME`; wine reads `/home/...` as `Z:\home\...`, the person's folder. W80's `wine64 djinn.exe up`
  could not reach the Unix socket, took the folder for dead, rewrote `server.addr` and ran an unclean start beside the
  live Djinn (W83). Since W86 `djinn up` holds `djinn.lock` in its data folder (fcntl OFD lock, `LockFileEx` on
  Windows: wine maps it onto fcntl, never onto flock) and a second one ends before it writes. *Do:* give any Djinn you
  start a `DJINN_HOME` under `$DJINN_SCRATCH` (`Z:$DJINN_SCRATCH/...` under wine), and `env -u DJINN_HOME -u
  DJINN_WORKER_TOKEN -u DJINN_TASK_ID` around it. *Sign:* "another djinn up holds the data folder". *Where:*
  `internal/lockx`, `cmd/djinn/up.go`.
- **Profile a copy, never the real data.** `djinn up --pprof` (or `DJINN_PPROF=on`) serves `/debug/pprof/`. Copy the
  database with sqlite's backup API, not `cp` (WAL); in the copy, set every project `Git=false` and point its
  `Directory` at a missing folder (Git=false alone still let the push checks make a worktree in the real repository,
  W504); run with its own `DJINN_HOME`, a fake agent first on `PATH` and `DJINN_QUESTION_WORKERS=off`.

## Agents' permissions

- **Claude refuses a `#` line inside a quoted argument, whatever Djinn allows.** Claude Code's "newline-hash" check
  refuses a Bash call where an argument holds a newline then `#`, indented or not; in `dontAsk` it reads "Permission
  to use Bash has been denied because Claude Code is running in don't ask mode", as a missing rule does, while
  `commandAllowed` says yes. A question's shape puts a `# …` comment above each command: W80 of wish Dew 13 oct could
  not revise Q32 (W153). *Do:* pass multi-line text through a file the agent writes (an investigator's
  `--context-file`, `questionContextFile`); try a rule for real with `claude -p --permission-mode dontAsk --settings
  …`, a fake `djinn` first on `PATH`, a scratch folder and Haiku: about a cent. A prompt written for another agent
  keeps saying `--context` when Claude takes its place: the fallback from Antigravity rewrites it (`withContextFile`,
  W5). *Where:* `internal/harness/question.go`, `internal/harness/question_context_test.go`.

## Store and sqlite

- **`Put` without `Journal` stores nothing.** `store.Tx` refuses a `Put` before `tx.Journal`: an ignored error there
  means nothing was written. *Where:* `internal/store`.
- **A request message outlives its RPC.** A wish export carries its journal, each request packed in an `Any`: a JSON
  export opens only when every packed type is still in the registry (`unable to resolve`), and re-exporting as JSON an
  imported wish fails the same way. Binary hides it. *Do:* when an RPC goes, keep its request message without the
  rpc (`QuestionServiceLaterRequest`, W1479). *Where:* `decode` in `internal/plan/exchange.go`,
  `TestImportOldJSONExport`.
- **A gate event written past `putEvents` is not counted.** A task's gate wait is the `GateWait` kept beside it,
  counted as `putEvents` writes each gate event (`plan.CountGate`); a task list never reads the events again (W283).
  *Sign:* a task's waiting gate stays short of its gate events, or a test's gate events written with `tx.Put` count
  only until its first fill. *Do:* write a task's events through `putEvents`, or call `plan.CountGate` before the
  `Put`; delete the `GateWait` with its task. *Where:* `internal/plan/times.go`, `internal/harness/harness.go`.
  The same holds for a prompt event: its task's `PromptSize`, the length of its first prompt that QueryService's
  `prompt::size` reads, is kept by `plan.CountPrompt` in `putEvents` (W616). *Where:* `internal/plan/prompt_size.go`.
- **The `(task_id, seq)` index of the events is partial.** It holds `seq <> 0` only, which SQLite cannot prove from a
  bound `seq > ?`: a `store.ListAfter` on a task's events walks every event of the task and reads each payload. To
  read a task's first events, `store.Oldest` walks the `task_id` index in rowid order and stops when asked: the prompt
  sizes of 2,673 tasks read in 0.3 s, against 8.8 s by `ListAfter` (W616). *Where:* `internal/store`.
- **A subset's index needs its own WHERE, word for word.** A `(djinn.v1.subset)` option (TaskEvent's `prompt`) makes a
  partial index on the bytes that encode a field's value in the payload, `instr(payload, X'2001') > 0`: SQLite uses it
  only for a query that holds that very text, never a bound parameter, and without `ANALYZE` it may still prefer the
  `task_id` index. Read a subset with `store.InSubset`, which writes both and drops the rows whose text only holds the
  bytes; `store.ListAfter` with `Contains` walks every event of each task (W123). Adding a subset builds its index at
  the next `djinn up`, reading the whole table once: 1 to 2 s for 224 MB of events, logged as `database index built`.
  *Where:* `internal/store/table.go`.
- **Read the real database read-only.** No `sqlite3` on the machine: a throwaway Go program with `modernc.org/sqlite`
  and `file:<path>?mode=ro`, decoding payloads with `gen/go/plan/v1`. The `command` table (the journal: seq, actor,
  at, method, request) tells a freeze (calls journaled, follow-ups missing) from a crash (`harness/recover` at the
  restart, runs `interrupted`) (W536).

## The window

- **A window key binding on macOS reads the key's place, not its letter.** Wails names a press there by the key code
  of a US keyboard: on a French one, Cmd+A is the key in Q's place, and the window's `CmdOrCtrl+q` quit Djinn where a
  field should select all (W2). *Do:* bind nothing in the window on macOS; put the shortcut in the application menu,
  which AppKit matches on what the layout types. *Where:* `cmd/djinn/window_keys.go`.
- **A Get read beside a Watch that sends only changes.** The server's stream sends what changed since its own last
  message, within a beat: a value set and set back inside the beat sends nothing. A Get answered meanwhile shows the
  value in between, and kept, it stays on screen: the load gauge showed minimal for good while the notch was medium
  again (W248, operating-load.spec in a full e2e run only). *Do:* once the stream has spoken, drop a Get answered
  after it. *Where:* `LoadManager.start` in `src/operating-load.tsx`.
- **Chromium hides WebKit bugs.** The window is WebKitGTK on Linux (`wails://localhost`); Playwright here runs
  Chromium. WebKit reads CSP `'self'` in a sandboxed frame as the opaque origin: tilasms rendered in Chromium, not in
  the window, until the server's origin was named (W188). *Do:* probe the real engine with `python3 -I`, `gi`
  WebKit2 4.0 in a `Gtk.OffscreenWindow`, `register_uri_scheme("wails", …)` serving the CSP header, console messages
  to stdout, `get_snapshot`. For the native window itself, a throwaway test in `e2e/native`
  (`go tool task e2e-native -- -run TestX -v`). *Where:* `tilasmPolicy` in `internal/plan/tilasm_files.go`.
- **WebKitGTK plays no media of a custom scheme.** An `<audio>` or `new Audio()` at `wails://` fails at once with the
  error 4 (`MEDIA_ERR_SRC_NOT_SUPPORTED`, `play()` refused "NotSupportedError"), whatever the format, the type or the
  ranges: GStreamer's `isProtocolAllowed` refuses the scheme, and allowed (`WEBKIT_GST_ALLOWED_URI_PROTOCOLS=wails`), it
  has no source for it ("No URI handler implemented for wails"). The same file plays at http:// and as data: (W1554). *Sign:*
  `GST_DEBUG=webkitcommon:7` prints "Requested protocol: wails (allowed: no)". *Where:* the window frames each tilasm
  from its own loopback server on Linux (`server.TilasmFrames`, `framesFrom` in `cmd/djinn/window_frames.go`);
  `TestNativeTilasmSound` plays one in the window.
- **Some animations burn a core in WebKit.** At 4K, an infinite `box-shadow` animation cost ~40 % of a core, the same
  pulse by `transform`/`opacity` ~0; SVG child animations are not composited (~40 %) (W513). *Do:* animate
  `transform` and `opacity` only; measure in WebKit, not Chromium.
- **A read the network cuts throws at the page.** Chromium aborts every request in flight when a network interface
  comes or goes (Docker adds veths): "[unknown] Failed to fetch". A `void store.read…()` that rejects becomes a page
  error, which a spec that counts them reports (W7, W249). *Do:* a store read catches its failure and reads again
  after `retry`, as `readPrompt` does; test it with a fake call that throws once.
- **A store read that never returns freezes the window's writes.** Each write ends with `store.changed`, which reads
  `WishService/List` and `LeadService/Get` right after. *Sign:* in `djinn.log`, writes with no `WishService/List`
  after them for minutes: `flush()` waits behind a hung read. Every read has a 30 s `timeoutMs` since W543. *Where:*
  `src/data/store.ts`.
- **A full re-read of tasks drops the pages loaded later.** A reconnect, or a change without an entity, puts a wish's
  tasks back to the first page of 50, dropping what `loadMore` loaded. *Where:* `src/data/store.ts`.
- **The window approves nothing.** Its mark buttons toggle only the read mark; `MARK_KIND_APPROVED` reaches
  `MarkService.Put` only from `djinn mark put`. *Do:* test an approval through `MarkService`, not an e2e click.
  *Where:* `src/marks.tsx`.
- **The window's web process dies.** Causes seen: an i915 GPU hang and chip reset (W353; `journalctl -k | grep -E 'GPU
  HANG|Resetting chip|context reset'`) or a web process that dies mid-session (W366). On Linux, `internal/window`
  watches WebKit's `web-process-terminated` signal (W354, W416): when the web process ends, it logs "window: the page's
  web process ended" with `loads` (the load events since the last rescue), `web_processes` (pid, state, RSS, CPU over
  500 ms) and the kernel's GPU hang lines, tells it on djinn up's output and in a notification ("Djinn's window lost
  its page"), loads the page again once (`SetURL`), then opens a new view once if the web process ends again; the new
  view is in software rendering (`WebviewGpuPolicyNever`) only after a GPU hang. Every start logs "window: load"
  (started, redirected, committed, finished, failed) and WebKit writes the page's console ("CONSOLE …") on djinn up's
  output: console.log when started in the background, the journal when started from the desktop. *Trap:*
  `WEBKIT_DISABLE_DMABUF_RENDERER` is read once per process, at the first view: set later, a new view still draws on
  the GPU (W354 probe), so only the hardware acceleration policy changes it in process. Never persist the fallback:
  the next start draws on the GPU (Q89). *Test:* `go tool task e2e-native -- -run TestNativeWebProcessEnds -v`
  (unsets the `WEBKIT_*` variables a hand-started Djinn passes to its workers and SIGKILLs its own window's web
  process). The view's signals and settings need our own cgo (`cmd/djinn/webprocess_gtk3*.go`, gtk3 tag, the gtk+-3.0
  and webkit2gtk-4.1 Wails needs already, a no-op twin elsewhere): Wails exposes neither, and WebKitWebView's
  `settings` property is not readable (use `webkit_web_view_get_settings`). Keep the C callbacks short and their panics
  recovered: a panic cannot unwind through C. *Where:* `internal/window`, `openWindow` in `cmd/djinn/window.go`.
- **The window stays on its loader.** The page loads (`window: load` finished), then its web process stays alive and
  idle (~178 MB, 2-3 % CPU) and never calls the server: 85 s at an install restart (W172), the black window of W373
  before the loader (W395). *Sign:* no `msg=call` from the window in `djinn.log` after "window: load" finished; a
  command line call still answers. Cause unknown. Since W181, `internal/window` counts the page's Connect calls through
  the window's handler (`Watch.Handler`): no call `window.Silence` (**3 s**, decision Q111) after the load finished of
  a committed document logs "window: the page is silent" with `probe` (WebKit's `evaluate_javascript` answered within
  2 s or not: `ready`, `splash`, `root` children, `entry` attached by boot.js or not, `scripts`), `loads` and
  `web_processes`, now with each process's threads (main thread and counts by state and wchan), then reloads the page
  once per djinn up ("window: the page loads again" `silent=true`). No notification, no output line: W354's warning
  was removed by W416 for its false positives (Q108); a false one now costs a reload. A healthy page calls 0.24-0.43 s
  after load finished (W181, load 8). *Read the probe:* no answer, the JS thread is stuck; `entry` "not attached",
  boot.js never ran; attached with `root` 0, the bundle has not run or is stuck before its first call; a main thread
  R, the web process computes. The resource timing lists nothing loaded from `wails://`: no pending loads in the
  probe. *Test:* `go tool task e2e-native -- -run TestNativeRelaunch -v` (`DJINN_WINDOW_SILENCE=1ms`, test builds
  only). *Where:* `internal/window/window.go`, `evaluateJS` in `cmd/djinn/webprocess_gtk3.go`.
- **Why djinn up stopped.** The "shutdown begins" line names the first source (Q84): Ctrl+Q, the tray, SIGINT,
  SIGTERM, "restart: an install from the window", "restart: a restart on a newer Djinn from the command line (djinn
  update)", or "the window ended" when Wails returned by itself. A new way to stop names itself through
  `stopContext`'s stop (`cmd/djinn/stop.go`); "unknown" means one does not.
- **Screen grabs of the native window are blank.** `xwd` reads an empty surface from WebKitGTK's GPU compositing:
  run djinn with `WEBKIT_DISABLE_COMPOSITING_MODE=1`. Setting `HTTP_PROXY` keeps the window from reaching Live (use
  `HTTPS_PROXY=http://127.0.0.1:9` to block GitHub instead).

## Releases

- **Publishing a release with a new tag fires two runs.** GitHub sends `release: published` and a push of the tag;
  `release.yml` has a concurrency group per tag and skips a release whose assets already hold `SHA256SUMS`.
- **A tag cut from main has no `dist/`.** `go install …@vX.Y.Z` then fails (`pattern all:dist: no matching files
  found`). *Do:* `go tool task release VERSION=…` and push its tag: it carries `dist/`.
- **A release page renders every newline.** `docs/releases/*.md` keep one line per paragraph; `TestReleaseNotes`
  (`tools/releasepack`) checks their shape.
- **Proving an update without GitHub.** `scripts/install.sh` installs from `DJINN_RELEASES=file://<dir>`; build an
  older binary with `-X main.version=v0.0.0-alpha -X main.releaseAPI=<fake>` and serve a fake
  `/repos/…/releases`; `djinn update` needs a running djinn, and `--yes` outside a terminal.
