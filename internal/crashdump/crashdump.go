// Package crashdump keeps what ended a djinn up that stopped without a clean stop, when Go's own crash output has
// nothing to say: a C heap crash (W1817, tilasm L162). On 09/12 a glibc abort ("corrupted double-linked list") ended a
// djinn up and its window: no core, no Go crash file, a line in the user journal only. Now each djinn up notes how to
// find its standard error (RunFile, NoteRun), and on Linux asks for a core of itself and of what it starts, the
// window's web process first (ArmCores). The next start after a stop that was not clean copies the last lines of that
// standard error into the crash file, with the time (Read), and the core into CoresDir (KeepCore). README.md says it
// in full, with its limits.
package crashdump

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/empowill/djinn/internal/logx"
)

const (
	// RunFile, in the log folder, says how to find the standard error and the core of the running djinn up: its
	// process, its start, its systemd unit, where it starts in the console log.
	RunFile = "run.json"
	// CoresDir, in the data folder, holds the core of the last djinn up that crashed, or of its web process: one, the
	// latest, as a core is the size of the process.
	CoresDir = "cores"
	// stderrLines is how many of its last lines of standard error the crash file gets.
	stderrLines = 40
	// stderrRead is how many of its last lines are read, to cut the copy of Go's report: the runtime writes it on the
	// standard error too, a few hundred lines, after what came before it.
	stderrRead = 5000
)

// Run is what RunFile holds.
type Run struct {
	Pid   int       `json:"pid"`
	Start time.Time `json:"start"`
	// Unit is the systemd unit djinn up ran in (app-gnome-djinn-734154.scope, started from the desktop menu): the
	// journal keeps what it and the web process wrote on their standard error under it.
	Unit string `json:"unit,omitempty"`
	// Console is where its output starts in the console log, when it wrote there (a djinn up started in the
	// background); -1 when it wrote elsewhere.
	Console int64 `json:"console"`
	// ConsoleID knows the console log again once a start rolled it over (fileID); 0 where the system gives none.
	ConsoleID uint64 `json:"console_id,omitempty"`
}

// ConsoleOffset is where this djinn up's output starts in the console log at console, when its standard error is that
// file (a djinn up started in the background); -1 otherwise. It is read before djinn up writes there. id knows the
// file again after a rename (fileID).
func ConsoleOffset(console string) (off int64, id uint64) {
	out, err := os.Stderr.Stat()
	if err != nil {
		return -1, 0
	}
	if in, err := os.Stat(console); err != nil || !os.SameFile(out, in) {
		return -1, 0
	}
	// The background start opened it to append, at its end, and handed the same open file over.
	off, err = os.Stderr.Seek(0, io.SeekCurrent)
	if err != nil {
		return -1, 0
	}
	return off, fileID(os.Stderr)
}

// NoteRun writes the RunFile of this djinn up, started at start, its output at console in the console log, which
// consoleID knows again.
func NoteRun(home string, start time.Time, console int64, consoleID uint64) {
	run := Run{Pid: os.Getpid(), Start: start, Unit: ownUnit(), Console: console, ConsoleID: consoleID}
	b, _ := json.Marshal(run)
	if err := os.WriteFile(filepath.Join(logx.Folder(home), RunFile), b, 0o600); err != nil {
		logx.L().Warn("note the run: the next start after a crash will not find its standard error", "err", err)
	}
}

// ReadRun reads the RunFile the last djinn up of home left.
func ReadRun(home string) (Run, bool) {
	b, err := os.ReadFile(filepath.Join(logx.Folder(home), RunFile))
	if err != nil {
		return Run{}, false
	}
	var run Run
	if json.Unmarshal(b, &run) != nil || run.Pid <= 0 {
		return Run{}, false
	}
	return run, true
}

// Found is what the start after a stop that was not clean found of it.
type Found struct {
	Run    Run
	Source string   // where the lines come from: the journal, the console log
	Lines  []string // the last lines of its standard error
	Core   string   // the core found, in the system's folder; empty when none
	NoCore string   // why there is none
	Later  bool     // a core may still come: KeepCore looks for it again
}

