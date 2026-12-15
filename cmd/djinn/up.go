package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"

	"github.com/empowill/djinn"
	"github.com/empowill/djinn/gen/go/demo/v1/demov1connect"
	djinnv1 "github.com/empowill/djinn/gen/go/djinn/v1"
	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/gen/go/plan/v1/planv1connect"
	uiv1 "github.com/empowill/djinn/gen/go/ui/v1"
	"github.com/empowill/djinn/gen/go/ui/v1/uiv1connect"
	"github.com/empowill/djinn/internal/backup"
	"github.com/empowill/djinn/internal/cli"
	"github.com/empowill/djinn/internal/crashdump"
	"github.com/empowill/djinn/internal/demo"
	"github.com/empowill/djinn/internal/dictation"
	"github.com/empowill/djinn/internal/fsx"
	"github.com/empowill/djinn/internal/gate"
	"github.com/empowill/djinn/internal/harness"
	"github.com/empowill/djinn/internal/link"
	"github.com/empowill/djinn/internal/lockx"
	"github.com/empowill/djinn/internal/logx"
	"github.com/empowill/djinn/internal/machine"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/query"
	"github.com/empowill/djinn/internal/render"
	"github.com/empowill/djinn/internal/server"
	"github.com/empowill/djinn/internal/store"
	"github.com/empowill/djinn/internal/terminal"
	"github.com/empowill/djinn/internal/ui"
	"github.com/empowill/djinn/internal/window"
	"github.com/empowill/djinn/internal/wrap"
)

// readMachine reads the machine for the scheduler and the gates; nil reads this machine, the disk of its data folder
// and its GPUs. Tests replace it.
var readMachine func() (machine.Snapshot, error)

// coresWanted is set off by the tests but the one that crashes a djinn up on purpose: a core per panic of a test djinn
// fills the system's folder of cores.
var coresWanted = true

// afterServe, set by a test, runs once djinn up serves: the test that crashes it aborts there.
var afterServe func()

