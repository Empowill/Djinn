package harness

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	uiv1 "github.com/empowill/djinn/gen/go/ui/v1"
	"github.com/empowill/djinn/internal/testx"
)

// TestClaudeSignedOutStream: the streams recorded of a session that fails to sign in (W1370) mark its failure signed
// out, its text kept; a usage limit's does not.
func TestClaudeSignedOutStream(t *testing.T) {
	t.Parallel()
	for file, want := range map[string]string{
		"auth-failed.jsonl":        "Failed to authenticate: OAuth session expired and could not be refreshed",
		"auth-no-credential.jsonl": "Not logged in · Please run /login",
		"session-limit.jsonl":      "",
	} {
		var p claudeParser
		var failure string
		signedOut := false
		for _, line := range fixtureLines(t, filepath.Join("testdata", "claude", file)) {
			events, end := p.stdout(line)
			for _, ev := range events {
				signedOut = signedOut || ev.SignedOut
			}
			if end != nil && end.failure != "" {
				failure = end.failure
			}
		}
		if signedOut != (want != "") || want != "" && failure != want {
			t.Errorf("%s: signed out %v, failure %q; want %q", file, signedOut, failure, want)
		}
	}
	for text, want := range map[string]bool{
		"Invalid API key · Fix external API key":                       true, // Recorded with a key refused, 401.
		"You've hit your session limit · resets 7:20am (Europe/Paris)": false,
		"exit code 1; its error output: gh: not logged in":             false, // Another program's sign-in.
	} {
		if authIn(text) != want {
			t.Errorf("authIn(%q) = %v, want %v", text, !want, want)
		}
	}
}

// authProbe is a Claude whose first session replays a recorded stream, the others "text ok" as the fake does; and
// whose sign-ins are signed out or in as signed says, each check counted.
type authProbe struct {
	signInProbe
	first Provider
	mu    sync.Mutex
	out   map[string]bool // the folders signed out
	asked int
}

func (p *authProbe) Start(ctx context.Context, spec Spec) (Worker, error) {
	p.signInProbe.mu.Lock()
	n := len(p.specs)
	p.signInProbe.mu.Unlock()
	if n == 0 {
		p.signInProbe.mu.Lock()
		p.specs = append(p.specs, spec)
		p.signInProbe.mu.Unlock()
		return p.first.Start(ctx, spec)
	}
	return p.signInProbe.Start(ctx, spec)
}

func (p *authProbe) check(_ context.Context, _ planv1.Provider, a *planv1.Account) (bool, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked++
	return !p.out[a.GetConfigDirectory()], true
}

func (p *authProbe) set(dir string, out bool) {
	p.mu.Lock()
	p.out[dir] = out
	p.mu.Unlock()
}

func (p *authProbe) checks() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked
}

// TestSignedOutMoves replays the recorded failure to sign in (W1370): the agent confirms the sign-in signed out, Djinn
// sets it aside, and the task resumes at once on the next sign-in, spending no resume; the next task starts there
// too, and the usage says the account is signed out, with the command that signs it in again. Unconfirmed, the same
// failure is an ordinary one: nothing is set aside.
func TestSignedOutMoves(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	for _, confirmed := range []bool{true, false} {
		home := t.TempDir()
		work, perso := filepath.Join(t.TempDir(), ".claude-work"), filepath.Join(t.TempDir(), ".claude-perso")
		signIns(t, home, &uiv1.Settings{
			Accounts: []*planv1.Account{
				{Name: "work", Provider: planv1.Provider_PROVIDER_CLAUDE, ConfigDirectory: work},
				{Name: "perso", Provider: planv1.Provider_PROVIDER_CLAUDE, ConfigDirectory: perso},
			},
			PausedSignIns: []planv1.Provider{planv1.Provider_PROVIDER_CLAUDE},
		})
		probe := &authProbe{first: playClaudeFixture(t, "testdata/claude/auth-failed.jsonl"), out: map[string]bool{work: confirmed}}
		providers := testProviders()
		providers[planv1.Provider_PROVIDER_CLAUDE] = probe
		e := upWith(t, home, providers, WithAuthCheck(probe.check))
		wishID, _ := e.wish(t, nativeFolder(t))

		task := e.spawnClaude(t, wishID)
		if got := configDir(probe.started(t, 0)); got != work {
			t.Fatalf("first worker on %q, want %q", got, work)
		}
		if !confirmed {
			failed := e.until(t, task.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_FAILED))
			if !strings.Contains(failed.GetError(), "Failed to authenticate") || e.h.isSignedOut(planv1.Provider_PROVIDER_CLAUDE, "work") {
				t.Errorf("still signed in: error %q, set aside %v; want an ordinary failure", failed.GetError(),
					e.h.isSignedOut(planv1.Provider_PROVIDER_CLAUDE, "work"))
			}
			continue
		}
		if got := configDir(probe.started(t, 1)); got != perso {
			t.Errorf("moved to %q, want %q", got, perso)
		}
		done := e.until(t, task.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_DONE))
		runs := done.GetRuns()
		if done.GetAccount() != "perso" || done.GetResumes() != 0 || len(runs) != 2 || runs[0].GetAccount() != "work" {
			t.Errorf("account %q, resumes %d, runs %v: want work then perso, none spent", done.GetAccount(), done.GetResumes(), runs)
		}
		texts := strings.Join(eventTexts(e.storedEvents(t, task.GetId())), "\n")
		if want := "the account work is signed out: resumes on the account perso"; !strings.Contains(texts, want) {
			t.Errorf("no event says %q:\n%s", want, texts)
		}
		next := e.spawnClaude(t, wishID)
		if got := configDir(probe.started(t, 2)); got != perso {
			t.Errorf("next task on %q, want %q: work is signed out", got, perso)
		}
		e.until(t, next.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_DONE))
		var usage *planv1.AccountUsage
		for _, u := range e.h.Usage() {
			if u.GetAccount() == "work" {
				usage = u
			}
		}
		if usage.GetSignedOutTime() == nil || !strings.Contains(usage.GetLoginCommand(), "CLAUDE_CONFIG_DIR=") ||
			!strings.HasSuffix(usage.GetLoginCommand(), "claude auth login") {
			t.Errorf("work's usage %v: want signed out, with its login command", usage)
		}
		if n := probe.checks(); n != 1 {
			t.Errorf("%d checks of the sign-in, want 1: the failure's", n)
		}
	}
}