// Read, at a start after a stop that was not clean, finds the last lines of the standard error of the djinn up
// that ended, and its core, and writes them into the crash file of the log folder before logx.Start keeps it. Go's
// own report of a panic or a fatal error, when it wrote one, comes first in it. It returns what it found, to log once
// the log is open; ok is false when the last djinn up left no RunFile. console is the console log: where a djinn up
// started in the background writes its output.
func Read(home, console string) (found Found, ok bool) {
	run, ok := ReadRun(home)
	if !ok {
		return Found{}, false
	}
	found.Run = run
	crashFile := filepath.Join(logx.Folder(home), logx.CrashFile)
	if run.Console >= 0 {
		found.Source, found.Lines = consoleName(home, console), consoleTail(console, run.Console, run.ConsoleID)
	}
	if len(found.Lines) == 0 {
		found.Source, found.Lines = journalTail(run)
	}
	found.Core, found.NoCore, found.Later = findCore(run)
	if found.Later {
		found.NoCore += fmt.Sprintf("; looked for again for %s after this start, and added below when found",
			lateCore)
	}
	found.Lines = beforeReport(found.Lines, crashFile)
	if err := writeCrash(crashFile, home, found); err != nil {
		found.NoCore += "; the crash file: " + err.Error()
	}
	return found, true
}

// consoleName is console as the crash file names it: under home when it is there.
func consoleName(home, console string) string {
	if rel, err := filepath.Rel(home, console); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return console
}

// writeCrash adds what found says to the crash file at path: after Go's report when there is one, its time kept,
// which names it at the start (logx.keepCrash); else in a new one, at the time of its last line.
func writeCrash(path, home string, found Found) error {
	var b strings.Builder
	last := "nothing"
	if n := len(found.Lines); n > 0 {
		last = found.Lines[n-1]
	}
	fmt.Fprintf(&b, "djinn up %d, started %s, stopped without a clean stop; its last line on its standard error: %s\n",
		found.Run.Pid, found.Run.Start.Format(time.RFC3339), last)
	if len(found.Lines) > 0 {
		fmt.Fprintf(&b, "\nIts last %d lines of standard error (%s):\n%s\n", len(found.Lines), found.Source,
			strings.Join(found.Lines, "\n"))
	} else {
		fmt.Fprintf(&b, "\nNone of its standard error found (%s).\n", found.Source)
	}
	if found.Core != "" {
		fmt.Fprintf(&b, "\nCore: %s, copied to %s\n", found.Core, KeptCore(home, found.Core))
	} else {
		fmt.Fprintf(&b, "\nNo core: %s\n", found.NoCore)
	}
	when := time.Now()
	if t, ok := lineTime(last); ok {
		when = t
	}
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		// Go wrote its report: it says what djinn up died of; ours follows, and its time stays.
		when = info.ModTime()
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		_, err = f.WriteString("\n" + b.String())
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	} else if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Chtimes(path, when, when)
}

// beforeReport is the last stderrLines of lines before the copy of Go's report in the crash file at path, when Go
// wrote one: the crash file holds it already, and what came before it (a C library's message, the last words of the
// window) is what the lines are for.
func beforeReport(lines []string, path string) []string {
	if first := firstLine(path); first != "" {
		for i := len(lines) - 1; i >= 0; i-- {
			if strings.HasSuffix(lines[i], first) {
				lines = lines[:i]
				break
			}
		}
	}
	return lines[max(len(lines)-stderrLines, 0):]
}

// firstLine is the first line of the file at path that is not empty, or "".
func firstLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if line := strings.TrimSpace(s.Text()); line != "" {
			return line
		}
	}
	return ""
}

// lineTime is the time a journal line starts with (journalctl -o short-iso-precise).
func lineTime(line string) (time.Time, bool) {
	first, _, _ := strings.Cut(line, " ")
	t, err := time.Parse(time.RFC3339Nano, first)
	return t, err == nil
}

// consoleTail is the last lines of the console log at path from offset from on: what the last djinn up wrote there.
// A start that rolled it over past logx.MaxSize left them in the first older one: the file whose fileID is id, or,
// where the system gives none (id 0), the one at path when it is shorter than from.
func consoleTail(path string, from int64, id uint64) []string {
	if id != 0 {
		path = sameFile(id, path, path+".1")
	} else if info, err := os.Stat(path); err == nil && info.Size() < from {
		path += ".1"
	}
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return nil
	}
	return lastLines(f, stderrRead)
}