// runUp serves the interface and the API, then opens a native window on them, or with --browser prints the
// URL to open. On macOS and Linux the window goes through the Wails asset server and the command line through a
// Unix socket: no port is open. On Windows, and with --browser, everything goes through a loopback HTTP server
// guarded by a token. Either way the server writes its address in the data directory for the command line. It
// returns restart true when it stopped to restart on a newer binary (see update.go): the caller starts it, once
// everything here is closed.
func runUp(args []string) (restart bool, err error) {
	var (
		browser                                   bool
		enlightenWorkers                          bool
		profiles                                  bool
		updateCheck                               bool
		paused                                    bool
		pausedMemory, brakeMemory                 int
		port, maxWorkers, workerCPU, workerMemory int
		diskTrim, diskFull                        int
		workerMemoryGuard                         float64
		term, termDir, ifritIdle                  string
	)
	flags := cli.Up.FlagSet(map[string]any{
		"browser": &browser, "port": &port, "terminal": &term, "terminal-dir": &termDir, "workers": &maxWorkers,
		"worker-cpu": &workerCPU, "worker-memory": &workerMemory,
		"worker-memory-guard": &workerMemoryGuard,
		"enlighten-workers":   &enlightenWorkers,
		"pprof":               &profiles,
		"update-check":        &updateCheck,
		"ifrit-idle":          &ifritIdle,
		"disk-trim-gb":        &diskTrim,
		"disk-full-gb":        &diskFull,
		"paused":              &paused,
		"paused-memory":       &pausedMemory,
		"brake-memory":        &brakeMemory,
	})
	if err := flags.Parse(args); err != nil {
		return false, err
	}
	var enlightenSet bool
	if flagSet(flags, "enlighten-workers") {
		enlightenSet = true
	} else if v := os.Getenv("DJINN_ENLIGHTEN_WORKERS"); v != "" {
		on, err := onOff(v)
		if err != nil {
			return false, fmt.Errorf("DJINN_ENLIGHTEN_WORKERS: %w", err)
		}
		enlightenSet, enlightenWorkers = true, on
	}
	if v := os.Getenv("DJINN_PPROF"); v != "" && !flagSet(flags, "pprof") {
		on, err := onOff(v)
		if err != nil {
			return false, fmt.Errorf("DJINN_PPROF: %w", err)
		}
		profiles = on
	}
	if v := os.Getenv("DJINN_UPDATE_CHECK"); v != "" && !flagSet(flags, "update-check") {
		on, err := onOff(v)
		if err != nil {
			return false, fmt.Errorf("DJINN_UPDATE_CHECK: %w", err)
		}
		updateCheck = on
	}
	if flags.NArg() > 0 {
		return false, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if maxWorkers == 0 && os.Getenv("DJINN_WORKERS") != "" {
		if _, err := fmt.Sscan(os.Getenv("DJINN_WORKERS"), &maxWorkers); err != nil {
			return false, fmt.Errorf("DJINN_WORKERS: %w", err)
		}
	}
	if maxWorkers < 0 || maxWorkers > 16 {
		return false, fmt.Errorf("--workers %d: expected 1 to 16, or 0 to decide from the machine", maxWorkers)
	}
	if workerCPU == 0 && os.Getenv("DJINN_WORKER_CPU") != "" {
		if _, err := fmt.Sscan(os.Getenv("DJINN_WORKER_CPU"), &workerCPU); err != nil {
			return false, fmt.Errorf("DJINN_WORKER_CPU: %w", err)
		}
	}
	if most := 100 * runtime.NumCPU(); workerCPU < 0 || workerCPU > most {
		return false, fmt.Errorf("--worker-cpu %d: expected 1 to %d (percent of one core), or 0 for no cap", workerCPU, most)
	}
	if workerMemory == 0 && os.Getenv("DJINN_WORKER_MEMORY") != "" {
		if _, err := fmt.Sscan(os.Getenv("DJINN_WORKER_MEMORY"), &workerMemory); err != nil {
			return false, fmt.Errorf("DJINN_WORKER_MEMORY: %w", err)
		}
	}
	if workerMemory < 0 {
		return false, fmt.Errorf("--worker-memory %d: expected MiB, or 0 for no cap", workerMemory)
	}
	if workerMemoryGuard == 0 && os.Getenv("DJINN_WORKER_MEMORY_GUARD") != "" {
		if _, err := fmt.Sscan(os.Getenv("DJINN_WORKER_MEMORY_GUARD"), &workerMemoryGuard); err != nil {
			return false, fmt.Errorf("DJINN_WORKER_MEMORY_GUARD: %w", err)
		}
	}
	if workerMemoryGuard < 0 {
		return false, fmt.Errorf("--worker-memory-guard %g: expected a positive factor (e.g. 2 to 3), or 0 to turn off", workerMemoryGuard)
	}
	if v := os.Getenv("DJINN_PAUSED_MEMORY"); v != "" && !flagSet(flags, "paused-memory") {
		if _, err := fmt.Sscan(v, &pausedMemory); err != nil {
			return false, fmt.Errorf("DJINN_PAUSED_MEMORY: %w", err)
		}
	}
	if pausedMemory < 0 || pausedMemory > 100 {
		return false, fmt.Errorf("--paused-memory %d: expected a percent of the machine's memory, or 0 for never", pausedMemory)
	}
	// The memory brake's threshold: the flag, else DJINN_BRAKE_MEMORY, fix it for this run; else the window's choice in
	// settings.json, which it changes at once (LoadService.SetBrake), else 5 % (read below, once home is known).
	brakeFixed := flagSet(flags, "brake-memory")
	if v := os.Getenv("DJINN_BRAKE_MEMORY"); v != "" && !brakeFixed {
		if _, err := fmt.Sscan(v, &brakeMemory); err != nil {
			return false, fmt.Errorf("DJINN_BRAKE_MEMORY: %w", err)
		}
		brakeFixed = true
	}
	if brakeMemory < 0 || brakeMemory > machine.MostBrakeMemory {
		return false, fmt.Errorf("--brake-memory %d: expected a percent of the machine's memory, up to %d, or 0 for no brake",
			brakeMemory, machine.MostBrakeMemory)
	}
	disk := harness.DiskGuard{Free: diskFree}
	if disk.Trim, err = diskFlag(flags, "disk-trim-gb", diskTrim); err != nil {
		return false, err
	}
	if disk.Full, err = diskFlag(flags, "disk-full-gb", diskFull); err != nil {
		return false, err
	}
	idle, err := ifritIdleFlag(ifritIdle)
	if err != nil {
		return false, err
	}
	home, err := ui.Home()
	if err != nil {
		return false, err
	}
	// Where this djinn up's output starts in the console log, read before it writes there: the start after a crash
	// copies what it wrote last (crashdump).
	console, consoleID := crashdump.ConsoleOffset(filepath.Join(home, LogFile))
	if p, ok := machine.ReadBrake(home); ok && !brakeFixed {
		brakeMemory = p
	}
	// A restore a stop cut between its renames left no data folder: it ends before anything creates one, the lock first.
	var restored []string
	finish := func() error {
		did, err := backup.Finish(home)
		restored = append(restored, did...)
		if err != nil {
			return fmt.Errorf("finish the restore a stop cut: %w", err)
		}
		return nil
	}
	if _, err := os.Stat(home); errors.Is(err, fs.ErrNotExist) {
		if err := finish(); err != nil {
			return false, err
		}
	}
	// One djinn per data directory: a second djinn up brings the first one's window to the front instead. The lock
	// comes before anything writes in the folder: a djinn up the address does not reach (one under wine, in a
	// container, or one starting) holds it too, whatever its version (W86, tilasm L15).
	lock, err := holdHome(home)
	if errors.Is(err, lockx.ErrHeld) {
		if addr, err := server.ReadAddr(home); err == nil && cli.Alive(addr) {
			return false, showRunning(addr, flags)
		}
		return false, fmt.Errorf("another djinn up holds the data folder %s, and does not answer at its address: it is "+
			"starting, or runs where this one cannot reach it (under wine, in a container); stop it, or give this one a "+
			"data folder of its own (DJINN_HOME)", home)
	}
	if err != nil {
		return false, fmt.Errorf("lock the data folder: %w", err)
	}
	defer lock.Release() //nolint:errcheck // Closing the file lets the lock go; the process ends it anyway.
	unclean := false
	var crash crashdump.Found
	crashRead := false
	if addr, err := server.ReadAddr(home); err == nil {
		// A djinn up older than the lock may run on the folder still.
		if cli.Alive(addr) {
			return false, showRunning(addr, flags)
		}
		// The last lines of its standard error and its core go to the crash file before the log keeps it (W1817).
		crash, crashRead = crashdump.Read(home, filepath.Join(home, LogFile))
		fmt.Fprintln(os.Stderr, "djinn: the last djinn up did not stop cleanly; starting again")
		unclean = true
	}
	finishErr := finish()
	for _, line := range restored {
		fmt.Fprintln(os.Stderr, "djinn:", line)
	}
	if finishErr != nil {
		return false, finishErr
	}
	// What djinn up does goes to logs/djinn.log, rolled over (W511); its stop is followed step by step there, and a
	// stop that hangs dumps its goroutines, then exits.
	stopLog, err := logx.Start(home)
	if err != nil {
		return false, fmt.Errorf("open the log: %w", err)
	}
	defer stopLog() //nolint:errcheck // The last line is written; nothing to tell.
	started := time.Now()
	logx.L().Info("djinn up starts", "version", version, "pid", os.Getpid(), "os", runtime.GOOS, "arch", runtime.GOARCH,
		"flags", flagNames(flags))
	if unclean {
		logx.L().Warn("the last djinn up did not stop cleanly", "addr", filepath.Join(home, server.AddrFile))
	}
	if crashRead {
		logx.L().Warn("what the last djinn up left", "pid", crash.Run.Pid, "stderr", crash.Source,
			"lines", len(crash.Lines), "core", crash.Core, "no_core", crash.NoCore)
		if crash.Core != "" || crash.Later {
			go crashdump.KeepCore(home, crash)
		}
	}
	// A crash of this djinn up, or of its web process, leaves a core and how to find its standard error (crashdump).
	crashdump.NoteRun(home, started, console, consoleID)
	if !coresWanted {
		logx.L().Info("no core asked", "why", "off in this test")
	} else if did, err := crashdump.ArmCores(); err != nil {
		logx.L().Info("no core asked", "why", err)
	} else {
		logx.L().Info("core asked", "did", did)
	}
	for _, line := range restored {
		logx.L().Warn("a cut restore", "did", line)
	}
	// A panic of djinn up's own goroutine ends it, its stack in the log first; each goroutine it starts does the same,
	// or recovers where it can go on (a call to the server, a callback of the window).
	defer logx.Crash("djinn up")
	down := logx.NewShutdown(logx.Folder(home))
	defer down.End()
	// The local settings this build reads in a new shape are migrated now, before any reads them; a migration that
	// cannot apply is logged and tried again at the next start, never a failed start (docs/migrations.md).
	plan.Migrate(home)
	// Each stop names its source, which the log says (decision Q84): a signal, Ctrl+Q, the tray, an install.
	ctx, stop, release := stopContext(context.Background(), nil)
	defer release()
	// kill -USR2 <pid>, or djinn debug dump, writes where each goroutine waits to the log folder, without stopping
	// djinn (W504, W511).
	dump := make(chan os.Signal, 1)
	defer notifyDump(dump)()
	go dumpGoroutines(ctx, home, dump, os.Stderr)
	db, err := store.Open(ctx, filepath.Join(home, store.File), plan.Entities()...)
	if err != nil {
		return false, fmt.Errorf("open the database: %w", err)
	}
	defer down.Step("database", func() { db.Close() })
	// The questions stored with the history Djinn appended to their context lose it: their rounds hold it (W114).
	if err := plan.CleanVersions(ctx, db); err != nil {
		return false, fmt.Errorf("clean the questions' versions: %w", err)
	}
	// A transaction that holds the one connection past logx.HeldLong names itself in the log, with a dump (W549).
	go db.Watch(ctx, logx.Folder(home))
	// The workers stop before the database closes: deferred calls run last first.
	savedNotch := machine.ReadNotch(home)
	policy := machine.NotchPolicy(savedNotch)
	policy.Workers = maxWorkers
	policy.WorkerMemory = uint64(workerMemory) << 20
	policy.WorkerMemoryGuard = workerMemoryGuard
	if ui.StampedTestBuild() {
		// The e2e suite's djinn: its shells keep the PATH the suite gave, the fake agents first (terminal.LoginShell).
		terminal.LoginShell = false
	}
	calm := ui.StampedTestBuild() && os.Getenv("DJINN_TEST_MACHINE") == "calm"
	read := readMachine
	switch {
	case read != nil:
	case calm:
		// The e2e suite's djinn (e2e/playwright.config.ts): its fake workers start whatever the machine runs besides.
		read = machine.Calm
	default:
		read = machine.Reader(home)
	}
	monitor := machine.NewMonitor(policy, read)
	// The machine's and the workers' series, kept in the store: the resources panel reads them across restarts.
	history := machine.NewHistory(db)
	defer history.Flush(context.WithoutCancel(ctx))
	// After a stop that was not clean or with the memory near full, or with --paused, no worker resumes (held.go).
	hold := heldStart(ctx, paused, unclean, pausedMemory, monitor.Total(), history.LastMachine)
	// The containers a past run of this Djinn left go in the background: its start never waits on docker, which may
	// take long to answer (Docker Desktop not started, a Windows runner's daemon: W80). The first worker waits for it
	// before it starts, so that none of its own containers goes with them.
	leftovers := make(chan struct{})
	go func() {
		defer close(leftovers)
		defer logx.Crash("remove leftover containers")
		wrap.Remove(ctx, wrap.HomeLabel+"="+home)
	}()
	opts := []harness.Option{
		harness.WithHistory(history),
		harness.WithCapacity(monitor.Capacity),
		harness.WithBarSlots(monitor.BarSlots),
		harness.WithMemory(monitor.Available, policy),
		harness.WithTotal(monitor.Total),
		// Started from the Finder or a desktop menu, Djinn has a bare PATH (fromLauncher): before each start, its PATH
		// gains the folders of the agents installed meanwhile.
		harness.WithBeforeStart(afterLeftovers(ctx, leftovers, beforeStart())),
		// While a task waits for its agent's usage limit, an account changed since lifts it (health.go).
		harness.WithAccount(ui.Account),
		// An outage Djinn suspects from its workers' and commands' errors is confirmed, and seen to end, by one HEAD
		// to the provider's API host every 30 s, only while it is suspected (network.go).
		harness.WithNetworkProbe(harness.ProbeHTTP),
		// A Claude worker whose folder names a folder of transcripts longer than its file system takes keeps no
		// session (W30 on eCryptfs): its start says so, as the project view's To fix does.
		harness.WithNameMax(fsx.NameMax),
	}
	// Each Claude worker's Bash command that neither reads nor edits is admitted by the gates first (gate.Hook).
	if exe, err := os.Executable(); err == nil {
		opts = append(opts, harness.WithAdmit(exe))
	} else {
		logx.L().Warn("no admission of the workers' commands", "err", err)
	}
	if !calm {
		// Under strong memory pressure, the worker that grows outside the gates freezes, its containers too; calm, it
		// thaws (brake.go). The e2e suite's calm machine never presses.
		opts = append(opts, harness.WithBrake(monitor.Snapshot, harness.DefaultBrake(brakeMemory)))
		// Before a worker starts and before push checks, the free space of the data folder's disk and the Go build
		// cache's: low, the cache's old entries go; almost full, the lead hears it and the push checks wait (disk.go).
		opts = append(opts, harness.WithDiskGuard(disk))
	}
	if machine.NotMeasured == "" {
		opts = append(opts, harness.WithMeasure(5*time.Second, machine.ReadWorker))
	}
	// A worker's containers count in its task's series and go once it ends; those a past run of this Djinn left go
	// before any worker starts (leftovers).
	containers := harness.Containers{Remove: wrap.Remove, Pause: wrap.Pause}
	if machine.NotMeasured == "" {
		containers.Read = func(taskID string) (machine.Group, error) {
			return machine.ReadSlice(os.DirFS("/"), path.Join(machine.ContainersSlice, wrap.Slice(taskID)))
		}
	}
	opts = append(opts, harness.WithContainers(containers))
	if enlightenSet {
		opts = append(opts, harness.WithEnlightenWorkers(enlightenWorkers))
	}
	if hold.why != uiv1.HeldStart_HELD_START_UNSPECIFIED {
		fmt.Fprintln(os.Stderr, "djinn: resuming no worker, as", hold.lead)
		logx.L().Warn("djinn up resumes no worker", "held", hold.why.String(), "memory_percent", hold.percent)
		opts = append(opts, harness.WithResumeHeld(hold.lead))
	}
	if idle > 0 {
		opts = append(opts, harness.WithIfritIdle(idle))
	}
	scopes := workerScopes(ctx, os.Stderr, workerCPU, policy.WorkerMemory, policy.WorkerMemoryGuard)
	if scopes != nil {
		opts = append(opts, harness.WithScopes(scopes))
	}
	// The integration of finished work runs its gen, setup and checks under the gates, as djinn gate run does.
	var gates *gate.Gates
	opts = append(opts, harness.WithGates(func(ctx context.Context, name, taskID, what, dir string, first bool, waiting func(string)) (func(), error) {
		held, err := gates.Take(ctx, gate.Request{Name: name, TaskID: taskID, What: what, Dir: dir, First: first}, waiting)
		if err != nil {
			return nil, err
		}
		return held.Give, nil
	}))
	// A batch committed in a project that names an install command: the window proposes to install it. The
	// integration starts once the window's service is there.
	var uiSvc *ui.Service
	opts = append(opts, harness.WithBuilt(func(b harness.Built) { uiSvc.SetBuild(buildOf(b)) }), harness.WithVersion(version))
	workers := harness.New(db, home, harness.Providers(), opts...)
	// What the workers hold is left out of the memory available: the memory Djinn may commit counts it back in.
	monitor.SetWorkerMemory(workers.Resident)
	// The slots forecast a worker at its measured peak, the notch's default only while none is measured.
	monitor.SetWorkerPeak(workers.WorkerPeak)
	defer down.Step("workers", workers.Close)
	if err := workers.Recover(ctx); err != nil {
		return false, err
	}
	workers.Schedule()
	gates = gate.New(monitor, machine.NewPeaks(db), workers)
	gates.Heavy(machine.ReadHeavy(home))
	gates.AloneLimit(machine.ReadAloneLimit(home))
	gates.Keep(machine.NewIntervals(db))
	workers.HeldGates(gates.Held, gates.Waiting)
	workers.HeldAlone(func(taskID string) []string { return heldAlone(gates.Intervals(time.Now(), true), taskID) })
	workers.GatesOutside(gates.Outside)
	workers.GateGrants(func() map[string]time.Time { return heldSince(gates.Intervals(time.Now(), true)) })
	gates.Freed(workers.Wake)
	gates.Track(workers.TrackGate)
	gates.ProjectResolver(func(taskID, dir string) string {
		_, name, _ := machine.Project(ctx, db, taskID, dir)
		return name
	})
	// The gates a project declares in its djinn.yaml, read on its reference branch at each command (L17).
	gates.Declare(func(taskID, dir string) gate.Declared {
		id, name, _ := machine.Project(ctx, db, taskID, dir)
		if id == "" {
			return gate.Declared{}
		}
		project, err := store.Get[*planv1.Project](ctx, db, id)
		if err != nil {
			return gate.Declared{}
		}
		read := workers.ProjectGates(project)
		return gate.Declared{Project: name, File: read.File, Gates: read.Gates}
	})
	seriesRec := machine.NewSeriesRecorder(monitor, machine.ReadWorker)
	seriesRec.Keep(history)
	seriesRec.WriteAbove(float64(pausedMemory))
	seriesRec.ReadSelf(machine.ReadSelf)
	// The Djinn line reads the cgroups of its work, every djinn-*.scope of the slice its scopes are made in (W347).
	seriesRec.ReadWork(func() (machine.Work, error) {
		return machine.ReadWork(os.Getpid(), scopes.Slice(), workers.Cgroups())
	})
	seriesRec.Sample()
	go func() {
		defer logx.Crash("series")
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for n := 1; ; n++ {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				seriesRec.Sample()
				if n%6 == 0 {
					history.Flush(ctx)
				}
			}
		}
	}()
	if machine.NotMeasured == "" {
		// A gate's holder is a process of its own, in no worker's scope: read from its processes.
		gates.Measure(5*time.Second, func(pid int) (machine.Group, error) { return machine.ReadWorker(pid, "") })
	}
	if termDir != "" {
		if termDir, err = filepath.Abs(termDir); err != nil {
			return false, err
		}
	}
	// The terminals hang up before the workers stop: the lead may be driving them. The note of the leads follows
	// them until djinn up stops, and is left as it is before they hang up: a crash, or an error, keeps it.
	leadNotes := newLeadNote(home, os.Stderr)
	// The window's terminal opens in the first project, never in the home folder, where djinn starts from a menu.
	var leadPrompted atomic.Pointer[func()] // what follows the choice the lead shows, once the window's services run
	var leadChanged atomic.Pointer[func()]  // what tells the window that the lead started or ended, once they run
	terminals := terminal.NewManager(terminal.Config{
		Command: terminal.ShellCommand(term), Dir: termDir, BeforeStart: beforeStart(),
		// A lead that ends shows beside Lead in the window, with its exit code, until Lead starts it again.
		Changed: func() {
			leadNotes.update()
			if f := leadChanged.Load(); f != nil {
				(*f)()
			}
		},
		Folder: func() (string, error) { return plan.FirstProjectFolder(ctx, db) },
		// A choice the lead's agent shows (an approval, a folder to trust) shows in the window's attention bar, and
		// as a notification.
		Prompted: func(t *terminal.Terminal) {
			if f := leadPrompted.Load(); f != nil && t.Name == plan.LeadTerminal {
				(*f)()
			}
		},
	})
	leadNotes.terms = terminals
	defer down.Step("terminals", terminals.Close)
	defer down.Step("lead note", leadNotes.freeze)
	if !hasWindow && !browser {
		fmt.Fprintln(os.Stderr, "djinn: this build has no native window, serving the browser instead")
		browser = true
	}
	transport := server.TransportFor(runtime.GOOS)
	if browser {
		transport = server.HTTP
	}
	if uiSvc, err = ui.New(version); err != nil {
		return false, err
	}
	leadNotes.ui = uiSvc
	if hold.why != uiv1.HeldStart_HELD_START_UNSPECIFIED {
		uiSvc.SetHeld(hold.why, hold.percent, workers.Held())
	}
	uiSvc.Shown = func(wishID, terminal string) {
		leadNotes.update()
	}
	uiSvc.Known = func(ctx context.Context, wishID string) bool {
		_, err := store.Get[*planv1.Wish](ctx, db, wishID)
		return !errors.Is(err, store.ErrNotFound)
	}
	// A djinn:// link shows the tilasm's wish, or the wish.
	uiSvc.Linked = func(ctx context.Context, l link.Link) (string, error) { return plan.Linked(ctx, db, l) }
	registerLinks(os.Stderr)
	// The lead a wish kept, before the one lead, is the lead from now on.
	lead := carryLead(ctx, db, os.Stderr)
	// After an update, the terminals that ran before it run again; after a crash, the leads.
	// The lead Djinn drives (decision Q31, Q51) runs in no terminal: a session per batch of its events, once the
	// services run. It is the default (ui.v1.Settings.lead_driven); "leadDriven": false in settings.json runs the lead in
	// its terminal instead.
	driven := machine.ReadLeadDriven(home)
	uiSvc.SetNotResumed(resumeTerminals(home, terminals, uiSvc, lead.GetSessionId(), driven, os.Stderr))
	// Then the lead, unless a lead came back already.
	var leadFailed error
	if driven {
		plan.DriveLead(db, nil)
		logx.L().Info("Djinn drives the lead", "loop", "lead")
	} else {
		leadFailed = resumeLead(ctx, db, home, terminals, uiSvc, os.Stderr)
	}
	updates, err := newUpdater(version, updateCheck, uiSvc, terminals, leadNotes, stop)
	if err != nil {
		return false, err
	}
	defer func() {
		restart = err == nil && updates.Restarting()
		logx.L().Info("djinn up returns", "restart", restart, "err", err)
	}()
	if updates != nil {
		uiSvc.Restart = updates.restart
		// The newer Djinn waiting is named as a build: where it comes from, what it holds against this one.
		updates.describe = func(ctx context.Context, v string) *uiv1.Build {
			if b, ok := workers.DescribeVersion(ctx, v); ok {
				return buildOf(b)
			}
			return nil
		}
		if commit, dirty, ok := localBuild(version); ok {
			updates.fit = func(ctx context.Context, tag string) (harness.ReleaseFit, error) {
				return workers.Release(ctx, commit, dirty, tag)
			}
		}
		go updates.run(ctx)
	}
	uiSvc.Install = func(ctx context.Context, b *uiv1.Build, run ui.InstallRun) (bool, string, error) {
		steps := map[harness.InstallStep]uiv1.InstallStep{
			harness.InstallWaiting:   uiv1.InstallStep_INSTALL_STEP_WAITING,
			harness.InstallPreparing: uiv1.InstallStep_INSTALL_STEP_PREPARING,
			harness.InstallBuilding:  uiv1.InstallStep_INSTALL_STEP_BUILDING,
		}
		report := func(step harness.InstallStep, waiting string) { run.Progress(steps[step], waiting) }
		out, err := workers.Install(harness.InstallWith(ctx, run.Output, run.Low), b.GetWishId(), b.GetProjectId(), b.GetSha(), report)
		if err != nil {
			return false, out, err
		}
		return updates != nil && updates.check(ctx) != "", out, nil
	}
	// An install runs until djinn up stops, whatever becomes of the window's call; a build of the running line
	// installs by itself once no gate is held and the machine is not under pressure.
	uiSvc.Life = ctx
	uiSvc.Busy = func() string {
		if pressure := monitor.Policy().Pressure(monitor.Snapshot()); pressure != "" {
			return "the machine is under pressure: " + pressure
		}
		for _, g := range gates.List() {
			if g.Holder != "" {
				return "gate " + g.Name + ": held by " + g.Holder
			}
		}
		return ""
	}
	workers.Integrate()
	workers.PaceByPresence() // Away, Djinn fetches slower (fetch_pace.go).
	workers.WatchConfig()
	raise := make(chan struct{}, 1)
	var url string // In browser mode, the page to open, token included.
	uiSvc.Window = !browser
	if !browser {
		uiSvc.ChooseFolder = chooseFolder
	}
	uiSvc.Raise = func() {
		if browser {
			fmt.Println("djinn: open", url)
			return
		}
		select {
		case raise <- struct{}{}:
		default: // Already asked.
		}
	}
	// The window takes a global shortcut that brings it forward on what waits for you.
	shortcuts := &ui.Shortcuts{
		Home: home, Store: db, Show: func(wishID string) { leads{terminals, uiSvc}.Show(wishID, "") },
	}
	if !browser {
		uiSvc.Shortcuts = shortcuts
	}
	// The pages of the synced wishes follow every change, until djinn up stops.
	pages := plan.NewPages(db, home, version)
	go pages.Run(ctx)
	// The http server's origin and token, once it listens, or the window's tilasm server's on Linux: a tilasm's local
	// address, for the window's frame, a browser or an agent.
	var httpOrigin, httpToken string
	tilasmURL := func(id string) string {
		if httpToken == "" {
			return ""
		}
		return server.TilasmAddress(httpOrigin, httpToken, id)
	}
	showTilasm := func(wishID, tilasmID string) bool {
		if uiSvc.Raise != nil {
			uiSvc.Raise()
		}
		uiSvc.PresentTilasm(wishID, tilasmID)
		return uiSvc.Window
	}
	var broadcastLoad func(djinnv1.LoadNotch)
	var changeLead func()
	svc := services(db, home, workers, terminals, uiSvc, pages,
		plan.WithShowTilasm(showTilasm), plan.WithTilasmURL(tilasmURL),
		plan.WithLoad(func() djinnv1.LoadNotch { return monitor.Policy().Notch }),
		plan.WithLoadBroadcaster(&broadcastLoad), plan.WithLeadBroadcaster(&changeLead), plan.WithLeadFailed(leadFailed),
		plan.WithIfritWaits(gates.IfritWaits), plan.WithOverlaps(workers.OverlapsBrief), plan.WithNameMax(fsx.NameMax),
		// A tilasm goes on claude.ai by one short Claude call, a paid model run: under the paid gate, as a worker's.
		plan.WithPublisher(&plan.Publisher{Home: home, Gate: func(ctx context.Context, taskID, what string) (func(), error) {
			held, err := gates.Take(ctx, gate.Request{Name: "paid", TaskID: taskID, What: what, Timeout: plan.ArtifactTimeout + time.Minute}, nil)
			if err != nil {
				return nil, err
			}
			return held.Give, nil
		}}),
	)
	loadPrefix, loadHandler := machine.LoadHandler(home, monitor, workers.SetPolicy, func(n djinnv1.LoadNotch) {
		if broadcastLoad != nil {
			broadcastLoad(n)
		}
	}, workers.WorkerMemory, machine.WithLoadRunningWorkers(workers.Running),
		machine.WithLoadPausedWorkers(workers.Paused),
		machine.WithLoadForcedWorkers(workers.Forced),
		machine.WithLoadLowerPauses(workers.LowerPauses),
		machine.WithLoadWorkerForecast(workers.WorkerForecast),
		machine.WithLoadOutside(seriesRec.Outside),
		machine.WithLoadBrake(machine.BrakeSetting{Percent: brakeMemory, Fixed: brakeFixed, Apply: workers.SetBrake}),
		machine.WithLoadStreamer(func(stream func(context.Context, func(*djinnv1.LoadServiceWatchResponse) error) error) {
			uiSvc.WatchLoad = stream
		}),
	)
	svc[loadPrefix] = loadHandler
	// A sign-in set aside as signed out, or back, shows in the window's attention bar (LeadService.Get).
	workers.WatchSignIns(func() {
		if changeLead != nil {
			changeLead()
		}
	})
	if driven {
		lead := &plan.Wishes{Store: db, Home: home, Language: render.SystemLanguage(), Workers: workers}
		go workers.LeadDriver(lead, func() {
			if changeLead != nil {
				changeLead()
			}
		}).Run(ctx)
	}
	machinePrefix, machineHandler := machine.Handler(monitor, workers.Running, workers.Uses,
		machine.WithSeriesRecorder(seriesRec),
		machine.WithHistory(history),
		machine.WithSeriesWorkers(workers.RunsSeries),
		machine.WithSeriesIntervals(gates.Intervals),
		machine.WithNetwork(workers.NetworkDownSince),
		machine.WithDiskFolders(workers.DiskFolders),
		machine.WithDiskItems(workers.DiskItems),
		machine.WithDiskMeasure(workers.DiskState, workers.MeasureDisk),
		machine.WithDiskFreeing(workers.Freeing),
	)
	svc[machinePrefix] = machineHandler
	gatePrefix, gateHandler := gate.Handler(gates, gate.WithPast(gate.StorePast(db)))
	svc[gatePrefix] = gateHandler
	costsPrefix, costsHandler := machine.CostsHandler(db)
	svc[costsPrefix] = costsHandler
	backupPrefix, backupHandler := backup.Handler(db, home, version)
	svc[backupPrefix] = backupHandler
	queryPrefix, queryHandler, err := query.Handler(db)
	if err != nil {
		return false, err
	}
	svc[queryPrefix] = queryHandler
	if profiles {
		svc[server.ProfilePath] = server.Profiles()
	}
	svc[server.DumpPath] = server.Dump(logx.Folder(home))
	h := server.Handler(djinn.UI(), djinn.Docs(), svc)
	// The developer's own requests keep the ifrits lit; a worker's, inside WorkerContext, do not.
	h = harness.Touching(h, workers.Presence())
	h = server.WorkerContext(h, func(ctx context.Context, peerPID int, token string) context.Context {
		if caller := workers.Caller(peerPID, token); caller != nil {
			return plan.WithCaller(ctx, caller)
		}
		return ctx
	})

	var ln net.Listener
	var addr string
	switch transport {
	case server.Wails:
		if ln, err = server.ListenUnix(filepath.Join(home, server.SocketFile)); err != nil {
			return false, err
		}
		addr = "unix://" + ln.Addr().String()
	case server.HTTP:
		if ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err != nil {
			return false, err
		}
		origin := "http://" + ln.Addr().String()
		token := server.NewToken()
		httpOrigin, httpToken = origin, token // Before the server serves: its handlers read them.
		url = origin + "/?token=" + token
		addr = url
		h = server.Guard(h, token, origin)
	}
	// On Linux the window frames each tilasm from a loopback server of its own, which serves the tilasms' files only:
	// WebKitGTK plays no sound nor video of a page at wails:// (W1554, server.TilasmFrames). Without it, the tilasms
	// show at wails:// all the same, silent.
	var framesOrigin string
	if transport == server.Wails && runtime.GOOS == "linux" {
		if frames, err := net.Listen("tcp", "127.0.0.1:0"); err != nil {
			logx.L().Warn("tilasm server: the window frames the tilasms at wails://, their media do not play", "err", err)
		} else {
			token := server.NewToken()
			framesOrigin = "http://" + frames.Addr().String()
			httpOrigin, httpToken = framesOrigin, token // Before the server serves, as above.
			files := server.TilasmFrames(svc[server.TilasmPrefix], token, server.WindowOrigin)
			go func() {
				defer logx.Crash("serve tilasms")
				if err := server.Serve(ctx, frames, files); err != nil {
					logx.L().Warn("tilasm server", "err", err)
				}
			}()
		}
	}
	remove, err := server.WriteAddr(home, addr)
	if err != nil {
		ln.Close()
		return false, err
	}
	defer down.Step("address", remove)
	served := make(chan error, 1)
	go func() {
		defer logx.Crash("serve")
		served <- server.Serve(ctx, ln, h)
	}()
	if afterServe != nil {
		go afterServe()
	}
	// Once asked to stop, the window and the server are waited for; a restart that hangs starts the newer djinn all
	// the same before it exits.
	down.BeforeExit = func() {
		if updates == nil || !updates.Restarting() {
			return
		}
		remove()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		startDetached(ctx, home, os.Stderr, append([]string{"up"}, args...)...) //nolint:errcheck // Exiting: it runs alone.
	}
	closed := make(chan struct{})
	defer close(closed)
	go func() {
		defer logx.Crash("shutdown")
		<-ctx.Done()
		down.Begin(stopWhy(ctx))
		defer down.Start("window and server")()
		<-closed
	}()
	// The window tells what waits for the developer in an active wish by system notifications: questions, tasks
	// that wait or failed, wishes ready to review. A click shows the wish there; an answer from one goes through the
	// server, as the window's would.
	notices := &ui.Notices{
		Store: db, Language: render.SystemLanguage(),
		Show:   func(wishID, target string) { leads{terminals, uiSvc}.ShowAt(wishID, "", target) },
		Answer: func(ctx context.Context, id string, choice planv1.Choice) error { return answer(ctx, addr, id, choice) },
	}
	uiSvc.Notices = notices
	// The window's touches keep the ifrits lit, as the Keep lit button of the warning Djinn shows before one goes out.
	uiSvc.Touched, notices.KeepLit = workers.Presence().Touch, workers.Presence().Touch
	workers.WarnIfrits(notices.IfritWarning)
	go notices.Run(ctx)
	prompted := func() {
		changeLead()
		notices.LeadPrompt(leads{terminals, uiSvc}.Prompt(plan.LeadTerminal))
	}
	leadPrompted.Store(&prompted)
	// The window learns that the lead's terminal started or ended, not that another terminal did.
	var leadSeen struct {
		sync.Mutex
		t      *terminal.Terminal
		exited bool
	}
	leadChange := func() {
		t := terminals.Latest(plan.LeadTerminal)
		exited := t != nil && t.Exited()
		leadSeen.Lock()
		same := leadSeen.t == t && leadSeen.exited == exited
		leadSeen.t, leadSeen.exited = t, exited
		leadSeen.Unlock()
		if !same {
			changeLead()
		}
	}
	leadChanged.Store(&leadChange)

	// A link macOS gives the app, clicked anywhere: the window shows it, or says it does not know it.
	openLinks := func(raw string) {
		if _, err := uiSvc.OpenLink(ctx, connect.NewRequest(&uiv1.UiServiceOpenLinkRequest{Url: raw})); err != nil {
			logx.L().Warn("open a link", "url", logx.Cut(raw, 200), "err", err)
		}
	}
	switch {
	case browser:
		fmt.Println("djinn: open", url)
		err = <-served
	default:
		cfg := windowConfig{raise: raise, notices: notices, shortcuts: shortcuts, links: openLinks, quit: stop, back: workers.Back}
		if transport == server.Wails {
			// Every response of wails:// is made close-on-exec once its pipe exists (server.KeepPipes): a process
			// started meanwhile held it open, and the page waited for its end (W1932).
			cfg.assets = server.KeepPipes(framesFrom(ui.FromWindow(server.WholeWrites(h)), framesOrigin))
			// When the web process of the window's page ends (W353, W366), on Linux, it is logged with WebKit's state
			// and the kernel's GPU hangs, told here and by a notification, loaded again, then given a new view
			// (software rendering after a GPU hang only). A page that makes no call window.Silence after its load
			// finished (W373, W172) is logged with a probe of the page, and loaded again once, told nowhere else
			// (decisions Q108, Q111): its calls are counted through the window's handler.
			if runtime.GOOS == "linux" {
				cfg.watch = &window.Watch{Started: started, Tell: windowTold(os.Stderr, notices, render.SystemLanguage())}
				// A test build takes another threshold, to see the silent reload (e2e/native relaunch_test.go).
				if ui.StampedTestBuild() {
					if after, err := time.ParseDuration(os.Getenv("DJINN_WINDOW_SILENCE")); err == nil {
						cfg.watch.After = after
					}
				}
				cfg.assets = cfg.watch.Handler(cfg.assets)
			}
		} else {
			cfg.url = url
		}
		err = openWindow(ctx, cfg)
		stop(stopWindow) // The window is closed: stop the server too.
		err = errors.Join(err, <-served)
	}
	// Stopped as asked (Quit, Ctrl+Q, a signal): the leads are not reopened at the next start, unless it restarts.
	leadNotes.quit()
	return false, err
}

