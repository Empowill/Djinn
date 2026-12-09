# AGENTS.md

Instructions for any coding agent working on Djinn. `CLAUDE.md` only imports this file: write
shared rules here.

## What Djinn is
One Go command, `djinn`: a native window (Wails v3) embedding the React interface, a local
server, and a command line that agents use to drive a wish.

## Read [`CONTRIBUTING.md`](CONTRIBUTING.md) first
It is the one home of the project's shape (the lamp and the smoke), its technical directions,
its commands and its license rules. They bind agents as much as people; this file does not
repeat them.

## For agents
- **Run the tasks, not the tools.** `go tool task test`, `go tool task gen`, `go tool task e2e`,
  `go tool task build`: they set the tags and the order.
- **Run Djinn's commit checks, then commit your work, before you end.** [`.agents/djinn.yaml`](.agents/djinn.yaml)
  names them: the lint before Djinn merges your work (`djinn gate run lint -- go tool task lint`), the tests before it
  pushes. Commit in the repository's style and leave nothing not committed: Djinn commits nothing for you.
- **A story that touches the window** (interface under the UI folder, the stream it reads, the server calls it makes)
  runs this spec before it ends (`go tool task e2e -- e2e/wish-render.spec.ts`); other stories do not.
- **A change to what Djinn does updates its documentation in the same change**: a feature, a concept, a screen, a
  command, a behaviour. Rewrite its chapter or card in the documentation site (`docs/site/index.html`); a new concept
  gets its card. The Command line tab reads the command tree: keep a proto comment or a `cli.Builtins` entry true.
- **Ask Greptile for a review once its threads are settled, never at each push**: it is paid. The loop (read its
  note on the head, fix or refute each thread, answer, resolve, three cycles at most) lives in the
  [Greptile section of `babysit-pr`](.agents/skills/babysit-pr/SKILL.md#greptile).
- **Read [`docs/pitfalls.md`](docs/pitfalls.md) before you chase a failure**: the code's known traps, how to spot them.
- **Any Djinn you start gets its own `DJINN_HOME` in `$DJINN_SCRATCH`**, under wine, in a container or over ssh too,
  set on its command line (`Z:` before the path under wine): it inherits yours otherwise, the person's real data folder
  (W80; see the pitfall on a Djinn started under wine in [`docs/pitfalls.md`](docs/pitfalls.md)).
- **Write tests by the rules in [`CONTRIBUTING.md`](CONTRIBUTING.md#writing-tests).** Never call a paid model in a
  test: record a stream instead (`docs/providers.md`).
- **A license check comes before any reuse** of third-party code: see the license section of
  `CONTRIBUTING.md`, and name every new dependency in your change description.
- **What you add to a wish's plan is smoke** unless the code computes on it: write a block, do
  not add a field.
- **A migration of the local settings is the last resort**, after proto versioning, and only for a measured cost: it
  runs at `djinn up`, is recorded in `settings.json`, is idempotent, and never fails the start. Read
  [`docs/migrations.md`](docs/migrations.md) before you add one.
- **Locate symbols and lines with `rg -n` or `grep -n` before reading a file.** Never page through a file with
  `view_file` 800 lines at a time: pass `StartLine` and `EndLine` (`<= 200` lines) around the match so the context
  stays below compaction.

## Interface
- Rounded elements use a uniform border on all sides, or no border. Never combine a rounded card with a
  one-sided border or a thicker accent border on one side. Straight separators belong on square elements.
- A list being read never moves under the reader: new items append below the older ones, a revision keeps an item's
  place, and the scroll stays anchored on what is on screen (`src/scroll-anchor.ts`).
- A field the developer types free text in is a `TextField` or a `TextLine` (`src/text-field.tsx`), never a controlled
  `<textarea>` or `<input>`: a key renders nothing around it (W526). Its owner keeps the text in `useTyped`, or a store
  of its own, renders only on what it shows of it (a shape), and reads the text now with `read()` in a handler.