// lastLines is the last n lines r holds, empty ones left out.
func lastLines(r io.Reader, n int) []string {
	var lines []string
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64<<10), 1<<20)
	for s.Scan() {
		line := strings.TrimRight(s.Text(), "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines = append(lines, logx.Cut(line, 2000))
		if len(lines) > n {
			lines = lines[1:]
		}
	}
	return lines
}

// sameFile is the first of paths whose fileID is id, or "".
func sameFile(id uint64, paths ...string) string {
	for _, p := range paths {
		if f, err := os.Open(p); err == nil {
			same := fileID(f) == id
			f.Close()
			if same {
				return p
			}
		}
	}
	return ""
}

// lateCore is how long KeepCore looks for a core the start did not find: the system may write it after the start.
const lateCore = time.Minute

// KeepCore, in its own goroutine once the log is open, copies the core found of the last djinn up into CoresDir.
// When the start found none but one may still come, it looks again every 2 s for lateCore (lookLate), then names the
// core in the crash file the start wrote: logx.Start kept it by then, the latest of logx.Crashes.
func KeepCore(home string, found Found) {
	keepCore(home, found, 2*time.Second)
}

// keepCore is KeepCore, its core taken as whole once its size held for steady: a test passes a short one.
func keepCore(home string, found Found, steady time.Duration) {
	defer logx.Crash("keep the last core")
	core := found.Core
	if core == "" && found.Later {
		if core = lookLate(found.Run, findCore, 2*time.Second, lateCore); core == "" {
			logx.L().Info("no late core", "pid", found.Run.Pid, "waited", lateCore)
			return
		}
		if crashes := logx.Crashes(logx.Folder(home)); len(crashes) > 0 {
			line := fmt.Sprintf("\nCore, found after the start: %s, copied to %s\n", core, KeptCore(home, core))
			if err := appendLine(crashes[len(crashes)-1], line); err != nil {
				logx.L().Warn("name the late core in the crash file", "err", err)
			}
		}
	}
	if core == "" {
		return
	}
	if err := copyCore(home, core, steady); err != nil {
		logx.L().Warn("keep the last core", "core", core, "err", err)
		return
	}
	logx.L().Info("kept the last core", "core", KeptCore(home, core))
}

// lookLate looks for the core of run with find every tick, within within, and returns it, or "" when none came.
func lookLate(run Run, find func(Run) (string, string, bool), every, within time.Duration) string {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for deadline := time.Now().Add(within); time.Now().Before(deadline); {
		<-tick.C
		if core, _, later := find(run); core != "" || !later {
			return core
		}
	}
	return ""
}

// appendLine adds line to the file at path, its time kept: it names the crash.
func appendLine(path, line string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(line)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Chtimes(path, info.ModTime(), info.ModTime())
}

// copyCore copies the core at src into CoresDir of home, once the system wrote it whole (its size the same over
// steady, within 2 minutes), then removes the core kept before: one is kept, the latest.
func copyCore(home, src string, steady time.Duration) error {
	size := int64(-1)
	for deadline := time.Now().Add(2 * time.Minute); ; {
		info, err := os.Stat(src)
		if err != nil {
			return err
		}
		if info.Size() == size {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s still grows after 2 minutes", src)
		}
		size = info.Size()
		time.Sleep(steady)
	}
	dst := KeptCore(home, src)
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := copyFile(src, dst+".part"); err != nil {
		os.Remove(dst + ".part")
		return err
	}
	if err := os.Rename(dst+".part", dst); err != nil {
		return err
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if path := filepath.Join(dir, e.Name()); path != dst {
			os.Remove(path)
		}
	}
	return nil
}

// KeptCore is where copyCore keeps the core at src: under its name, its end only past 100 bytes (apport's names hold
// the program's path; eCryptfs takes 143 bytes): the end names the user, the boot, the process and its start.
func KeptCore(home, src string) string {
	name := filepath.Base(src)
	if len(name) > 100 {
		name = "core." + strings.TrimLeft(name[len(name)-95:], "._")
	}
	return filepath.Join(home, CoresDir, name)
}

// copyFile copies src to a new dst, readable by the owner only.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