// services returns the Connect services, by path prefix: the window's, the plan's on the database and the data
// folder home, the tasks' on the harness, and the terminals'.
func services(
	db *store.Store, home string, h *harness.Harness, terminals *terminal.Manager, uiSvc *ui.Service, pages *plan.Pages,
	more ...plan.Option,
) map[string]http.Handler {
	demoPrefix, demoHandler := demov1connect.NewDemoServiceHandler(demo.Service{})
	uiPrefix, uiHandler := uiv1connect.NewUiServiceHandler(uiSvc)
	language := render.SystemLanguage()
	out := plan.Handlers(db, append([]plan.Option{plan.WithAnswered(h.Answered), plan.WithEnlightened(h.Enlightened),
		plan.WithIterated(h.Iterated), plan.WithLaunch(h.LaunchPlan), plan.WithLeads(leads{terminals, uiSvc}),
		plan.WithPages(pages), plan.WithLanguage(language), plan.WithWatchers(h.SpawnWatcher), plan.WithHome(home),
		plan.WithWorkers(h), plan.WithPusher(h), plan.WithFillModels(h.FillModels), plan.WithClock(h.Now),
		plan.WithUsage(h.Usage), plan.WithRecheck(h.RecheckSignIns)}, more...)...)
	// A watcher wakes the lead of its wish, as an answer does; its done line offers to grant a wish made from a
	// template.
	wishes := &plan.Wishes{Store: db, Leads: leads{terminals, uiSvc}, Language: language, Workers: h}
	h.TellLeads(wishes.Tell)
	// The lead's events wait in its queue, which djinn lead watch hands out (decision Q191); without a watch, one
	// line says they wait.
	h.NotifyLead(wishes.Notify)
	wishes.RemindLead()
	// A request to investigate the last djinn up stored but left without a follow-up gets its investigator, or the
	// lead's event, now.
	h.ResumeInvestigations()
	// A task whose blocking question was answered as the last djinn up stopped, before it was continued, is now.
	h.ResumeDecisions()
	h.OnWatched(wishes.Watched)
	// The inbox sources of the projects' skills run until djinn up stops; what they print waits for a click.
	h.RunSources((&plan.Inbox{Wishes: wishes}).Receive)
	out[demoPrefix] = demoHandler
	out[uiPrefix] = uiHandler
	taskPrefix, taskHandler := harness.Handler(h)
	out[taskPrefix] = taskHandler
	planPrefix, planHandler := harness.PlanHandler(h)
	out[planPrefix] = planHandler
	servePrefix, serveHandler := harness.ServeHandler(h)
	out[servePrefix] = serveHandler
	terminalPrefix, terminalHandler := terminal.Handler(terminals)
	out[terminalPrefix] = terminalHandler
	// Dictation into the window's fields: the model is in the data folder, loaded at the first dictation.
	dictationPrefix, dictationHandler := dictation.Handler(&dictation.Driver{Paths: dictation.PathsIn(home)})
	out[dictationPrefix] = dictationHandler
	return out
}

