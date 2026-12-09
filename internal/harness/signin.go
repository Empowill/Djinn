package harness

// The sign-ins whose authentication fails (T129, W1370, decision Q794 B). Djinn learns it by calling the sign-in, two
// ways. A session that fails to sign in says so on its stream: claude writes a synthetic assistant message with error
// authentication_failed, then a result is_error (testdata/claude/auth-failed.jsonl, auth-no-credential.jsonl, recorded
// on claude 2.1.336). The usage probe, every 5 minutes with two sign-ins or more, finds it before any worker fails
// there: get_usage tells no window, and claude auth status says signed out (errProbeSignedOut, PR #56); a paused
// sign-in is left alone. The words alone never set a sign-in aside: Djinn first asks the agent whether the sign-in is signed in (claude auth status in its folder, as
// the Agents panel does), and only a clear "signed out" counts. A passing failure on a sign-in still signed in is an
// ordinary failure. Seen on a real token refused: claude empties the folder's token as it fails to refresh it, so its
// status says signed out right after.
//
// A sign-in signed out is held as a limit with no end: no worker nor the lead starts there (AccountOption.SignedOut),
// not even in overflow. The worker it stopped resumes at once on another sign-in free of its agent, spending no
// resume; with none, it waits, saying so, without trying again. The lead's batch goes on at once on the next sign-in
// in the order, unless it is pinned: then its events wait. The window shows a line per sign-in signed out in its
// attention bar, and its state in the Agents panel, with the command that signs it in again (V2). Djinn checks each
// such sign-in again every signInRecheck, without a model turn, and puts it back in the rotation once it is signed in
// (R2): the workers waiting for it start, and the lead's events with them; the probe skips it while it is set aside.
//
// Where it lives (PR #56): an observation of Djinn's, not the developer's configuration. planv1.Account is what the
// developer set, kept in settings.json, and the agent's own sign-in has none; AccountUsage is what Djinn last saw of a
// sign-in, its own included, beside its limits, never written down. So the state is AccountUsage.signed_out_time,
// held in memory: a sign-in signed in again outside Djinn comes back at its next check, and a restart forgets it all,
// the probe or the first session that fails there finding it again. Nothing stored can keep Djinn stuck on a sign-in
// it believes signed out. LeadService.Get carries those AccountUsage alone (signed_out), for the attention bar that
// every page shows.

import (
	"context"
	"regexp"
	"runtime"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	uiv1 "github.com/empowill/djinn/gen/go/ui/v1"
	"github.com/empowill/djinn/internal/logx"
	"github.com/empowill/djinn/internal/plan"
	"github.com/empowill/djinn/internal/ui"
)

// signInRecheck is how often Djinn checks again whether a sign-in set aside as signed out signed in again: the pace
// of the usage probe (quotaEvery).
const signInRecheck = 5 * time.Minute

// authFailedRe finds a failure to sign in in what a session said, as recorded (W1370): claude's error
// authentication_failed, "Not logged in · Please run /login" (no token), "Failed to authenticate: OAuth session expired
// and could not be refreshed" (a token refused), "Invalid API key · Fix external API key" (an API key refused).
var authFailedRe = regexp.MustCompile(`(?i)authentication_failed|please run /login|failed to authenticate|` +
	`invalid api key|oauth (token|session) (has )?expired`)

// authIn tells whether a failure's text says that its session failed to sign in.
func authIn(text string) bool { return authFailedRe.MatchString(text) }

// whySignedOut is in what a task waits for whose sign-in Djinn set aside as signed out.
const whySignedOut = " is signed out"

// AuthCheck tells whether provider's sign-in in account's folder (nil: the agent's own) is signed in; known is false
// when the agent cannot tell (no status command, missing, no answer).
type AuthCheck func(ctx context.Context, provider planv1.Provider, account *planv1.Account) (signedIn, known bool)

// WithAuthCheck sets how Djinn asks whether a sign-in is signed in; the agent's status command by default.
func WithAuthCheck(c AuthCheck) Option { return func(h *Harness) { h.authCheck = c } }

