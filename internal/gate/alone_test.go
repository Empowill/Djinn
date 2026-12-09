package gate

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestAloneLimitW606 reproduces W606 (2/12, L127): its 2-hour bench, campaign.sh, measured heavy and named by no
// pattern, held stack@dolmen alone and the heavy turn for its whole life, never giving them back; Dew's recette,
// W1226, waited for the stack, and Will's fix, W611, for the heavy turn. Past AloneLimit the hold is made shared and
// light (piste D, Q773 A): both pass, as does a run-back that holds the stack alone, while the bench runs on, its gate
// still held.
func TestAloneLimitW606(t *testing.T) {
	t.Parallel()
	const bench, check = "bash campaign.sh", "go tool task check"
	f := &tasks{rank: map[string]int{"W606": 0, "W1226": 0, "W611": 0, "W1228": 0}}
	g := New(calm(), peaks{bench: 3 << 30, check: 3 << 30}, f)
	g.tick = 10 * time.Millisecond
	g.within = func(int, int) bool { return false }
	const limit = 400 * time.Millisecond
	g.AloneLimit(limit)
	dolmenStack(g)

	began := time.Now()
	c, _ := run(t, g, "stack", "W606", bench)
	giveBench := await(t, c, "W606's bench")
	recette, recetteWaits := ask(t, g, Request{Name: "stack", TaskID: "W1226", What: "task recette", PID: os.Getpid()})
	if why := times(await(t, recetteWaits, "W1226 waits")); !strings.Contains(why, "held by W606: "+bench) {
		t.Errorf("W1226 waits because %q", why)
	}
	fix, fixWaits := admit(t, g, "W611", check, os.Getpid())
	if why := times(await(t, fixWaits, "W611 waits")); !strings.Contains(why, "heavy commands go one at a time: W606: "+bench) {
		t.Errorf("W611 waits because %q", why)
	}

	giveRecette := await(t, recette, "W1226's recette past the limit")
	giveFix := await(t, fix, "W611's fix past the limit")
	if waited := time.Since(began); waited < limit {
		t.Errorf("granted after %s, before the limit of %s", waited, limit)
	}
	if held := g.Held("W606"); !slices.Equal(held, []string{"stack@dolmen"}) {
		t.Errorf("W606 holds %v: the bench runs on, its gate shared", held)
	}
	giveRecette()
	// One that holds the stack alone does not wait for a hold shared past the limit, as it would for djinn gate share.
	runBack := await(t, func() <-chan func() { c, _ := run(t, g, "stack", "W1228", "task run-back"); return c }(),
		"W1228's run-back beside the demoted bench")
	for _, give := range []func(){runBack, giveFix, giveBench} {
		give()
	}

	var noted string
	for _, n := range f.noted() {
		if strings.HasPrefix(n, "W606 gate stack@dolmen: held alone as a heavy command for ") {
			noted = n
		}
	}
	if noted == "" || !strings.Contains(noted, "past the limit of 400ms: now shared, the next in line passes") {
		t.Errorf("W606's events: %q", f.noted())
	}
	if told := f.told(); len(told) != 1 || !strings.HasPrefix(told[0], "W606 Djinn: W606: "+bench+" held alone as a heavy command gate stack@dolmen for ") {
		t.Errorf("the lead was told %q", told)
	}
}