// leads runs the leads of the wishes in the terminals of the window, and shows them there.
type leads struct {
	terminals *terminal.Manager
	ui        *ui.Service
}

func (l leads) Open(name, line, dir, exclusive string) ([]string, string, bool, error) {
	command := terminal.ShellCommand(line)
	if command == nil {
		command = terminal.Shell()
	}
	t, attached, err := l.terminals.OpenExclusive(name, command, dir, 0, 0, exclusive)
	if err != nil {
		return nil, "", false, err
	}
	return t.Command, t.Dir, attached, nil
}

func (l leads) Say(name, line string) error { return l.terminals.Say(name, line) }

func (l leads) SayText(name, text string) (bool, error) { return l.terminals.SayText(name, text) }

func (l leads) Running(name string) bool { return l.terminals.IsRunning(name) }

// Exit is how the lead's program ended on its own: a lead closed on request (its tab's ×, another agent, Djinn
// stopping) is no news.
func (l leads) Exit(name string) *planv1.LeadExit {
	t := l.terminals.Latest(name)
	if t == nil || t.HungUp() {
		return nil
	}
	if _, _, exited, code := t.State(); exited {
		return &planv1.LeadExit{Code: int32(code)}
	}
	return nil
}

func (l leads) Command(name string) []string {
	if t := l.terminals.Lookup(name); t != nil {
		return t.Command
	}
	return nil
}