// agentAuthCheck asks the agent's status command in the sign-in's folder (claude auth status: 0 signed in, 1 not).
func agentAuthCheck(ctx context.Context, provider planv1.Provider, account *planv1.Account) (bool, bool) {
	switch ui.SignedIn(ctx, provider, plan.AccountEnv(account)) {
	case uiv1.ProviderState_PROVIDER_STATE_READY:
		return true, true
	case uiv1.ProviderState_PROVIDER_STATE_SIGNED_OUT:
		return false, true
	}
	return false, false
}

// signedOut is a sign-in set aside: since when, and when Djinn last checked it again.
type signedOut struct {
	since, checked time.Time
}

// WatchSignIns sets what tells the window that a sign-in was set aside as signed out, or came back.
func (h *Harness) WatchSignIns(changed func()) {
	h.accountMu.Lock()
	h.signInsChanged = changed
	h.accountMu.Unlock()
}

// signInsChange tells the window that the sign-ins set aside changed.
func (h *Harness) signInsChange() {
	h.accountMu.Lock()
	f := h.signInsChanged
	h.accountMu.Unlock()
	if f != nil {
		f()
	}
}

// accountNamed is provider's account name in the settings; nil for the agent's own sign-in, or one not found.
func (h *Harness) accountNamed(provider planv1.Provider, name string) *planv1.Account {
	if name == "" || h.home == "" {
		return nil
	}
	a := plan.FindAccount(plan.ReadAccounts(h.home), name)
	if a.GetProvider() != provider {
		return nil
	}
	return a
}

// checkSignIn asks whether provider's sign-in name is signed in.
func (h *Harness) checkSignIn(ctx context.Context, provider planv1.Provider, name string) (signedIn, known bool) {
	check := h.authCheck
	if check == nil {
		check = agentAuthCheck
	}
	if name != "" && h.accountNamed(provider, name) == nil {
		return false, false // An account removed since: nothing to check, nor to hold.
	}
	return check(ctx, provider, h.accountNamed(provider, name))
}

// signOut sets provider's sign-in name aside when its agent confirms it is signed out, after a session there failed
// to sign in; true when it is set aside, now or already.
func (h *Harness) signOut(ctx context.Context, provider planv1.Provider, name string) bool {
	if !withAccounts(provider) {
		return false
	}
	k := accountKey{agentOf(&planv1.Task{Provider: provider}), name}
	h.accountMu.Lock()
	_, held := h.signedOut[k]
	h.accountMu.Unlock()
	if held {
		return true
	}
	in, known := h.checkSignIn(ctx, k.provider, name)
	if !known || in {
		logx.L().Info("a session failed to sign in, its sign-in is not confirmed signed out", "agent", short(k.provider),
			"account", name, "known", known)
		return false
	}
	h.accountMu.Lock()
	if h.signedOut == nil {
		h.signedOut = map[accountKey]signedOut{}
	}
	h.signedOut[k] = signedOut{since: h.now()}
	h.accountMu.Unlock()
	logx.L().Warn("a sign-in is signed out: set aside until it signs in again", "agent", short(k.provider), "account", name)
	h.signInsChange()
	return true
}

// isSignedOut tells whether provider's sign-in name is set aside as signed out.
func (h *Harness) isSignedOut(provider planv1.Provider, name string) bool {
	h.accountMu.Lock()
	defer h.accountMu.Unlock()
	_, ok := h.signedOut[accountKey{agentOf(&planv1.Task{Provider: provider}), name}]
	return ok
}

// recheckSignIns checks again each sign-in set aside as signed out whose last check is signInRecheck old (less half a
// quotaLook, as the probe), and puts back in the rotation those signed in again: the workers waiting for them start,
// and the lead's events with them.
func (h *Harness) recheckSignIns(ctx context.Context) { h.recheck(ctx, false) }

// RecheckSignIns checks again at once each sign-in set aside as signed out, as the developer asks (Check again in the
// window, LeadService.Accounts with recheck).
func (h *Harness) RecheckSignIns(ctx context.Context) { h.recheck(ctx, true) }

