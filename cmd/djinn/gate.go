package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"buf.build/go/protovalidate"
	"connectrpc.com/connect"

	machinev1 "github.com/empowill/djinn/gen/go/machine/v1"
	"github.com/empowill/djinn/gen/go/machine/v1/machinev1connect"
	"github.com/empowill/djinn/internal/cli"
	"github.com/empowill/djinn/internal/gate"
	"github.com/empowill/djinn/internal/machine"
	"github.com/empowill/djinn/internal/server"
	"github.com/empowill/djinn/internal/ui"
	"github.com/empowill/djinn/internal/wrap"
)

// runGate is djinn gate run: the one command that runs something on the caller's side, so it is written here and
// not generated from the protos; its help is cli.GateRun. It returns the exit code.
func runGate(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	name, taskID, addr := "", os.Getenv("DJINN_TASK_ID"), os.Getenv("DJINN_ADDR")
	beside := false
	var command []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--":
			command = args[i+1:]
			i = len(args)
		case a == "-h" || a == "--help":
			cli.GateRun.WriteHelp(stdout)
			return 0
		case a == "--beside":
			beside = true
		case (a == "--task-id" || a == "--addr") && i+1 < len(args):
			i++
			if a == "--task-id" {
				taskID = args[i]
			} else {
				addr = args[i]
			}
		case strings.HasPrefix(a, "--task-id="):
			taskID = strings.TrimPrefix(a, "--task-id=")
		case strings.HasPrefix(a, "--addr="):
			addr = strings.TrimPrefix(a, "--addr=")
		case name == "" && !strings.HasPrefix(a, "-"):
			name = a
		default:
			fmt.Fprintf(stderr, "error: unexpected argument %q\n", a)
			cli.GateRun.WriteHelp(stderr)
			return 2
		}
	}
	if name == "" || len(command) == 0 {
		fmt.Fprintln(stderr, "error: a gate name and a command after -- are required")
		cli.GateRun.WriteHelp(stderr)
		return 2
	}
	code, err := func() (int, error) {
		client, base, err := dialDjinn(addr)
		if err != nil {
			return -1, err
		}
		// Ctrl-C reaches the command too: djinn waits for it to end, then gives the gate back.
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return gate.Run(ctx, machinev1connect.NewGateServiceClient(client, base), name, taskID, gate.Command{
			Args: command, Stdin: stdin, Stdout: stdout, Stderr: stderr, Notice: stderr,
			Costs: machinev1connect.NewCommandServiceClient(client, base), Beside: beside,
		})
	}()
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return code
}

// runGateShare is djinn gate share (cli.GateShare): the hold alone of the gate that djinn gate run keeps for one of
// this process's ancestors becomes shared, keeping its place. It returns 0 once shared, 1 when refused, 2 on a wrong
// argument.
func runGateShare(args []string, stdout, stderr io.Writer) int {
	name, taskID, addr := "", os.Getenv("DJINN_TASK_ID"), os.Getenv("DJINN_ADDR")
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-h" || a == "--help":
			cli.GateShare.WriteHelp(stdout)
			return 0
		case (a == "--task-id" || a == "--addr") && i+1 < len(args):
			i++
			if a == "--task-id" {
				taskID = args[i]
			} else {
				addr = args[i]
			}
		case strings.HasPrefix(a, "--task-id="):
			taskID = strings.TrimPrefix(a, "--task-id=")
		case strings.HasPrefix(a, "--addr="):
			addr = strings.TrimPrefix(a, "--addr=")
		case name == "" && !strings.HasPrefix(a, "-"):
			name = a
		default:
			fmt.Fprintf(stderr, "error: unexpected argument %q\n", a)
			cli.GateShare.WriteHelp(stderr)
			return 2
		}
	}
	if name == "" {
		fmt.Fprintln(stderr, "error: a gate name is required")
		cli.GateShare.WriteHelp(stderr)
		return 2
	}
	// A wrong name or task is a wrong argument, said before any djinn is reached: a refusal is the djinn's answer.
	req := &machinev1.GateServiceShareRequest{Name: name, TaskId: taskID, Pid: int32(os.Getpid())}
	if err := protovalidate.Validate(req); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		cli.GateShare.WriteHelp(stderr)
		return 2
	}
	client, base, err := dialDjinn(addr)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := machinev1connect.NewGateServiceClient(client, base).Share(ctx, connect.NewRequest(req))
	if err != nil {
		fmt.Fprintln(stderr, "error:", gateShareError(err))
		return 1
	}
	if res.Msg.GetAlready() {
		fmt.Fprintf(stderr, "djinn: gate %s: shared already by %s\n", res.Msg.GetName(), res.Msg.GetHolder())
	} else {
		fmt.Fprintf(stderr, "djinn: gate %s: shared by %s, its place kept\n", res.Msg.GetName(), res.Msg.GetHolder())
		if res.Msg.GetUnverified() {
			// Over TCP the djinn reads no process at the other end: it took this one's pid on its word (Q857 A).
			fmt.Fprintf(stderr, "djinn: gate %s: this process (%d) not verified: the djinn serves over TCP\n",
				res.Msg.GetName(), os.Getpid())
		}
	}
	return 0
}

