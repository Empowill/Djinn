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
		t.Run(file, func(t *testing.T) {
			t.Parallel()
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
				t.Errorf("signed out %v, failure %q; want %q", signedOut, failure, want)
			}
		})
	}
	for text, want := range map[string]bool{
		"Invalid API key · Fix external API key":                       true, // Recorded with a key refused, 401.
		"You've hit your session limit · resets 7:20am (Europe/Paris)": false,
		"exit code 1; its error output: gh: not logged in":             false, // Another program's sign-in.
	} {
		t.Run(text, func(t *testing.T) {
			t.Parallel()
			if authIn(text) != want {
				t.Errorf("authIn(%q) = %v, want %v", text, !want, want)
			}
		})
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
	for name, confirmed := range map[string]bool{"confirmed": true, "unconfirmed": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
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
				return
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
		})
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

// TestRecheckSignIns: the check again of the sign-ins signed out (PR #56). One runs at a time: callers asking at
// once while one runs wait for it, then share one check, never one agent's status command each, never two at once;
// the probe skips its turn while one runs. Stopped midway, it still tells what it put back already.
func TestRecheckSignIns(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 4, 19, 0, 0, 0, time.UTC)
	claude := accountKey{planv1.Provider_PROVIDER_CLAUDE, ""}
	t.Run("one at a time", func(t *testing.T) {
		t.Parallel()
		const callers = 20
		var (
			mu               sync.Mutex
			checks, now, top int
		)
		entered, release := make(chan struct{}, callers+2), make(chan struct{})
		h := &Harness{
			clock:     func() time.Time { return start },
			signedOut: map[accountKey]signedOut{claude: {since: start}},
			authCheck: func(context.Context, planv1.Provider, *planv1.Account) (bool, bool) {
				mu.Lock()
				checks, now = checks+1, now+1
				top = max(top, now)
				mu.Unlock()
				entered <- struct{}{}
				<-release
				mu.Lock()
				now--
				mu.Unlock()
				return false, true
			},
		}
		count := func() int {
			mu.Lock()
			defer mu.Unlock()
			return checks
		}

		var done sync.WaitGroup
		done.Go(func() { h.RecheckSignIns(t.Context()) })
		<-entered
		h.recheckSignIns(t.Context()) // The probe's turn: skipped, not waiting.
		if n := count(); n != 1 {
			t.Errorf("%d checks after the probe's turn, want 1: the one running", n)
		}
		var arrived sync.WaitGroup
		for range callers {
			arrived.Add(1)
			done.Go(func() {
				arrived.Done()
				h.RecheckSignIns(t.Context())
			})
		}
		arrived.Wait()
		close(release)
		done.Wait()
		if n := count(); n >= callers || top != 1 {
			t.Errorf("%d checks for %d callers asking at once, %d at most at once: want one shared, one at a time",
				n, callers+1, top)
		}
		if !h.isSignedOut(planv1.Provider_PROVIDER_CLAUDE, "") {
			t.Error("the sign-in signed out still was put back")
		}

		before := count()
		h.RecheckSignIns(t.Context())
		if n := count(); n != before+1 {
			t.Errorf("%d checks for a later ask, want %d: a fresh one", n, before+1)
		}
	})
	t.Run("stopped midway", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		codex := accountKey{planv1.Provider_PROVIDER_CODEX, ""}
		checks, changed := 0, 0
		h := &Harness{
			clock:     func() time.Time { return start },
			kick:      make(chan struct{}, 1),
			signedOut: map[accountKey]signedOut{claude: {since: start}, codex: {since: start}},
			authCheck: func(context.Context, planv1.Provider, *planv1.Account) (bool, bool) {
				checks++
				cancel() // Djinn stops while the first sign-in checked signs in again.
				return true, true
			},
			signInsChanged: func() { changed++ },
		}
		h.RecheckSignIns(ctx)
		if checks != 1 {
			t.Fatalf("%d checks, want 1: stopped after the first", checks)
		}
		if h.isSignedOut(planv1.Provider_PROVIDER_CLAUDE, "") == h.isSignedOut(planv1.Provider_PROVIDER_CODEX, "") {
			t.Error("want one sign-in put back, the other still set aside")
		}
		if changed != 1 {
			t.Errorf("the window told %d times, want once: a sign-in came back", changed)
		}
		select {
		case <-h.kick:
		default:
			t.Error("the scheduler not woken: the workers waiting for the sign-in put back stay asleep")
		}
	})
}