func (l leads) Close(name string) { l.terminals.Hangup(name) }

func (l leads) Prompt(name string) *planv1.LeadPrompt {
	t := l.terminals.Lookup(name)
	if t == nil {
		return nil
	}
	p := t.Prompt()
	if p == nil {
		return nil
	}
	return &planv1.LeadPrompt{Title: p.Title, Lines: p.Lines, Options: p.Options}
}

func (l leads) Choose(name, title string, lines, options []string, index int) error {
	t := l.terminals.Lookup(name)
	if t == nil {
		return plan.ErrNoChoice
	}
	err := t.Choose(title, lines, options, index)
	if errors.Is(err, terminal.ErrNoPrompt) || errors.Is(err, terminal.ErrExited) {
		return plan.ErrNoChoice
	}
	return err
}

func (l leads) Show(wishID, name string) { l.ShowAt(wishID, name, "") }

// ShowAt is Show with an element of the wish in view (UiServiceWatchShowResponse.target).
func (l leads) ShowAt(wishID, name, target string) {
	if l.ui.Raise != nil {
		l.ui.Raise()
	}
	l.ui.PresentAt(wishID, name, target)
}

// answer answers a question through the djinn that answers at addr.
func answer(ctx context.Context, addr, questionID string, choice planv1.Choice) error {
	client, base, err := cli.Dial(addr)
	if err != nil {
		return err
	}
	_, err = planv1connect.NewQuestionServiceClient(client, base).Answer(ctx, connect.NewRequest(&planv1.QuestionServiceAnswerRequest{
		Question: &planv1.QuestionRef{Ref: &planv1.QuestionRef_Id{Id: questionID}}, Choice: choice,
		By: planv1.Closer_CLOSER_DEVELOPER,
	}))
	return err
}

