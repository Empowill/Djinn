// Package harness runs workers: one agent process per task, in the task's own worktree, followed and recorded in
// the store as it goes. A provider (Claude, a fake for tests) knows how to start its agent and read what it says;
// the harness does the rest the same way for all of them.
package harness

import (
	"context"
	"errors"

	djinnv1 "github.com/empowill/djinn/gen/go/djinn/v1"
	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/machine"
	"github.com/empowill/djinn/internal/wrap"
)

// Provider starts the workers of one kind of agent.
type Provider interface {
	// Start starts a worker. Cancelling ctx stops it, as Worker.Stop does.
	Start(ctx context.Context, spec Spec) (Worker, error)
}

// writesDirs tells whether a question worker of kind gets its own folder to write in (questionWriteDirs): Claude's
// folder rules open that folder alone, where Codex's workspace-write sandbox would open its workspace, the project.
func writesDirs(kind planv1.Provider) bool { return kind == planv1.Provider_PROVIDER_CLAUDE }

// Spec is what a worker is started with.
type Spec struct {
	// TaskID is the task the worker works on.
	TaskID string
	// Dir is the folder the worker runs in: its project's worktree or folder, or an empty folder of its own.
	Dir string
	// ReadOnly says the worker may read documents, never change a file nor run a command or code: outside any
	// project, or in a folder outside Git without agent configuration until the developer allows editing.
	ReadOnly bool
	// Permissions, when set, are what the worker may do in its project, the same for every agent: the provider
	// translates them for its agent at launch, never allowing more, and writes nothing in the project. Nil in a
	// project lets the agent's own configuration of the project decide, and Djinn passes no permission setting.
	// Ignored when ReadOnly.
	Permissions *djinnv1.Permissions
	// Prompt is the first message to the agent.
	Prompt string
	// Model is the agent's model; empty for the provider's default.
	Model string
	// MaxBudgetUSD caps what the worker may spend, when the provider can enforce it; 0 for no cap.
	MaxBudgetUSD float64
	// Resume is a session to continue instead of starting a new one: the task's own, when its worker starts again.
	Resume string
	// Fork starts a new session from a copy of Resume instead of continuing it: a task spawned with --fork or
	// --from-lead. Claude names the new session after the task; Codex forks the thread; Antigravity refuses.
	Fork bool
	// MemoryDir, when set, is the auto memory folder of the agent's own sign-in that a worker on an account keeps,
	// rather than its account's empty one: Claude's autoMemoryDirectory. Other agents ignore it.
	MemoryDir string
	// Env holds variables added to the environment Djinn passes on to the worker. Djinn never reads the
	// environment it passes, nor records it.
	Env []string
	// Skills are the skills the project summons from other projects, found on this machine. The provider shows
	// them to its agent by the agent's own path, and writes nothing in the project nor in the user's folders.
	Skills []Skill
	// SkillsDir is a folder of Djinn's own holding .claude/skills/<name> and .agents/skills/<name>, a link to each
	// skill's folder in its source project; empty without skills, or when the links could not be made.
	SkillsDir string
	// Scope, when set, gives each process the worker starts a systemd scope of its own (Harness.WithScopes): the
	// process runs under its prefix, and stopping, pausing and measuring take its cgroup. Nil: it runs as is.
	Scope func() machine.Scope
	// Restart starts a watcher's command again after an exit 0 too, until it is stopped: one that dies starts again
	// anyway (watcherLife). Agents ignore it.
	Restart bool
	// LastLine is the first line of the last paragraph a watcher's task said before this start (Task.last_line): its
	// command's first paragraph wakes no one when it says it again. Agents ignore it.
	LastLine string
	// Nice is the nice level the worker process starts at (nice.go): 10 is below the window (BELOW_NORMAL_PRIORITY_CLASS
	// on Windows), 0 Djinn's own priority. Djinn gives a worker 10 at every load notch but Overclock (workerNiceAt).
	Nice int
	// StartHead is the git commit hash at task start, used to verify progress.
	StartHead string
	// Branch is the task's git branch name.
	Branch string
	// IsWorkDone reports whether the worker has committed clean work since start.
	// When nil, callers compute it from git status in Dir.
	IsWorkDone func() bool
	// Listen keeps the agent's input open once every message has its result: an ifrit's agent waits on it for the
	// next message, spending nothing, until Djinn closes it (Listener). Its worker says when each turn starts and
	// ends (Event.Ifrit).
	Listen bool
	// SystemPrompt, when set, is added to the agent's own system prompt, the same text for every session that gets
	// it: the rules of the lead Djinn drives (decision Q31). Claude's appended system prompt, Codex's developer
	// instructions, Antigravity's GEMINI.md rule in the session's folder.
	SystemPrompt string
	// MaxTurns caps the model turns of the run, when the provider can enforce it; 0 for no cap.
	MaxTurns int
	// WriteDirs are folders the agent may write in even without Permissions.Edit, and ReadDirs folders it may read
	// outside its own: the driven lead's folder, where it writes plan files and tilasms, and Djinn's data folder; a
	// worker's scratch folder (workScratchDir), the version folders of the tilasms it is given and the folders of
	// the files handed to the lead its prompt names (plan.ReadDirs).
	// Claude's folder rules; Codex's workspace-write sandbox on them (it reads everywhere already); write_file and
	// read_file grants of agy's project.
	WriteDirs, ReadDirs []string
	// Admit, when set, is the path of djinn, whose gate hook Claude runs before each command of the worker's Bash and
	// Monitor: one that neither reads nor edits waits until the gates admit it (gate.Hook). Other agents, and a
	// read-only worker, ignore it.
	Admit string
	// Track, when set, is told of each process the worker starts, its PID, the cgroup of its scope and its mark
	// (markVar), as it starts; what it returns is called once the process, and what it left running, ended. Djinn
	// records them so that none outlives it (W514).
	Track func(pid int, cgroup, mark string) (ended func())
	// containers are the runaway ceilings of the containers the worker starts, its project's (containerCaps): the
	// harness tells them to Djinn's docker, first on the worker's path (wrapperEnv). Providers ignore them.
	containers wrap.Caps
	// unadmitted: the project's djinn.yaml says gates_options.admit: false (projectAdmits): the worker's commands wait
	// for no admission, Admit is not set and no wrapper waits on a heavy head.
	unadmitted bool
}

