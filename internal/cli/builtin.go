package cli

import (
	"cmp"
	goflag "flag"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The commands written by hand, which the protos do not generate: cmd/djinn runs them, but their --help and their
// entry in the documentation are here, in one place. A test of cmd/djinn fails when it runs a command that is not in
// Builtins, or when one of Builtins runs nowhere.

// Up is djinn up.
var Up = Command{
	Name:    "up",
	Usage:   "djinn up [flags]",
	Summary: "Open Djinn: its window, its local server, and the lead's terminal.",
	Help: `Open Djinn: serve the interface and the server the command line talks to, then open the native window on them,
or with --browser print the URL to open. One djinn runs per data folder: a second djinn up brings the first one's
window to the front. On macOS and Linux the command line reaches it through a Unix socket and no port is open; on
Windows, and with --browser, through a loopback HTTP server guarded by a token. Either way djinn up writes its
address in the data folder, for the other commands.`,
	Flags: []Param{
		{Name: "--browser", Type: "bool", Help: "Print the URL to open in a browser instead of opening a window."},
		{Name: "--port", Type: "int", Help: "Port of the loopback HTTP server (with --browser, and on Windows); 0 picks a free one."},
		{
			Name: "--terminal", Type: "string",
			Help: `Command the terminal of the window runs, through the user's shell, e.g. "claude --resume <session>"; empty ` +
				`runs the shell itself.`,
		},
		{
			Name: "--terminal-dir", Type: "folder",
			Help: "Working directory of the terminal; empty is the folder of the first project, as the window lists them " +
				"(never the home folder: with no project, the window asks to create one).",
		},
		{
			Name: "--workers", Type: "int", Env: "DJINN_WORKERS",
			Help: "Most workers at once, 1 to 16; 0 decides from the machine (one per 2 cores and per 2 GiB of memory); " +
				"default $DJINN_WORKERS.",
		},
		{
			Name: "--worker-cpu", Type: "int", Env: "DJINN_WORKER_CPU",
			Help: "Cap each worker's CPU at this percent of one core (150 is a core and a half), in a systemd user scope of " +
				"its own; Linux with systemd only, and only where systemd gives your user the cpu controller, else workers " +
				"run uncapped and djinn says why; 0 caps nothing; default $DJINN_WORKER_CPU.",
		},
		{
			Name: "--worker-memory", Type: "int", Env: "DJINN_WORKER_MEMORY",
			Help: "Cap each worker's memory at this many MiB, in its systemd user scope: past it the kernel reclaims, then " +
				"kills a process of the worker; Linux with systemd only, and only where systemd gives your user the memory " +
				"controller; 0 caps nothing; default $DJINN_WORKER_MEMORY.",
		},
		{
			Name: "--worker-memory-guard", Type: "float", Env: "DJINN_WORKER_MEMORY_GUARD",
			Help: "Cap each worker's memory dynamically at this multiple of its provider's observed peak (median of latest " +
				"10 finished workers) and at least the forecast; typical values are 2 to 3; 0 turns the guardrail off; " +
				"Linux with systemd only, and only where systemd gives your user the memory controller; without measurements, " +
				"no ceiling applies; default $DJINN_WORKER_MEMORY_GUARD.",
		},
		{
			Name: "--enlighten-workers", Type: "bool", Default: "true", Env: "DJINN_ENLIGHTEN_WORKERS",
			Help: `Start a worker to investigate and revise a question after "Enlighten me"; default ` +
				"$DJINN_ENLIGHTEN_WORKERS (on or off), else on.",
		},
		{
			Name: "--ifrit-idle", Type: "duration",
			Help: "How long you may leave Djinn alone before it puts an ifrit out, from 5m to 4h, like 30m; an ifrit " +
				"spawned with --idle-minutes keeps its own; default the window's settings, else 30m.",
		},
		{
			Name: "--disk-trim-gb", Type: "int", Default: "30", Env: "DJINN_DISK_TRIM_GB",
			Help: "Under this many GB free where the Go build cache is, delete its entries unused for a day, before a " +
				"worker starts and before push checks; read only when go is on the PATH (go env GOCACHE); 0 never trims; " +
				"default $DJINN_DISK_TRIM_GB.",
		},
		{
			Name: "--disk-full-gb", Type: "int", Default: "10", Env: "DJINN_DISK_FULL_GB",
			Help: "Under this many GB free where Djinn's data folder or the Go build cache is, tell the lead the disk is " +
				"almost full, naming the biggest sources on the disk, and hold the push checks until space comes back; 0 never; " +
				"default $DJINN_DISK_FULL_GB.",
		},
		{
			Name: "--paused", Type: "bool",
			Help: "Start without resuming any worker the last djinn up left interrupted, nor replaying a task an " +
				"environment failure stopped: they stay interrupted, and the lead and the window hear it; djinn task " +
				"continue resumes each. Djinn starts so by itself after a stop that was not clean, and after one whose " +
				"last Hourglass reading had the memory past --paused-memory.",
		},
		{
			Name: "--paused-memory", Type: "int", Default: "90", Env: "DJINN_PAUSED_MEMORY",
			Help: "Start as with --paused when the Hourglass's last reading of the last djinn up had the machine's " +
				"memory at or above this percent; a reading past it is written at once, so that a crash keeps it; 0 " +
				"never; default $DJINN_PAUSED_MEMORY.",
		},
		{
			Name: "--brake-memory", Type: "int", Default: "5", Env: "DJINN_BRAKE_MEMORY",
			Help: "Under this percent of the machine's memory available, or a PSI full of 20, the memory brake freezes the " +
				"worker that grows most outside the gates, its containers too, and interrupts it 30 s later if the memory " +
				"stays short; a worker the gates admitted is never interrupted, and only frozen when it alone grows; calm a " +
				"minute above this percent plus 5, it thaws; while the swap is full, the percent is 12 at least; the lead " +
				"hears each; 0 turns the brake off; default " +
				"$DJINN_BRAKE_MEMORY, else the percent chosen in the Summoning Circle, else 5. Given here or by " +
				"$DJINN_BRAKE_MEMORY, it holds for the run: the Summoning Circle cannot change it.",
		},
		{
			Name: "--pprof", Type: "bool", Env: "DJINN_PPROF",
			Help: "Serve Go's profiles of djinn up at /debug/pprof/, on its own address only (the Unix socket, or the " +
				"loopback server and its token), to measure what it spends its CPU and memory on; default " +
				"$DJINN_PPROF (on or off), else off.",
		},
		{
			Name: "--update-check", Type: "bool", Default: "true", Env: "DJINN_UPDATE_CHECK",
			Help: "Look for a newer release of Djinn: at start, then every 6 hours, a release binary asks GitHub's API, " +
				"one installed with go install the Go module proxy; nothing downloads before you click Update. Off, " +
				"Djinn sends nothing on its own, and only a newer binary installed at its path is offered; default " +
				"$DJINN_UPDATE_CHECK (on or off), else on.",
		},
	},
}

// Open is djinn open.
var Open = Command{
	Name:    "open",
	Usage:   "djinn open <link>",
	Summary: "Open a djinn:// link in Djinn, starting it when it does not run: what the system runs for one.",
	Help: `Open a djinn:// link in Djinn: djinn://tilasm/<id> shows the wish's Tilasms tab on that tilasm, djinn://wish/<id>
the wish. The system runs it for a link clicked anywhere (a browser, a chat, a Markdown file). It hands the link to
the running Djinn, starting it in the background when none runs. A link Djinn does not know is refused, and the
window says so. Without a link, djinn open is djinn up.`,
	Args: []Param{{Name: "<link>", Type: "string", Expect: "a djinn:// link", Help: "The link to open."}},
}

// Update is djinn update.
var Update = Command{
	Name:    "update",
	Usage:   "djinn update [--yes]",
	Summary: "Restart the running djinn on the newer one installed at its path, or on a newer release.",
	Help: `Restart the running djinn on the newer one installed at its path (go tool task install), or, for a djinn
installed from a release, on the newer release it offers, first downloaded and verified. Djinn notes its open
terminals, stops as when it quits (workers interrupted, nothing lost), and starts the new binary, which runs those
terminals again on the same sessions. The window's update button does the same.`,
	Flags: []Param{{Name: "--yes", Type: "bool", Help: "Restart without a terminal to run from, as a script does."}},
}

// Backup is djinn backup.
var Backup = Command{
	Name:    "backup",
	Usage:   "djinn backup [--file <archive>]",
	Summary: "Write the data folder into one archive, while Djinn runs or not.",
	Help: `Write the data folder into one archive: a consistent copy of the database, taken while Djinn runs, and the
files beside it. Worktrees (Git holds them), the socket, the server's address, the logs and environment files stay
out. Sending the archive elsewhere is left to a tool that does it well: see docs/backup.md. djinn backup restore puts
it back.`,
	Flags: []Param{{
		Name: "--file", Type: "file",
		Help: "Archive to write, ending in .tar.gz, .tgz or .zip; replaced if it exists. Default: a new file in the " +
			"Downloads folder.",
	}},
}

// Restore is djinn backup restore.
var Restore = Command{
	Name:    "backup restore",
	Usage:   "djinn backup restore <archive>",
	Summary: "Put an archive of djinn backup back as the data folder, while Djinn is stopped.",
	Help: `Put an archive back as the data folder, while Djinn is stopped. The previous folder is kept aside, next to
it. A project whose folder is not on this machine is detached: djinn project add attaches it again.`,
	Args: []Param{{Name: "<archive>", Type: "file", Help: "Archive written by djinn backup."}},
}

// Version is djinn version.
var Version = Command{
	Name:    "version",
	Usage:   "djinn version",
	Summary: "Print the version of djinn.",
	Help:    "Print the version of djinn.",
}

// MCP is djinn mcp.
var MCP = Command{
	Name:    "mcp",
	Usage:   "djinn mcp [--addr URL]",
	Summary: "Serve these commands as MCP tools on stdin and stdout, for an agent that speaks MCP.",
	Help: `Serve the commands of djinn as MCP tools, on stdin and stdout (the stdio transport of the Model Context
Protocol). Each public method that answers once is a tool: djinn lead set is lead_set. Its arguments
are the fields of the request, by their proto names, read and checked as the command line does. A relative path
starts from the folder djinn mcp runs in. The streaming methods (watch, gate hold) stay on the command line.

Add it to an agent, for example: claude mcp add djinn -- djinn mcp`,
}

// GateRun is djinn gate run.
var GateRun = Command{
	Name:    "gate run",
	Usage:   "djinn gate run <name> [--beside] [--task-id <task>] -- <command> [arguments]",
	Summary: "Run a command under a gate: one holder at a time, while the machine is not under pressure.",
	Help: `Take the gate <name>, run the command once it is granted, and give the gate back when the command ends, fails
or is interrupted. Djinn grants a gate to one holder at a time, and only while the machine is not under pressure;
meanwhile it says why it waits. The exit code is the command's. Djinn records what the command cost in its project
(CPU time, peak memory, duration): djinn command list. Outside a running worker, the gate takes a worker's slot.
Djinn takes it back after an hour, the command going on. A command measured heavy (past 2 GiB of peak memory or a
minute of CPU time) also waits while another task's heavy command runs, whatever its gate. On a gate the project
declares (djinn.yaml), the command holds it alone or shares it as the gate's patterns say; one no pattern names, a
script for instance, holds it alone: Djinn sees the script, not what it runs. --beside says the command only reads what
the gate guards, and may share it; an alone pattern that names the command wins over it. A task never waits for
itself: a request that would wait for a gate its own task holds, directly or behind another task's request, runs
under that hold when it is the same gate or when that hold runs it; otherwise it is refused at once (exit 1), saying
the gate held, the command that holds it and what to do.`,
	Args: []Param{
		{Name: "<name>", Type: "string", Help: "The gate: codegen, stack, e2e, paid, or any other."},
		{Name: "<command>", Type: "string", Help: "The command to run, after --, then its arguments."},
	},
	Flags: []Param{
		{Name: "--beside", Type: "bool", Help: "The command only reads what the gate guards: it may share the gate with others that do."},
		{Name: "--task-id", Type: "string", Env: "DJINN_TASK_ID", Help: "Task the gate is taken for (default $DJINN_TASK_ID): its events show the gate."},
		{Name: "--addr", Type: "string", Env: "DJINN_ADDR", Help: "Address of the djinn server (default $DJINN_ADDR, then the one djinn up writes)."},
	},
}

// GateShare is djinn gate share.
var GateShare = Command{
	Name:    "gate share",
	Usage:   "djinn gate share <name> [--task-id <task>]",
	Summary: "Share a gate held alone without giving it back: readers pass, the next one alone stays behind.",
	Help: `Make shared the gate <name> that djinn gate run holds alone for the command this one runs in: a script run by
djinn gate run <name> -- <script> calls it once it has set up what the gate guards, and only reads it after. The gate
is not given back: it keeps its place. The commands that share it pass at once, even past one that waits to hold it
alone, which stays behind it until the script ends. Djinn finds the hold by its process: djinn gate run's, among the
ancestors of this command, as the system names it over a Unix socket; over TCP (Windows, djinn up --browser) the
system does not, and the gate is shared on this command's word, marked not verified. Exit 0 once shared, or when it was shared already; 1 when no hold of the gate alone runs
this command (the gate held by another, held shared, or not held), saying why; 2 on a wrong argument.`,
	Args: []Param{
		{Name: "<name>", Type: "string", Help: "The gate, as djinn gate run was given it: stack for the gate stack the project declares."},
	},
	Flags: []Param{
		{Name: "--task-id", Type: "string", Env: "DJINN_TASK_ID", Help: "Task that holds the gate (default $DJINN_TASK_ID)."},
		{Name: "--addr", Type: "string", Env: "DJINN_ADDR", Help: "Address of the djinn server (default $DJINN_ADDR, then the one djinn up writes)."},
	},
}

// MachineCommands is djinn machine commands.
var MachineCommands = Command{
	Name:    "machine commands",
	Usage:   "djinn machine commands [flags]",
	Summary: "Print what the commands run under the gates cost in each project.",
	Help: `Print what the commands run under the gates cost in each project: their runs, p50, p95 and last of their
held time and wait, mean CPU time, peak memory, last exit code, and a sparkline of held time over recent runs,
the slowest first.`,
	Flags: []Param{
		{Name: "--project", Type: "string", Help: "Show only commands of this project (name or ID)."},
		{Name: "--addr", Type: "string", Env: "DJINN_ADDR", Help: "Address of the djinn server (default $DJINN_ADDR, then the one djinn up writes)."},
	},
}

// DebugDump is djinn debug dump.
var DebugDump = Command{
	Name:    "debug dump",
	Usage:   "djinn debug dump [flags]",
	Summary: "Make a running djinn up write where each of its goroutines waits, without stopping it.",
	Help: `Make a running djinn up write the stacks of all its goroutines to a file of its log folder (logs/ in the
data folder), and print the file's path: what a frozen djinn up, or one that does not quit, is waiting for. It asks
the server first; when the server does not answer, it leaves a request file the djinn up looks for every second.
Send the dump with logs/djinn.log when you report a freeze. On Linux and macOS, kill -USR2 <pid> does the same.`,
	Flags: []Param{
		{Name: "--addr", Type: "string", Env: "DJINN_ADDR", Help: "Address of the djinn server (default $DJINN_ADDR, then the one djinn up writes)."},
	},
}

// GateHook is djinn gate hook, which no one types.
var GateHook = Command{
	Name:    "gate hook",
	Usage:   "djinn gate hook",
	Summary: "Claude's PreToolUse hook on a worker's Bash and Monitor: wait until Djinn admits a command that neither reads nor edits.",
	Help: `Read a PreToolUse call of Claude on its standard input. A command that only reads or edits (ls, rg, cat, sed,
git status, djinn…) goes on at once; any other waits until Djinn admits it, then runs as the worker wrote it: the hook
changes nothing in the call, and tells the worker why its command waited when it did. Djinn passes it to its Claude
workers in the settings it gives them.`,
}

// GateWrap is djinn gate wrap, which no one types.
var GateWrap = Command{
	Name:    "gate wrap",
	Usage:   "djinn gate wrap <wrappers folder> <command> [arguments...]",
	Summary: "Run docker or a heavy command of a worker in its place: its containers bounded, its admission awaited.",
	Help: `Djinn writes, in its data folder, a docker first on every worker's path, and for the agents without a hook
(Codex, Antigravity) go, npm, npx, pnpm, task, make and golangci-lint: each runs this command. It finds the real
command on the path without the wrappers. docker run and docker create get the task's label and slice and the
project's runaway ceilings (containers in its djinn.yaml); a docker update that would lift them is refused. For an agent
without a hook, a command that neither reads nor edits waits for its admission by the gates, as Claude's hook has
it wait. Then the command runs in its place, the same process.`,
}

// Builtins are the commands written by hand, in the order the help lists them.
var Builtins = []Command{Up, Open, Update, Backup, Restore, Version, MCP, GateRun, GateShare, MachineCommands, DebugDump}

// Hidden are the commands written by hand that Djinn runs, never a person nor an agent: no help lists them.
var Hidden = []Command{GateHook, GateWrap}

// Builtin returns the command written by hand whose words args start with, the longest, and the arguments after them.
func Builtin(args []string) (Command, []string, bool) {
	var found Command
	n := 0
	for _, b := range slices.Concat(Builtins, Hidden) {
		words := strings.Fields(b.Name)
		if len(words) > n && len(args) >= len(words) && slices.Equal(args[:len(words)], words) {
			found, n = b, len(words)
		}
	}
	return found, args[n:], n > 0
}

// FlagSet is the flag set of c, each flag stored in its variable of vars, by name without its dashes: a *bool, an
// *int or a *string, set to the flag's default. Its usage is c's help. It panics when a flag has no variable or a
// variable no flag: the documentation would lie.
func (c Command) FlagSet(vars map[string]any) *goflag.FlagSet {
	fs := goflag.NewFlagSet(c.Name, goflag.ContinueOnError)
	fs.Usage = func() { c.WriteHelp(fs.Output()) }
	for _, p := range c.Flags {
		name := strings.TrimPrefix(p.Name, "--")
		v, ok := vars[name]
		if !ok {
			panic(fmt.Sprintf("djinn %s --%s has no variable", c.Name, name))
		}
		switch v := v.(type) {
		case *bool:
			def, err := strconv.ParseBool(cmp.Or(p.Default, "false"))
			if err != nil {
				panic(err)
			}
			fs.BoolVar(v, name, def, p.Help)
		case *int:
			def, err := strconv.Atoi(cmp.Or(p.Default, "0"))
			if err != nil {
				panic(err)
			}
			fs.IntVar(v, name, def, p.Help)
		case *float64:
			def, err := strconv.ParseFloat(cmp.Or(p.Default, "0"), 64)
			if err != nil {
				panic(err)
			}
			fs.Float64Var(v, name, def, p.Help)
		case *string:
			fs.StringVar(v, name, p.Default, p.Help)
		default:
			panic(fmt.Sprintf("djinn %s --%s: a %T is no flag", c.Name, name, v))
		}
	}
	for name := range vars {
		if fs.Lookup(name) == nil {
			panic(fmt.Sprintf("djinn %s has a variable %s and no such flag", c.Name, name))
		}
	}
	return fs
}