// gateShareError is the message of a refused djinn gate share: the reason alone, not Connect's code before it.
func gateShareError(err error) error {
	if cerr := new(connect.Error); errors.As(err, &cerr) && cerr.Code() == connect.CodeFailedPrecondition {
		return errors.New(cerr.Message())
	}
	return err
}

// dialDjinn reaches the djinn at addr, or the one djinn up runs when addr is empty.
func dialDjinn(addr string) (connect.HTTPClient, string, error) {
	if addr == "" {
		home, err := ui.Home()
		if err != nil {
			return nil, "", err
		}
		if addr, err = server.ReadAddr(home); err != nil {
			return nil, "", errors.New("no djinn answers: run djinn up first")
		}
	}
	return cli.Dial(addr)
}

// runGateHook is djinn gate hook, Claude's PreToolUse hook on a worker's Bash and Monitor (cli.GateHook): it waits
// until Djinn admits a command that neither reads nor edits, then lets it run as it was, telling the worker why it
// waited when it did.
func runGateHook(stdin io.Reader, stdout, stderr io.Writer) int {
	err := gate.Hook(stdin, stdout, func(what, dir, match string) (string, error) {
		return admitCommand(what, dir, match, os.Getppid())
	})
	if err != nil {
		fmt.Fprintln(stderr, "djinn gate hook:", err)
		return 1
	}
	return 0
}

// runGateWrap is djinn gate wrap (cli.GateWrap), which a wrapper first on a worker's path runs in place of docker
// or a heavy command: it bounds docker's containers, has the command wait for its admission when the worker's agent
// has no hook, then runs it in its place. It returns only when it could not run it.
func runGateWrap(args []string, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "error: the wrappers' folder and a command are required")
		cli.GateWrap.WriteHelp(stderr)
		return 2
	}
	return wrap.Main(args[0], args[1], args[2:], stderr, func(command, run string, agent int) (string, error) {
		if gate.Plain(command) {
			return "", nil
		}
		dir, _ := os.Getwd()
		waited, err := admitCommand(machine.Key(command, dir), dir, machine.Match(run), agent)
		if refused, ok := errors.AsType[*gate.RefusedError](err); ok {
			return "", fmt.Errorf("%w: %s", wrap.ErrNotAdmitted, refused.Reason)
		}
		return waited, err
	}, execCommand)
}

// admitCommand waits until Djinn admits the command what of the worker's task, run in dir, its process found under
// agent by match (machine.Match). It says why it waited, "" when it did not.
func admitCommand(what, dir, match string, agent int) (string, error) {
	client, base, err := dialDjinn(os.Getenv("DJINN_ADDR"))
	if err != nil {
		return "", err
	}
	asked := time.Now()
	stream, err := machinev1connect.NewGateServiceClient(client, base).Admit(context.Background(), connect.NewRequest(&machinev1.GateServiceAdmitRequest{
		TaskId: os.Getenv("DJINN_TASK_ID"), What: what, Directory: dir, AgentPid: int32(agent), Match: match,
	}))
	if err != nil {
		return "", err
	}
	defer stream.Close()
	why := ""
	for stream.Receive() {
		switch msg := stream.Msg(); msg.GetState() {
		case machinev1.GateState_GATE_STATE_WAITING:
			why = msg.GetReason()
		case machinev1.GateState_GATE_STATE_HELD:
			if why == "" {
				return "", nil
			}
			// Djinn says what it waited for, each reason with its time; a Djinn before W174 says only "admitted".
			if all := msg.GetReason(); all != "" && all != "admitted" {
				why = all
			}
			return fmt.Sprintf("djinn: this command waited %s for its admission by the gates: %s",
				time.Since(asked).Round(time.Second), why), nil
		}
	}
	if cerr := new(connect.Error); errors.As(stream.Err(), &cerr) && cerr.Code() == connect.CodeFailedPrecondition {
		return "", &gate.RefusedError{Reason: cerr.Message()} // It would wait for its own task (Q684): denied, saying why.
	}
	return "", cmp.Or(stream.Err(), errors.New("djinn ended the call"))
}