// holdHome takes the lock of the data folder home, which it creates when missing: lockx.ErrHeld while another djinn up
// runs on it.
func holdHome(home string) (*lockx.Lock, error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	return lockx.Hold(filepath.Join(home, server.LockFile))
}

// ifritIdleFlag reads djinn up --ifrit-idle: a duration from 5 minutes to 4 hours, in whole minutes; 0 for none given.
func ifritIdleFlag(s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 5*time.Minute || d > 4*time.Hour || d%time.Minute != 0 {
		return 0, fmt.Errorf("--ifrit-idle %s: expected whole minutes from 5m to 4h, like 30m or 1h30m", s)
	}
	return d, nil
}

// flagSet tells whether the command line set the flag name.
// diskFlag is a disk threshold of djinn up in bytes: the flag name, given; else its environment variable, set; else
// the flag's default, v.
func diskFlag(flags *flag.FlagSet, name string, v int) (uint64, error) {
	env := "DJINN_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
	if e := os.Getenv(env); e != "" && !flagSet(flags, name) {
		if _, err := fmt.Sscan(e, &v); err != nil {
			return 0, fmt.Errorf("%s: %w", env, err)
		}
	}
	if v < 0 {
		return 0, fmt.Errorf("--%s %d: expected GB, or 0 for never", name, v)
	}
	return uint64(v) * harness.GB, nil
}

