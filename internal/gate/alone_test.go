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

// TestAloneLimitShared: a hold alone that djinn gate share makes shared, beside the limit on its time alone (PR #74,
// Greptile).
func TestAloneLimitShared(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{"shared as soon as granted", aloneSharedAtOnce},
		{"undeclared, shared then heavy past the limit", aloneSharedThenDemoted},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.run(t)
		})
	}
}

// aloneSharedAtOnce: a script calls djinn gate share as soon as its hold is granted, while keep arms the limit on its
// time alone; under -race, keep read the hold's mode without the lock Share writes it under.
func aloneSharedAtOnce(t *testing.T) {
	const script = 4242 // The script, which djinn gate run (this test's process) runs.
	for range 20 {
		g := New(calm(), peaks{}, &tasks{rank: map[string]int{"W1": 0}})
		g.tick = 10 * time.Millisecond
		g.within = func(pid, ancestor int) bool { return pid == script && ancestor == os.Getpid() }
		g.AloneLimit(time.Hour)
		hold, err := g.Take(t.Context(), Request{Name: "codegen", TaskID: "W1", PID: os.Getpid()}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := g.Share(t.Context(), "W1", "codegen", script, false); err != nil {
			t.Fatalf("Share = %v", err)
		}
		hold.Give()
	}
}

// aloneSharedThenDemoted: a heavy script holds codegen, a gate no project declares, alone, then shares it by djinn
// gate share; one that would hold the gate alone waits for that hold, as PR #57 wants, but past the limit the hold is
// made light and that one passes, as it does beside any hold demoted.
func aloneSharedThenDemoted(t *testing.T) {
	const script, gen = 4242, "bash gen.sh"
	g := New(calm(), peaks{gen: 3 << 30}, &tasks{rank: map[string]int{"W1": 0, "W2": 0}})
	g.tick = 10 * time.Millisecond
	g.within = func(pid, ancestor int) bool { return pid == script && ancestor == os.Getpid() }
	const limit = 300 * time.Millisecond
	g.AloneLimit(limit)

	first := await(t, func() <-chan func() {
		c, _ := ask(t, g, Request{Name: "codegen", TaskID: "W1", What: gen, PID: os.Getpid()})
		return c
	}(), "W1's heavy hold alone")
	if full, _, _, err := g.Share(t.Context(), "W1", "codegen", script, false); err != nil || full != "codegen" {
		t.Fatalf("Share = %q, %v", full, err)
	}
	began := time.Now()
	alone, aloneWaits := run(t, g, "codegen", "W2", "")
	if why := times(await(t, aloneWaits, "W2 waits")); !strings.Contains(why, "W1: "+gen) {
		t.Errorf("W2 waits because %q", why)
	}
	giveAlone := await(t, alone, "W2's hold alone once W1's is past the limit")
	if waited := time.Since(began); waited >= 5*limit {
		t.Errorf("W2 passed after %s", waited)
	}
	if held := g.Held("W1"); !slices.Equal(held, []string{"codegen"}) {
		t.Errorf("W1 holds %v: its script runs on, the gate shared", held)
	}
	giveAlone()
	first()
}