// AdmissionGate is the name the admissions of the workers' commands go by among the gates a task holds or waits for
// (HeldGates): the worker is neither paused for a slot nor judged silent meanwhile, but the developer may pause it.
const AdmissionGate = "commands"

// WithAdmit has the gates admit the commands of each Claude worker's Bash, Claude running djinn's gate hook, djinn
// being at path (Spec.Admit); "": none.
func WithAdmit(path string) Option { return func(h *Harness) { h.admit = path } }

// Skill is a skill summoned from another project: its folder stays in its source, and the worker reads it there.
type Skill struct {
	// Name is the skill's folder name.
	Name string
	// Source is where it comes from: <project>/<skill>.
	Source string
	// Dir is its folder in the source project, absolute.
	Dir string
	// Description is what it does, from its SKILL.md.
	Description string
}

// Worker is one running agent.
type Worker interface {
	// Events are what the worker says, in order. The channel closes when the worker ends.
	Events() <-chan Event
	// Send gives the agent another message, when its provider keeps the agent open between turns. It returns
	// ErrClosed once the worker no longer takes any.
	Send(text string) error
	// Stop asks the worker to stop, and kills it if it has not after the grace delay. It does not wait.
	Stop()
	// Wait blocks until the worker has ended and its events are all read, then says how it ended.
	Wait() Result
}

// Listener is a worker started with Spec.Listen, whose input stays open between turns.
type Listener interface {
	// CloseInput closes the agent's input once the turn under way, if any, has its result: the agent then ends, as
	// any worker does once every message has its result. It takes no message after.
	CloseInput()
}

// Pauser is a worker that can hold still without losing anything: its agent stops where it is until it is resumed.
// A worker that is not one cannot be paused.
type Pauser interface {
	// Pause stops the agent, and what it started, where they are.
	Pause() error
	// Resume lets them go on.
	Resume() error
}

// Process is a worker that runs a process of its own, which leads its process group: Djinn measures what it uses.
// A worker that is not one (the fake agent, which runs in Djinn's process) is not measured.
type Process interface {
	// PID is the process of the agent, or of a watcher's command; 0 while none runs.
	PID() int
	// Cgroup is the cgroup of the scope it runs in (Spec.Scope); empty without one.
	Cgroup() string
}

// ErrReadOnly is returned by Start when the provider cannot keep its agent from writing: it cannot run a
// read-only worker.
var ErrReadOnly = errors.New("it cannot be kept from writing")

// ErrClosed is returned by Send when the worker takes no more messages.
var ErrClosed = errors.New("the worker takes no more messages")

// Event is something a worker said. Text and Raw stay free; Kind is what Djinn makes of it.
type Event struct {
	Kind planv1.TaskEventKind
	// Text is the event for a reader.
	Text string
	// Raw is the provider's line as it came, on the first event made from it.
	Raw string
	// Usage is what the worker spent so far in this run, on a usage event.
	Usage *planv1.Usage
	// SessionID is the agent's session, when the event tells it.
	SessionID string
	// Limit is the provider's usage limit, when the event says the worker hit it: the task waits for it to reset,
	// should the worker then fail.
	Limit *Limit
	// SignedOut is set on an event that says the worker's session failed to sign in (an authentication error):
	// should the worker then fail, Djinn asks its agent whether the sign-in is signed out, and sets it aside if so.
	SignedOut bool
	// Watched is set on a paragraph a watcher's command printed: the wish's lead is told its first line.
	Watched *Watched
	// Ran is set at the end of each run of a watcher's command, when its Watch asks for it (Watch.Runs).
	Ran *Ran
	// Model is the model the worker actually runs, when the event tells it.
	Model string
	// Ifrit is set by a worker started with Spec.Listen when its agent starts a turn on a message (WORKING), and
	// when the turn ends and the agent waits on its open input (LISTENING).
	Ifrit planv1.IfritState
	// Serve is set by Djinn on an event of an ifrit's serve (serve.go): the serve as it stands now, which replaces the
	// one of its name in Task.ifrit.serves.
	Serve *planv1.Serve
	// Turns is how many model turns the worker took so far, on the first event of a new one: the Lamplighter's count
	// grows as they come, not only at a result (num_turns).
	Turns int
	// Spent is what the worker spent so far in this run, in US dollars, as Djinn estimates it from the token counts its
	// agent says as it goes, for an agent that says its cost at a result only (claude): an investigation is asked to
	// publish at its budget before its provider cuts it (investigationDue).
	Spent float64
	// ToolError is set on a tool result whose call failed or was refused by its provider.
	ToolError bool
	// Quota is the usage of the worker's sign-in, when its agent tells it (claude's rate_limit_event, each turn): an
	// event of no kind that carries it alone is not written (quota.go).
	Quota *Quota
}

// Result is how a worker ended.
type Result struct {
	// ExitCode is the exit code of the process; -1 when it was killed by a signal.
	ExitCode int
	// Err is why the worker failed, when it did: its process could not run, or the agent reported an error.
	Err error
}