// TestSignedOutRecheck: a task whose only sign-in is signed out waits, without trying again; Djinn checks the sign-in
// again every 5 minutes, and once it is signed in, puts it back in the rotation and the task resumes there.
func TestSignedOutRecheck(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	home := t.TempDir()
	work := filepath.Join(t.TempDir(), ".claude-work")
	signIns(t, home, &uiv1.Settings{
		Accounts:      []*planv1.Account{{Name: "work", Provider: planv1.Provider_PROVIDER_CLAUDE, ConfigDirectory: work}},
		PausedSignIns: []planv1.Provider{planv1.Provider_PROVIDER_CLAUDE},
	})
	probe := &authProbe{first: playClaudeFixture(t, "testdata/claude/auth-no-credential.jsonl"), out: map[string]bool{work: true}}
	providers := testProviders()
	providers[planv1.Provider_PROVIDER_CLAUDE] = probe
	start := time.Date(2026, 12, 4, 14, 2, 0, 0, time.UTC)
	clock := &fakeClock{at: start}
	changed := make(chan struct{}, 10)
	e := upWith(t, home, providers, WithClock(clock.now), WithAuthCheck(probe.check))
	e.h.WatchSignIns(func() { changed <- struct{}{} })
	wishID, _ := e.wish(t, nativeFolder(t))

	task := e.spawnClaude(t, wishID)
	want := "waits for a claude sign-in: its own is paused; work" + whySignedOut
	e.until(t, task.GetId(), func(t *planv1.Task) bool {
		return t.GetStatus() == planv1.TaskStatus_TASK_STATUS_RESUMING && t.GetWaitReason() == want
	})
	select {
	case <-changed:
	case <-time.After(10 * time.Second):
		t.Fatal("the window was not told that work is signed out")
	}

	clock.set(start.Add(4 * time.Minute))
	e.h.recheckSignIns(t.Context())
	if n := probe.checks(); n != 1 {
		t.Errorf("%d checks 4 minutes after, want 1: the failure's alone", n)
	}
	clock.set(start.Add(5 * time.Minute))
	e.h.recheckSignIns(t.Context())
	if n := probe.checks(); n != 2 || !e.h.isSignedOut(planv1.Provider_PROVIDER_CLAUDE, "work") {
		t.Errorf("%d checks 5 minutes after, want 2, work still set aside", n)
	}
	for _, u := range e.h.Usage() {
		if u.GetAccount() == "work" && (u.GetCheckedTime() == nil || !u.GetCheckedTime().AsTime().Equal(start.Add(5*time.Minute))) {
			t.Errorf("work checked at %v, want 5 minutes after", u.GetCheckedTime())
		}
	}
	if len(probe.specs) != 1 {
		t.Errorf("%d sessions, want 1: no try again on a sign-in signed out", len(probe.specs))
	}

	probe.set(work, false)
	clock.set(start.Add(10 * time.Minute))
	e.h.recheckSignIns(t.Context())
	if e.h.isSignedOut(planv1.Provider_PROVIDER_CLAUDE, "work") {
		t.Error("work signed in again, still set aside")
	}
	if got := configDir(probe.started(t, 1)); got != work {
		t.Errorf("resumed on %q, want %q", got, work)
	}
	done := e.until(t, task.GetId(), isStatus(planv1.TaskStatus_TASK_STATUS_DONE))
	if done.GetResumes() != 0 {
		t.Errorf("%d resumes spent, want none", done.GetResumes())
	}
}
