# crashdump

What a `djinn up` leaves behind so that the next start can tell what ended it, when it stopped without a clean stop
and Go itself had nothing to say.

## Why

Go writes its own report of a panic or a fatal error into `logs/crash.txt` (`logx`, `debug.SetCrashOutput`). A crash
in C code escapes it in part: on 27/11, 08/12 and 09/12 a glibc abort ("corrupted double-linked list", a corrupted C
heap) ended `djinn up` and its window. There was no core, Go's crash file said little or nothing, and the only trace was
a line in the user journal. The abort came from the window's `WebKitWebProcess`, a child of `djinn up` in the same
systemd scope (W1817, tilasm L162).

## What it does

At each start, `djinn up` (`cmd/djinn/up.go`):

1. `ConsoleOffset`: before it writes anything, notes where its output starts in `logs/console.log`, when its standard
   error is that file (a Djinn started in the background), and the file's id (inode on Unix, file index on Windows)
   to find it again once a later start rolled it over.
2. `NoteRun`: writes `logs/run.json`: its pid, its start, its systemd unit, that offset and file id.
3. `ArmCores` (Linux): raises the soft core limit to 2 GB (within the hard limit), inherited by what it starts (the
   web process), and sets Go's traceback to `crash`, so a fatal signal is raised again and writes a core instead of
   exiting 2.

At the next start, when the last one did not stop cleanly (its address file is still there):

1. `Read`, before `logx.Start` renames the crash file:
   - takes the last 40 lines of the last run's standard error, from `logs/console.log` past its offset, or else from
     the journal (`journalctl`, under its unit when it is Djinn's own, else under its pid), and drops the copy of Go's
     report that the runtime also wrote there;
   - looks for its core, or its web process's: in apport's folders (`/var/lib/apport/coredump`, and the
     `WebKitWebProcess` report in `/var/crash`), or in the folder an absolute `core_pattern` names. A core belongs to
     the run when its `NT_PRPSINFO` note (or the report's `ProcStatus`) names the run's pid as its process or its parent;
   - appends to `logs/crash.txt`, after Go's report when there is one (its time kept), or writes it: the pid, the
     start, the last line, the lines of standard error and where they came from, the core or why there is none.
2. `KeepCore`, in the background once the log is open: copies that core, once its size is steady, to `cores/` in the
   data folder, and removes the one kept before. When no core was there yet but one may still come (the core pattern's
   program writes it after the start looked), it looks again every 2 s for one minute and names it in the crash file.

`logx.Start` then renames `crash.txt` to `crash-<time>.txt`, as for any crash.

| Written | Where | Kept |
|---|---|---|
| `run.json` | `logs/` | rewritten at each start |
| `crash.txt` then `crash-<time>.txt` | `logs/` | the latest 5 (`logx.CrashesKept`) |
| the core | `cores/` | the latest one; a backup leaves the folder out |

## Per system

| System | Standard error | Core |
|---|---|---|
| Linux | console log, else the journal | asked (`ArmCores`); found with apport or an absolute `core_pattern` |
| macOS | console log only | never asked: a macOS core is the size of the address space, several GB |
| Windows | console log only | never asked |

## Limits

- **systemd-coredump** keeps the core itself: the crash file says how to get it (`coredumpctl list --since=…`), no copy.
- **A relative `core_pattern`** (`core`, the kernel's default) would write the core into the folder the process ran
  in, a worker's worktree: `ArmCores` sets the core limit to 0 instead, and no core is written.
- **A core whose process is not the run's nor its child is ignored.** Under `bwrap` or another pid namespace, the pid in
  the core may not be the one `run.json` holds, and the core is not taken.
- **A Djinn started in a terminal** writes its standard error to the terminal, not to the console log: the crash file
  gets what the journal kept under its pid, which may be none of it.
- **One core is kept**, the latest; apport itself keeps the latest 5 per user in its folder.
- The search reads only cores written since the run started, and readable by the user.

## Tests

- `crashdump_linux_test.go`, `TestAbortInC`: the test binary starts itself as a child that does what `djinn up` does
  at its start, then calls `abort(3)` from C (`internal/testx/cabort`). The test checks that `crash.txt` holds Go's
  report and trace, the abort line and not an older run's line, and, when the kernel dumped a core, that it is found
  and copied whole. It runs on Linux only; on a machine whose core pattern forbids a core, it checks the crash file says
  why.
- `cmd/djinn/up_abort_linux_test.go`, `TestUpAbortLeavesItsStderrAndCore`: the same through a whole `djinn up` and
  the start that follows.
- Not covered by a test: macOS and Windows (no core, only the console log), and the window's web process under
  `bwrap`.