// TestProbeSignsOut: the usage probe finds a sign-in signed out before any worker fails there (PR #56): its agent
// confirms it, and Djinn sets it aside (signOut tells the window). While set aside, the probe asks it no more, its
// check again does; once signed in again, the probe reads it again. A paused sign-in found signed out is not set
// aside: it starts no worker anyway, and its line would ask a sign-in the developer does not use.
func TestProbeSignsOut(t *testing.T) {
	testx.Portable(t)
	t.Parallel()
	home := t.TempDir()
	dir := t.TempDir()
	work, idle, perso := filepath.Join(dir, ".claude-work"), filepath.Join(dir, ".claude-idle"), filepath.Join(dir, ".claude-perso")
	signIns(t, home, &uiv1.Settings{
		Accounts: []*planv1.Account{
			{Name: "work", Provider: planv1.Provider_PROVIDER_CLAUDE, ConfigDirectory: work},
			{Name: "idle", Provider: planv1.Provider_PROVIDER_CLAUDE, ConfigDirectory: idle, Paused: true},
			{Name: "perso", Provider: planv1.Provider_PROVIDER_CLAUDE, ConfigDirectory: perso},
		},
		PausedSignIns: []planv1.Provider{planv1.Provider_PROVIDER_CLAUDE},
	})
	start := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	week := Quota{SevenDay: &UsageWindow{Used: .3, ResetsAt: start.Add(3 * 24 * time.Hour)}}
	probe := &usageProbe{signInProbe: &signInProbe{}, asked: map[string]int{},
		quotas: map[string]Quota{"": week, perso: week},
		errs:   map[string]error{work: errProbeSignedOut, idle: errProbeSignedOut}}
	auth := &authProbe{out: map[string]bool{work: true, idle: true}}
	providers := testProviders()
	providers[planv1.Provider_PROVIDER_CLAUDE] = probe
	clock := &fakeClock{at: start}
	e := upWith(t, home, providers, WithClock(clock.now), WithAuthCheck(auth.check))
	asked := func(dir string) int {
		probe.mu.Lock()
		defer probe.mu.Unlock()
		return probe.asked[dir]
	}
	usageOf := func(name string) *planv1.AccountUsage {
		for _, u := range e.h.Usage() {
			if u.GetAccount() == name {
				return u
			}
		}
		return nil
	}

	// The probe at Djinn's start: its own sign-in, work, idle, then perso, in the order.
	deadline := time.Now().Add(10 * time.Second)
	for usageOf("perso").GetReadTime() == nil {
		if time.Now().After(deadline) {
			t.Fatalf("perso never read: %v", e.h.Usage())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !e.h.isSignedOut(planv1.Provider_PROVIDER_CLAUDE, "work") {
		t.Fatal("work found signed out by the probe, not set aside")
	}
	if e.h.isSignedOut(planv1.Provider_PROVIDER_CLAUDE, "idle") {
		t.Error("idle is paused: set aside all the same, with a line in the window")
	}
	if u := usageOf("work"); u.GetSignedOutTime() == nil || u.GetLoginCommand() == "" {
		t.Errorf("work's usage %v: want signed out, with its login command", u)
	}
	if n := auth.checks(); n != 1 {
		t.Errorf("%d checks of the sign-ins, want 1: work's, to confirm what the probe said", n)
	}

	clock.set(start.Add(quotaEvery))
	e.h.probeQuotas(t.Context())
	if asked(work) != 1 || asked(perso) != 2 {
		t.Errorf("work asked %d times, perso %d, 5 minutes after: want 1 and 2, work set aside", asked(work), asked(perso))
	}

	auth.set(work, false)
	probe.mu.Lock()
	delete(probe.errs, work)
	probe.quotas[work] = week
	probe.mu.Unlock()
	e.h.RecheckSignIns(t.Context())
	if e.h.isSignedOut(planv1.Provider_PROVIDER_CLAUDE, "work") {
		t.Fatal("work signed in again, still set aside")
	}
	clock.set(start.Add(2 * quotaEvery))
	e.h.probeQuotas(t.Context())
	if asked(work) != 2 || usageOf("work").GetReadTime() == nil {
		t.Errorf("work asked %d times once back, read %v: want 2, read", asked(work), usageOf("work").GetReadTime())
	}
}