// diskFree is the space Djinn may use on the file system that holds dir.
func diskFree(dir string) (uint64, error) {
	d, err := machine.ReadDisk(dir)
	if err != nil {
		return 0, err
	}
	return d.Available, nil
}

func flagSet(flags *flag.FlagSet, name string) bool {
	set := false
	flags.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

// onOff reads on or off, and the other words strconv.ParseBool reads.
func onOff(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on":
		return true, nil
	case "off":
		return false, nil
	}
	on, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%q: expected on or off", v)
	}
	return on, nil
}

// showRunning asks the djinn that answers at addr to bring its window to the front, and says so.
func showRunning(addr string, flags *flag.FlagSet) error {
	client, base, err := cli.Dial(addr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := uiv1connect.NewUiServiceClient(client, base).Show(ctx, connect.NewRequest(&uiv1.UiServiceShowRequest{}))
	if err != nil {
		return fmt.Errorf("djinn is already running, but does not answer: %w", err)
	}
	ignored := ""
	flags.Visit(func(f *flag.Flag) { ignored += " --" + f.Name })
	if ignored != "" {
		ignored = " (ignored:" + ignored + ")"
	}
	if res.Msg.GetWindow() {
		fmt.Println("djinn is already running: its window is in front" + ignored)
		return nil
	}
	fmt.Println("djinn is already running: open " + addr + ignored)
	return nil
}

// registerLinks makes this djinn the handler of djinn:// links for the user, on Windows, when there is none: a release
// installed by hand has no installer to do it. A development build never does: it must not take the links of the
// Djinn you use. Elsewhere the install registers them (tools/icons, tools/macapp).
func registerLinks(w io.Writer) {
	if ui.Develop {
		return
	}
	if ok, err := link.Registered(); err != nil || ok {
		return
	}
	exe, err := os.Executable()
	if err == nil {
		err = link.Register(exe)
	}
	if err != nil {
		fmt.Fprintf(w, "djinn: djinn:// links will not open Djinn: %v\n", err)
		logx.L().Warn("register djinn:// links", "err", err)
	}
}

// workerScopes are the systemd scopes the workers run in, one each, their CPU capped at cpu percent of a core and
// their memory at memory bytes (0: uncapped) or dynamically guarded (guard > 0); nil where there are none: djinn up
// says why, once, and workers run in their process group.
func workerScopes(ctx context.Context, w io.Writer, cpu int, memory uint64, guard float64) *machine.Scopes {
	scopes, notes, err := machine.ProbeScopes(ctx, cpu, memory)
	if err != nil {
		uncapped := ""
		if cpu > 0 || memory > 0 || guard > 0 {
			uncapped = ", uncapped"
		}
		fmt.Fprintf(w, "djinn: %v; workers run in their process group%s\n", err, uncapped)
		logx.L().Warn("no systemd scope for the workers", "err", err)
		return nil
	}
	if guard > 0 && !scopes.MemoryController && memory == 0 {
		notes = append(notes, fmt.Errorf("%w: systemd does not give the memory controller to your user (%s)", machine.ErrNoMemoryLimit, machine.Delegate).Error())
	}
	for _, note := range notes {
		fmt.Fprintf(w, "djinn: %s\n", note)
	}
	var caps []string
	if scopes.CPU > 0 {
		caps = append(caps, fmt.Sprintf("its CPU capped at %d%% of a core", scopes.CPU))
	}
	if scopes.Memory > 0 {
		caps = append(caps, fmt.Sprintf("its memory at %d MiB", scopes.Memory>>20))
	}
	if guard > 0 && (scopes.MemoryController || memory > 0) {
		caps = append(caps, fmt.Sprintf("its memory guarded at %gx provider peak", guard))
	}
	if len(caps) > 0 {
		fmt.Fprintf(w, "djinn: each worker runs in a systemd scope of its own, %s\n", strings.Join(caps, ", "))
	}
	return scopes
}

// buildOf is a build committed, as the window proposes it.
func buildOf(b harness.Built) *uiv1.Build {
	summaries := make([]*uiv1.TaskSummary, len(b.Summaries))
	for i, s := range b.Summaries {
		summaries[i] = &uiv1.TaskSummary{
			Code:    s.Code,
			Title:   s.Title,
			Summary: s.Summary,
		}
	}
	return &uiv1.Build{
		WishId: b.WishID, WishTitle: b.WishTitle, ProjectId: b.ProjectID, Project: b.Project, Branch: b.Branch, Sha: b.Sha,
		Tasks: b.Tasks, Changes: b.Changes, Summaries: summaries, Install: b.Install,
		Base: b.Base, Running: b.Running, ChangesCount: int32(b.ChangesCount), Lacks: b.Lacks, LacksCount: int32(b.LacksCount),
		Continues: b.Continues,
	}
}

// flagNames names the flags the command line set, without their values.
func flagNames(flags *flag.FlagSet) []string {
	var names []string
	flags.Visit(func(f *flag.Flag) { names = append(names, f.Name) })
	return names
}

// afterLeftovers is what runs before a worker starts: it waits until done is closed, the containers a past run left
// removed, or ctx ends; then runs then, when not nil.
func afterLeftovers(ctx context.Context, done <-chan struct{}, then func()) func() {
	return func() {
		select {
		case <-done:
		case <-ctx.Done():
		}
		if then != nil {
			then()
		}
	}
}
