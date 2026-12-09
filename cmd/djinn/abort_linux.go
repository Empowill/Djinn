package main

import (
	"context"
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
// It leaves the limit when the core pattern names a folder relative to the process: each worker's crash would leave a
// core in its worktree. It returns what it did, for the log.
func armCores() (string, error) {
	if !coresWanted {
		return "", errors.New("off in this test")
	}
	// Raised again, the signal says what ended djinn up to whatever waits on it, with or without a core.
	debug.SetTraceback("crash")
	b, err := os.ReadFile(corePattern)
	if err != nil {
		return "", err
	}
	pattern := strings.TrimSpace(string(b))
	if !strings.HasPrefix(pattern, "|") && !strings.HasPrefix(pattern, "/") {
		return "", fmt.Errorf("the core pattern %q writes in the folder of the process that crashes, a worker's "+
			"worktree: install apport or systemd-coredump, or set an absolute core_pattern", pattern)
	}
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &limit); err != nil {
		return "", err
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
// or the folder an absolute pattern names. With systemd-coredump, it says how to get it. Else it says why none.
func findCore(run lastRun) (core, why string) {
	b, err := os.ReadFile(corePattern)
	if err != nil {
		return "", err.Error()
	}
	pattern := strings.TrimSpace(string(b))
	var found []string
	switch {
	case strings.Contains(pattern, "apport"):
		found = coresIn(run, apportCores, func(name string) bool {
			return strings.HasPrefix(name, "core.") && (strings.Contains(name, "."+strconv.Itoa(run.Pid)+".") ||
				strings.Contains(name, "WebKit"))
		})
		found = append(found, coresIn(run, apportReports, func(name string) bool {
			return strings.Contains(name, "WebKit") && strings.HasSuffix(name, ".crash")
		})...)
	case strings.Contains(pattern, "systemd-coredump"):
		return "", fmt.Sprintf("systemd-coredump keeps it: coredumpctl list --since=@%d", run.Start.Unix())
	case strings.HasPrefix(pattern, "/"):
		dir := filepath.Dir(pattern)
		found = coresIn(run, dir, func(string) bool { return true })
	default:
		return "", fmt.Sprintf("the core pattern %q writes in the folder of the process: djinn up asked for none", pattern)
	}
	if len(found) == 0 {
		return "", fmt.Sprintf("none in the folders of the core pattern %q since %s", pattern, run.Start.Format(time.RFC3339))
	}
	return found[len(found)-1], ""
}

// coresIn lists the files of dir that keep says may be a core of the run, written since it started and readable,
// oldest first.
func coresIn(run lastRun, dir string, keep func(string) bool) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type core struct {
		path string
		at   time.Time
	}
	var cores []core
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || !keep(e.Name()) || info.ModTime().Before(run.Start) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if f, err := os.Open(path); err == nil {
			f.Close()
			cores = append(cores, core{path, info.ModTime()})
		}
	}
	slices.SortFunc(cores, func(a, b core) int { return a.at.Compare(b.at) })
	out := make([]string, len(cores))
	for i, c := range cores {
		out[i] = c.path
	}
	return out
}
