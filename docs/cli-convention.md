# The command line convention

Every command of `djinn` comes from a proto in `api/`. The command line reads request messages
by convention, at runtime, through `protoreflect`; an optional positional annotation preserves arguments
when a field becomes optional. Adding a public method to a service adds a command, with its help, its
arguments and their validation.

## Commands

- Only methods marked `option (djinn.v1.visibility) = VISIBILITY_PUBLIC` become commands. Unmarked and
  `VISIBILITY_INTERNAL` methods (the window's `UiService`) never do.
- The command is the service name without `Service`, then the method, both in kebab-case:
  `QuestionService.Answer` is `djinn question answer`.
- A service may name another word for its command, `option (djinn.v1.alias) = "talisman"`: `djinn talisman list` is
  `djinn tilasm list`. An alias answers in full, even where it is a prefix of several commands (`djinn q` is
  `djinn question`, beside `djinn query`), or by a prefix no command's own name takes (`djinn t` stays ambiguous); the
  help and the documentation list it, and MCP knows the command's own name only.
- A unique prefix is enough: `djinn q answer`, `djinn pr l`. An ambiguous one is an error that lists the
  candidates (`djinn question a` matches `ask` and `answer`).
- `djinn version` prints the version.
- A method marked `option (djinn.v1.autostart) = true` starts `djinn up` in the background when no djinn
  answers (no address file, or an address nothing answers any more), waits for it, then calls it: `djinn lead
  resume` and `djinn lead set`. The background djinn is detached from the terminal, writes its output to
  `logs/console.log` in the data directory, and the command prints its PID. `--addr` or `$DJINN_ADDR` turns this off. The other
  methods fail with a hint to run `djinn up`.

## Reads and writes

Every public method that answers once says what it changes, in its proto:

- `option idempotency_level = NO_SIDE_EFFECTS;` when it only reads: the lists, `task get`, `machine show`,
  `wish brief`.
- `option (djinn.v1.writes) = WRITES_CHANGE;` when it adds or changes something, in Djinn or on the machine.
- `option (djinn.v1.writes) = WRITES_DELETE;` when it deletes something, or may overwrite a file it is given:
  `task delete`, `task clean` (a worktree), `task clean-finished` (the worktrees of every wish), `block delete`, `skill unsummon`, `wish export` and `wish render`
  (`--file`).

`TestEveryMethodSaysWhatItChanges` fails on a method that says neither, or both. The streams (`gate hold`, `wish
watch`, `task watch`) are not classified: they are neither tools nor GETs. A read is served as a `GET` of the
Connect protocol too, the request in the query: `GET /plan.v1.ProjectService/List?encoding=json&message=%7B%7D`.
connect-go does it from the option; a write answers a `GET` with 405.

## Arguments

The arguments are the fields of the request.

| Field                                       | On the command line                                      |
| ------------------------------------------- | -------------------------------------------------------- |
| `(buf.validate.field).required = true`      | Positional, in field-number order: `<question> <choice>` |
| `(djinn.v1.positional) = true`               | Optional positional: `[<title>]`                         |
| any other field                             | `--kebab-case value` or `--kebab-case=value`             |
| `bool`                                      | `--open`, without a value (`--open=false` also works)    |
| `repeated`                                  | A repeatable flag: `--options a --options b`             |
| enum                                        | The value without its type prefix, any case: `b`, `B`; `yes` and `no` also in the user's language |
| `google.protobuf.Timestamp`                 | RFC 3339: `2026-10-07T09:00:00Z`                         |
| a message holding only a `oneof` of scalars | One input, stored in the first member whose rules pass   |
| a message of a required string, then a repeated string | One input `key=a,b`: `--also W6=W5,W3`; `W7=` for an empty list |
| a message with a text form (`textForms` in `internal/cli`) | One input the command line reads into the message itself, asking the server what it needs: `--filter status=running` |
| `string directory` or `*_directory`         | A folder: a relative path is made absolute, from the current directory, before sending |
| `string file` or `*_file`                   | A file, made absolute the same way: the server reads or writes it on this machine |
| `string path` or `*_path`                   | A folder or a file, made absolute the same way: `djinn tilasm put` takes either |

A pair is how `djinn task depend --also` sets several tasks in one call: `TaskAfter` has `task` (required) then
`after`, so `W6=W5,W3` fills both. In MCP it is a string read the same way.

A field marked `(djinn.v1.env) = "DJINN_TASK_ID"` or `"DJINN_LEAD"` takes that environment variable when the command line,
or a tool call of `djinn mcp`, leaves it empty: Djinn sets `$DJINN_TASK_ID` for every worker and `$DJINN_LEAD` for the
lead's terminal, so commands name the caller by themselves. A value given wins. The help says it, from the field's comment.
The option may name several variables, separated by spaces: the first one set wins. `djinn lead watch` names its session
by `"CLAUDE_CODE_SESSION_ID CODEX_THREAD_ID ANTIGRAVITY_CONVERSATION_ID"`, the variable each agent sets for its commands.

A text form keeps a typed request typed: the server never reads the text. `djinn query query --filter status=running`
reads the collection's schema first, once per command, to type the filter by its ref (`internal/querytext`), then sends
the typed message; a text that does not read fails before the query, as a usage error.

A field marked `(djinn.v1.client_default) = "text"` takes that value when the command line, or a tool call of
`djinn mcp`, leaves it empty, where the server reads it empty as another: `djinn query query` asks a text table, where
the API's default is Arrow. A value given wins.

A field marked `(djinn.v1.positional) = true` keeps its positional spelling even when validation allows
it to be omitted; the help displays it in brackets. For example, `djinn wish make "Short title"` keeps its
existing spelling, while `djinn wish make --prompt "The complete request"` creates a wish whose lead will write the title.
Such a field answers to its flag too: `djinn wish add-project <wish> djinn` and `djinn wish add-project <wish>
--project-id djinn` are the same call (W481). A required field is positional only. MCP and
OpenAPI mark only fields whose validation requires a value as required; positional spelling alone does not.

The `oneof` rule is how a question is named by its code or its identifier: `QuestionRef` has `code` (pattern
`^Q([0-9]{2,5}|100000)$`) then `id` (a UUID), so `Q03` lands in `code` and a UUID in `id`. An input no member accepts
is an error that gives each member's reason.

**Names and codes where an identifier is wanted** (W474). A field `project_id` or `project_ids` takes a project's name
too (case ignored, or the only name it starts): the command line lists the projects and sends the identifier. A field
`task_id` that wants a UUID, and takes no environment variable, takes a task's code too (`W12`, `T07`): the command line
asks `djinn task get` for it, in the wish of the request, else in the wish its own `--wish-id` names (shown in the help
of such a command; its request has no wish), else in every wish. A wish's flag answers to both spellings: `--wish-id`
where the request names it `wish`, `--wish` where it names it `wish_id`, when that field is the wish the request acts
in (a UUID), never a destination such as `djinn task move --wish`.

A question's plan names its project the same way (W117): `project-id: dolmen` in a `--plan` or a `--plan-file` is
resolved by the server, by name (case ignored) or identifier, and kept as the identifier. A project Djinn has but the
wish has not is refused with the command that adds it, `djinn wish add-project <wish> --project-id <name>`.

A field `wish`, `wish_id` or `wish_ids` that wants a UUID, positional or a flag, and the command line's own `--wish-id`,
take a wish's title too (W481): its exact title, case and outer spaces ignored, else the start of only one title; among
several, the only one not granted. The command line lists the wishes and sends the identifier. A start that several
titles share is refused with the command again for each wish, as a server's refusal gives it (below); a title no wish
has is refused, naming what is expected.

**A text from a file** (W481, W621, W627). A request with a `prompt`, a `context` or a `plan` takes the command
line's own `--prompt-file <path>`, `--context-file <path>` or `--plan-file <path>`: `djinn task spawn`, `djinn task
update`, `djinn task continue`, `djinn question launch`, `djinn wish make` read a prompt, `djinn question ask` and
`djinn question revise` a context and the plans of their options. The command line reads the file and sends its text:
a prompt or a context with its last line breaks cut, refused beside `--prompt` or `--context`; each plan whole, after
the `--plan` texts. The server never receives a path, so a request works when the server does not see the caller's
files, and the journal keeps the text. The lead writes a text of several lines with its Write tool and passes the
file: a `#` line inside `--prompt` is refused by Claude Code's shell guard.

**A refusal that names another command gives it whole** (W592). `djinn task continue` on a task whose worktree is
gone, removed once its work merged into its azima's branch, says so and prints the spawn that goes on from its
session: `djinn task spawn <wish> --title '…' --part-of T44 --fork W588 --after W588 --write-scopes … --prompt '…'`.
A prompt of several lines or past 2000 characters becomes `--prompt-file <file>`, which the lead writes first. A
spawn's project comes from `--part-of` alone, an azima's too: the azima's project.

**A question code in several wishes** is, on the server, the only open question of them that has it (W481): the lead
types `Q05` for the one it waits on. `djinn question launch` takes the only answered one instead. When none or several
fit, the refusal gives `--wish-id` with each wish to run it again.

**A refusal says what fits.** A spawn that names no project in a wish of several, or a code in several wishes, is
refused with, in its text, the flag to add and each value that fits it, a wish's title beside its identifier; the
lead reads it and runs the command again. Djinn tries nothing again by itself:

```
$ djinn tilasm comments L01 --send 1
error: failed_precondition: 2 wishes have a tilasm L01: run it again with --wish 01a1… (Dew) or --wish 01a2… (Other)
```

`--` ends the flags: what follows is positional, even when it starts with `--`. The zero value of an enum
(`*_UNSPECIFIED`) cannot be typed. Maps, `bytes` and other nested messages are not supported; a test fails if a
public method needs one.

## Validation

The request is validated with protovalidate before it is sent. Each violation is reported against the
argument the user typed, with what was expected:

```
$ djinn question answer
error: <question>: value is required; expected a match of ^Q([0-9]{2,5}|100000)$ or a UUID
  <choice>: value is required; expected one of yes, no, a, b, c, d
  run djinn question answer --help for the arguments
```

Exit codes: `0` success, `1` the call failed, `2` the command line is wrong.

## Help and output

The help is the proto comments: the service comment for `djinn question`, the method and field comments for
`djinn question answer --help`. Write them for the person typing the command.

The output is text by default: one `name: value` line per field set, nested messages indented, lists as
`- ` items, and the single field of a response shown directly. A field marked `(djinn.v1.json_only)` prints with
`--json` only; a field marked `(djinn.v1.headline)` prints first, before the fields numbered below it (the read line
of `djinn project gates`); a string or bytes field marked `(djinn.v1.raw)` prints as it is, without its name, so that a table or a
CSV pipes (`djinn query query tasks --format csv`), and `djinn mcp` returns it as the tool's text when it is UTF-8. `--json` prints the response as protobuf JSON with the proto field
names.

## Global flags

`--json`, `--addr URL` (the server: `unix:///path/to/djinn.sock`, or `http://127.0.0.1:PORT/?token=…` whose
token goes in an `Authorization: Bearer` header; default `$DJINN_ADDR`, then the address `djinn up` writes in
`server.addr` of the data directory) and `-h`/`--help` may appear anywhere before `--`, so a request field cannot be
named `json`, `addr` or `help`.

## MCP

`djinn mcp` serves the same commands to an agent that speaks the [Model Context
Protocol](https://modelcontextprotocol.io), on stdin and stdout (its stdio transport, JSON-RPC 2.0 one message
per line). Add it to an agent as a stdio server whose command is `djinn mcp`; `--addr` and `$DJINN_ADDR` work
as above.

- **One tool per public method that answers once**, named like its command in snake_case: `djinn lead set`
  is `lead_set`. The streaming methods (`gate hold`, `wish watch`, `task watch`) stay on the command line: a
  tool call answers once. So does a method marked `option (djinn.v1.command_line_only) = true`, which only the
  developer types: `djinn lead tell` writes to the lead in its terminal, and no agent's client may do that through a
  tool (the server refuses it to a worker too).
- **The input schema is the request**, field by field, by proto name: what is positional on the command line is
  `required`; an enum lists its short values; a `oneof` reference and a time are strings; a repeated field is an
  array. The description is the proto comment, with what the field expects.
- **The same reading and the same checks.** Each value is read as the command line reads its text (a relative
  path starts from the folder `djinn mcp` runs in), then protovalidate checks the request before it is sent. A
  faulty argument is a tool error named by its field: `question: value is required; expected a match of
  ^Q([0-9]{2,5}|100000)$ or a UUID`.
- **The answer is the response in protobuf JSON**, with the proto field names, as `--json` prints it. A call that
  fails is a tool error with the server's message (`not_found: no question Q99`).
- **Autostart** works as on the command line: `lead_resume` starts `djinn up` when none answers.
- **Each tool says what it changes**, in its `annotations`: a [read](#reads-and-writes) has `readOnlyHint: true`,
  so a client may run it without asking; a write has `readOnlyHint: false`, and `destructiveHint: true` only when
  it deletes. Both are always set: MCP takes a tool that says nothing for one that may delete.

No MCP library: the server is `internal/cli/mcp.go`, the protocol's `initialize`, `ping`, `tools/list`,
`tools/call` and `notifications/cancelled`.

## Commands written by hand

A few commands run on the caller's side or without a server, so `cmd/djinn` writes them: `djinn up`, `open`,
`update`, `backup`, `backup restore` and `gate run`; `djinn version` and `djinn mcp` are the cli package's own. Each
has its entry in `cli.Builtins` (`internal/cli/builtin.go`): its usage, its help, its arguments and its flags, with
their types and defaults. That entry is what its `--help` prints and what the documentation shows; `djinn up` builds
its flags from it. `TestHandwritten` fails when `cmd/djinn` runs a command that has no entry, or when an
entry runs nowhere.

## Documentation

The Command line tab of the documentation site lists every command, grouped by service: its usage, its help, what
it changes, its MCP tool, and each argument and flag with its type, its values, its default and its environment
variable. `cli.Reference` reads it from the same command tree as `djinn` and from `cli.Builtins`, and
`internal/docsite` writes it into the page when `djinn up` serves `/docs/` and when `go tool task docs` builds
`bin/docs`. Nothing is generated ahead and committed: the tab is the commands of the djinn that shows it, and cannot
lag behind them. `TestCommands` checks that each has its entry, its anchor and its table.

The HTTP API itself is the [Connect protocol](https://connectrpc.com/docs/protocol) on the protos in `api/`: each
method is a `POST` on `/<package>.<Service>/<Method>`, its body the request in protobuf JSON; a
[read](#reads-and-writes) answers a `GET` too.

## How it works

`go tool task gen` runs `buf generate` (Go messages and Connect handlers) and writes `gen/djinn.binpb`, the
descriptors of `api/` with their comments, which `protoc-gen-go` strips. The command line embeds that file,
builds requests as `dynamicpb` messages and calls the server with a generic Connect client in binary protobuf.
A test checks that the embedded descriptors match the generated code.
