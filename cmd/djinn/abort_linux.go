package main

import (
	"bufio"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// corePattern says where the kernel sends a core: a program (|…), a path, or a name in the folder of the process
	// that crashed.
	corePattern = "/proc/sys/kernel/core_pattern"
	// apportCores is where apport (Ubuntu's core_pattern) writes the core of a program that is not in a package, as
	// djinn, when the process's core limit allows it: core.<exe>.<uid>.<boot>.<pid>.<start>, the latest 5 per user.
	apportCores = "/var/lib/apport/coredump"
	// apportReports is where apport writes the report of a program of a package, as WebKitWebProcess, with its core.
	apportReports = "/var/crash"
	// coreLimit is the core size djinn up asks for: a djinn up holds 0.3 to 1 GB; what it starts inherits the limit,
	// and a core past it is dropped rather than filling the system's folder (a Node of 4 GB).
	coreLimit = 2 << 30
)

// armCores asks the kernel for a core of djinn up when it crashes, and of what it starts, which inherits the limit: the
// window's web process, where the glibc aborts of 27/11, 08/12 and 09/12 happened (tilasm L162). A fatal signal Go
// catches (an abort in C code, a segmentation fault) then raises it again, which writes the core, rather than exit 2.
// When the core pattern names a folder relative to the process, it sets the limit to 0 instead, for djinn up and what
// it starts: a crash would leave a core of process memory in the folder it ran in, a worker's worktree. It returns
// what it did, for the log.
func armCores() (string, error) {
	if !coresWanted {
		return "", errors.New("off in this test")
	}
	// Raised again, the signal says what ended djinn up to whatever waits on it; a core follows only where the limit
	// below lets one be written.
	defer debug.SetTraceback("crash")
	b, err := os.ReadFile(corePattern)
	if err != nil {
		return "", err
	}
	pattern := strings.TrimSpace(string(b))
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &limit); err != nil {
		return "", err
	}
	if !strings.HasPrefix(pattern, "|") && !strings.HasPrefix(pattern, "/") {
		why := fmt.Sprintf("the core pattern %q writes in the folder of the process that crashes, a worker's "+
			"worktree: install apport or systemd-coredump, or set an absolute core_pattern", pattern)
		if limit.Cur > 0 {
			limit.Cur = 0
			if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &limit); err != nil {
				return "", fmt.Errorf("%s; the core limit stays: %w", why, err)
			}
			why += "; core limit set to 0"
		}
		return "", errors.New(why)
	}
	if limit.Max == 0 {
		return "", errors.New("the hard core limit is 0")
	}
	if limit.Cur < coreLimit {
		limit.Cur = min(limit.Max, coreLimit)
		if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &limit); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("core limit %d MB, core pattern %s", limit.Cur>>20, pattern), nil
}

// ownUnit is the systemd unit djinn up runs in, from its cgroup: app-gnome-djinn-734154.scope when the desktop menu
// started it.
func ownUnit() string {
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(b)) {
		if path, ok := strings.CutPrefix(strings.TrimSpace(line), "0::"); ok {
			unit := filepath.Base(path)
			if strings.HasSuffix(unit, ".scope") || strings.HasSuffix(unit, ".service") {
				return unit
			}
		}
	}
	return ""
}

// journalTail is the last lines the journal kept of the standard error of the djinn up run: under its unit when the
// unit is its own (the desktop menu's, which its web process shares: on 09/12 the abort was the web process's), else
// under its process. Each line starts with its time.
func journalTail(run lastRun) (source string, lines []string) {
	match := "_PID=" + strconv.Itoa(run.Pid)
	if strings.Contains(run.Unit, "djinn") {
		match = "_SYSTEMD_USER_UNIT=" + run.Unit
	}
	source = "journalctl " + match
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "journalctl", "--no-pager", "--quiet", "--output=short-iso-precise",
		"--lines="+strconv.Itoa(stderrRead), "--since=@"+strconv.FormatInt(run.Start.Unix(), 10), match)
	out, err := cmd.Output()
	if err != nil {
		return source + ": " + err.Error(), nil
	}
	return source, lastLines(strings.NewReader(string(out)), stderrRead)
}