// recheck checks again the sign-ins set aside as signed out: those due, or all when forced. One check runs at a time
// (PR #56): the probe skips its turn while one runs; a forced check waits for it, and is answered by any check that
// started after it was asked, so that callers at once start one agent's status command per sign-in, not one each.
func (h *Harness) recheck(ctx context.Context, force bool) {
	asked := h.rechecks.Load()
	if !force {
		if !h.recheckMu.TryLock() {
			return
		}
	} else {
		h.recheckMu.Lock()
	}
	defer h.recheckMu.Unlock()
	if force && h.rechecks.Load() != asked {
		return // A check started after this one was asked, and ended: its answer is fresh.
	}
	h.rechecks.Add(1)
	now := h.now()
	h.accountMu.Lock()
	var due []accountKey
	for k, s := range h.signedOut {
		last := s.since
		if s.checked.After(last) {
			last = s.checked
		}
		if force || now.Sub(last) >= signInRecheck-quotaLook/2 {
			due = append(due, k)
		}
	}
	h.accountMu.Unlock()
	back := false
	for _, k := range due {
		if ctx.Err() != nil {
			break // Stopping: the sign-ins put back already are still told (PR #56).
		}
		in, known := h.checkSignIn(ctx, k.provider, k.name)
		h.accountMu.Lock()
		s, ok := h.signedOut[k]
		switch {
		case !ok:
		case known && in || k.name != "" && h.accountNamed(k.provider, k.name) == nil:
			delete(h.signedOut, k)
			back = true
			logx.L().Info("a sign-in signed out signs in again: back in the rotation", "agent", short(k.provider),
				"account", k.name)
		default:
			s.checked = h.now()
			h.signedOut[k] = s
		}
		h.accountMu.Unlock()
	}
	if len(due) > 0 {
		h.signInsChange() // The time of the last check, at least.
	}
	if back {
		plan.WakeLead(h.store)
		h.wake()
	}
}

// signedOutUsage fills u with o's state signed out, and the command that signs it in again.
func signedOutUsage(u *planv1.AccountUsage, o AccountOption) {
	if o.SignedOut.IsZero() {
		return
	}
	u.SignedOutTime = timestamppb.New(o.SignedOut)
	if !o.Checked.IsZero() {
		u.CheckedTime = timestamppb.New(o.Checked)
	}
	if o.Account != nil {
		u.LoginCommand = plan.AccountLogin(o.Account, runtime.GOOS)
	} else {
		u.LoginCommand = plan.ProviderLogin(u.GetProvider())
	}
}

// workerSignedOut turns the failure of a worker whose session failed to sign in, its sign-in confirmed signed out,
// into a move: the task resumes at once on another sign-in free of its agent, spending no resume; with none, it waits
// for one, saying so, and the scheduler starts it once one is free (accountWaits). Another failure is left as it is.
// The caller is end, which owns the run's task.
func (h *Harness) workerSignedOut(r *run, t *planv1.Task) {
	if !withAccounts(t.GetProvider()) || !r.signedOut && !authIn(t.GetError()) {
		return
	}
	ctx := h.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if !h.signOut(ctx, agentOf(t), t.GetAccount()) {
		return
	}
	who := accountText(t.GetAccount())
	t.Status, t.Error, t.ResumeAfter, t.Hold = planv1.TaskStatus_TASK_STATUS_RESUMING, "", nil, 0
	if to, moves := h.accountMoves(t); moves {
		t.WaitReason = who + whySignedOut + ": " + whyAccountMoved + accountText(to)
	} else {
		t.WaitReason = who + whySignedOut + ": waits for another sign-in of " + short(agentOf(t)) + ", or for it to sign in again"
		t.Hold = planv1.TaskHold_TASK_HOLD_LIMIT
	}
	logx.L().Info("task set aside from a sign-in signed out", "task", t.GetCode(), "why", t.WaitReason)
}