// findCore is the core the run left, its own or its web process's, where the core pattern sends it: apport's folders,
// or the folder an absolute pattern names; the latest of them all that a process of the run wrote (ofRun). With
// systemd-coredump, it says how to get it. Else it says why none, and later says whether one may still come: the
// system may write it after this start looks.
func findCore(run lastRun) (core, why string, later bool) {
	b, err := os.ReadFile(corePattern)
	if err != nil {
		return "", err.Error(), false
	}
	pattern := strings.TrimSpace(string(b))
	var found []candidate
	switch {
	case strings.Contains(pattern, "apport"):
		found = coresIn(run, apportCores, func(name string) bool { return strings.HasPrefix(name, "core.") })
		found = append(found, coresIn(run, apportReports, func(name string) bool {
			return strings.Contains(name, "WebKit") && strings.HasSuffix(name, ".crash")
		})...)
	case strings.Contains(pattern, "systemd-coredump"):
		return "", fmt.Sprintf("systemd-coredump keeps it: coredumpctl list --since=@%d", run.Start.Unix()), false
	case strings.HasPrefix(pattern, "/"):
		found = coresIn(run, filepath.Dir(pattern), func(string) bool { return true })
	default:
		return "", fmt.Sprintf("the core pattern %q writes in the folder of the process: djinn up asked for none",
			pattern), false
	}
	// Both of apport's folders at once: the latest crash is the one that ended the run.
	slices.SortFunc(found, func(a, b candidate) int { return b.at.Compare(a.at) })
	for _, c := range found {
		if ofRun(c.path, run.Pid) {
			return c.path, "", false
		}
	}
	return "", fmt.Sprintf("none of its processes in the folders of the core pattern %q since %s", pattern,
		run.Start.Format(time.RFC3339)), true
}

// candidate is a file that may be a core of the run, and when it was written.
type candidate struct {
	path string
	at   time.Time
}

// coresIn lists the files of dir that keep says may be a core of the run, written since it started and readable.
func coresIn(run lastRun, dir string, keep func(string) bool) []candidate {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var cores []candidate
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || !keep(e.Name()) || info.ModTime().Before(run.Start) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if f, err := os.Open(path); err == nil {
			f.Close()
			cores = append(cores, candidate{path, info.ModTime()})
		}
	}
	return cores
}

// ofRun tells whether the core or apport report at path is of the djinn up of pid or of a process it started (its
// web process): another program's, or another data folder's djinn, is not. An apport report says it in ProcStatus,
// a core in its NT_PRPSINFO note.
func ofRun(path string, pid int) bool {
	if strings.HasSuffix(path, ".crash") {
		return reportOf(path, pid)
	}
	p, pp, ok := coreProcess(path)
	return ok && (p == pid || pp == pid)
}

// reportOf tells whether the apport report at path is of process pid or of a child of it. Apport writes the text
// fields before the core, which the read does not reach.
func reportOf(path string, pid int) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 64<<10), 1<<20)
	inStatus := false
	for s.Scan() {
		line := s.Text()
		if !strings.HasPrefix(line, " ") {
			if strings.HasPrefix(line, "CoreDump:") {
				return false
			}
			inStatus = strings.HasPrefix(line, "ProcStatus:")
			continue
		}
		if !inStatus {
			continue
		}
		key, value, _ := strings.Cut(strings.TrimSpace(line), ":")
		if key == "Pid" || key == "PPid" {
			if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && n == pid {
				return true
			}
		}
	}
	return false
}

// coreProcess reads the process and its parent from the NT_PRPSINFO note of the 64-bit ELF core at path (struct
// elf_prpsinfo: pr_pid at 24, pr_ppid at 28 on amd64 and arm64).
func coreProcess(path string) (pid, ppid int, ok bool) {
	f, err := elf.Open(path)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	if f.Type != elf.ET_CORE || f.Class != elf.ELFCLASS64 {
		return 0, 0, false
	}
	for _, p := range f.Progs {
		if p.Type != elf.PT_NOTE || p.Filesz > 16<<20 {
			continue
		}
		notes := make([]byte, p.Filesz)
		if _, err := p.ReadAt(notes, 0); err != nil {
			continue
		}
		for len(notes) >= 12 {
			namesz, descsz := f.ByteOrder.Uint32(notes), f.ByteOrder.Uint32(notes[4:])
			typ := f.ByteOrder.Uint32(notes[8:])
			descAt := 12 + align4(namesz)
			next := descAt + align4(descsz)
			if next > uint64(len(notes)) {
				break
			}
			if typ == ntPrpsinfo && descsz >= 32 {
				desc := notes[descAt:]
				return int(int32(f.ByteOrder.Uint32(desc[24:]))), int(int32(f.ByteOrder.Uint32(desc[28:]))), true
			}
			notes = notes[next:]
		}
	}
	return 0, 0, false
}

// ntPrpsinfo is the type of the note of a core that names its process.
const ntPrpsinfo = 3

func align4(n uint32) uint64 { return (uint64(n) + 3) &^ 3 }

// fileID is the inode of the file info says of, to know a file again after a rename.
func fileID(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}
