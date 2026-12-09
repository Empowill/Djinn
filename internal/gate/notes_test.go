package gate

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/empowill/djinn/internal/machine"
	"github.com/empowill/djinn/locales"
)

// TestNotesInFrench (PR #57, Greptile, Q869 B): each note a gate leaves in its task's events, which the window shows,
// is in the developer's language, as the share's (shareNotedFrench). Each case drives W1's gate to the note, on gates
// that speak French, and says the note in a language: the French one is among W1's events, unlike the English one. The
// reasons a note quotes (why it waits, why it was refused, the memory's, the ifrit's) stay as the gates give them.
func TestNotesInFrench(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		drive func(t *testing.T, f *tasks) (gate string, note func(lang string) string)
	}{
		{"asked", func(t *testing.T, f *tasks) (string, func(string) string) {
			grantOf(t, french(New(calm(), peaks{}, f)), Request{Name: "codegen", TaskID: "W1"}, "W1's grant")()
			return "codegen", text("gate.note_asked", nil)
		}},
		{"taken", func(t *testing.T, f *tasks) (string, func(string) string) {
			grantOf(t, french(New(calm(), peaks{}, f)), Request{Name: "codegen", TaskID: "W1"}, "W1's grant")()
			return "codegen", text("gate.note_taken", nil)
		}},
		{"given back", func(t *testing.T, f *tasks) (string, func(string) string) {
			grantOf(t, french(New(calm(), peaks{}, f)), Request{Name: "codegen", TaskID: "W1"}, "W1's grant")()
			return "codegen", text("gate.note_given_back", map[string]string{"held": "0s"})
		}},
		{"given back, its command never found", func(t *testing.T, f *tasks) (string, func(string) string) {
			hold := held(t, french(New(calm(), peaks{}, f)), Request{Name: "codegen", TaskID: "W1"})
			hold.g.mu.Lock()
			hold.w.lost = true // As found says once the command's process is not found in time.
			hold.g.mu.Unlock()
			hold.Give()
			return "codegen", text("gate.note_given_back_lost", nil)
		}},
		{"waiting", func(t *testing.T, f *tasks) (string, func(string) string) {
			g := french(New(calm(), peaks{}, f))
			give := grantOf(t, g, Request{Name: "codegen", TaskID: "W2"}, "W2's grant")
			defer give()
			_, waits := take(t, g, "codegen", "W1")
			why := await(t, waits, "W1's wait")
			return "codegen", text("gate.note_waiting", map[string]string{"why": why})
		}},
		{"refused", func(t *testing.T, f *tasks) (string, func(string) string) {
			g := french(New(calm(), peaks{"turbo": 3 << 30, "proof": 3 << 30}, f))
			g.within = func(int, int) bool { return false }
			dolmenStack(g)
			defer grantOf(t, g, admission("W1", "turbo"), "W1's turbo")()
			behind(t, g)
			_, failed := refusedAsk(t, g, beside("W1"))
			var refused *RefusedError
			if err := await(t, failed, "W1's refusal"); !errors.As(err, &refused) {
				t.Fatalf("W1's film.sh failed with %v", err)
			}
			return "stack@dolmen", text("gate.note_refused", map[string]string{"why": refused.Reason})
		}},
		{"passes under its own hold", func(t *testing.T, f *tasks) (string, func(string) string) {
			g := french(New(calm(), peaks{}, f))
			defer grantOf(t, g, Request{Name: "codegen", TaskID: "W1"}, "W1's grant")()
			grantOf(t, g, Request{Name: "codegen", TaskID: "W1"}, "W1's second request, under its hold")()
			return "codegen", text("gate.note_under", map[string]string{"holder": "W1", "name": "codegen"})
		}},
		{"passes under its own hold, which runs it", func(t *testing.T, f *tasks) (string, func(string) string) {
			g := french(New(calm(), peaks{"turbo": 3 << 30, "proof": 3 << 30}, f))
			g.within = func(int, int) bool { return true }
			dolmenStack(g)
			defer grantOf(t, g, admission("W1", "turbo"), "W1's turbo")()
			behind(t, g)
			grantOf(t, g, beside("W1"), "W1's film.sh")()
			return "stack@dolmen", text("gate.note_under_runs", map[string]string{"holder": "W1: turbo", "name": Commands})
		}},
		{"admitted past the memory wait", func(t *testing.T, f *tasks) (string, func(string) string) {
			m := calm()
			m.setFree(18 * machine.GiB / 10)
			g := french(New(m, peaks{"go tool task e2e": 12 * machine.GiB, "go vet ./...": 100 << 20}, f))
			g.memWait = 300 * time.Millisecond
			g.Heavy(64*machine.GiB, time.Hour)
			grantOf(t, g, Request{Name: "e2e", TaskID: "W2", What: "go tool task e2e"}, "W2's e2e alone")()
			defer grantOf(t, g, Request{Name: "vet", What: "go vet ./..."}, "the vet")()
			grant, waits := ask(t, g, Request{Name: "e2e", TaskID: "W1", What: "go tool task e2e"})
			why := await(t, waits, "W1's wait for the memory")
			await(t, grant, "W1's grant past the memory wait")()
			return "e2e", text("gate.note_admitted_memory", map[string]string{"wait": "300ms", "why": why})
		}},
		{"taken back at its timeout", func(t *testing.T, f *tasks) (string, func(string) string) {
			g := french(New(calm(), peaks{}, f))
			<-held(t, g, Request{Name: "codegen", TaskID: "W1", Timeout: 50 * time.Millisecond}).Done()
			return "codegen", back("gate.back_timeout", map[string]string{"timeout": "50ms"})
		}},
		{"taken back, its process ended", func(t *testing.T, f *tasks) (string, func(string) string) {
			ended := exec.Command(os.Args[0], "-test.run=^$") // The test binary, which ends at once: Windows has no true.
			if err := ended.Run(); err != nil {
				t.Fatal(err)
			}
			pid := ended.Process.Pid
			<-held(t, french(New(calm(), peaks{}, f)), Request{Name: "codegen", TaskID: "W1", PID: pid}).Done()
			return "codegen", back("gate.back_process_ended", map[string]string{"pid": strconv.Itoa(pid)})
		}},
		{"taken back, its ifrit went out", func(t *testing.T, f *tasks) (string, func(string) string) {
			f.light("W1", time.Now().Add(30*time.Minute))
			hold := held(t, french(New(calm(), peaks{}, f)), Request{Name: "codegen", TaskID: "W1"})
			f.putOut("W1", "went out: you left Djinn alone at 10:00")
			<-hold.Done()
			return "codegen", back("gate.back_ifrit", map[string]string{"why": "went out: you left Djinn alone at 10:00"})
		}},
		{"taken back, its ifrit ended", func(t *testing.T, f *tasks) (string, func(string) string) {
			f.light("W1", time.Now().Add(30*time.Minute))
			hold := held(t, french(New(calm(), peaks{}, f)), Request{Name: "codegen", TaskID: "W1"})
			f.putOut("W1", "ended")
			<-hold.Done()
			return "codegen", back("gate.back_ifrit_ended", nil)
		}},
		{"held long", func(t *testing.T, f *tasks) (string, func(string) string) {
			hold := held(t, french(New(calm(), peaks{}, f)), Request{Name: "codegen", TaskID: "W1"})
			defer hold.Give()
			hold.w.usual = time.Minute // Read by holdsLong only.
			hold.g.holdsLong(hold.w)
			return "codegen", text("gate.note_held_long",
				map[string]string{"held": "0s", "times": strconv.Itoa(LongTimes), "usual": "1m0s"})
		}},
		{"held long, never measured", func(t *testing.T, f *tasks) (string, func(string) string) {
			hold := held(t, french(New(calm(), peaks{}, f)), Request{Name: "codegen", TaskID: "W1"})
			defer hold.Give()
			hold.g.holdsLong(hold.w)
			return "codegen", text("gate.note_held_long_unmeasured", map[string]string{"held": "0s"})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := &tasks{rank: map[string]int{"W1": 0, "W2": 0}}
			name, note := c.drive(t, f)
			want, english := "W1 gate "+name+": "+times(note("fr")), "W1 gate "+name+": "+times(note(locales.Source))
			if want == english || strings.ContainsAny(want, "{}") {
				t.Fatalf("the note in French %q, in English %q", want, english)
			}
			if notes, ok := f.waitNoted(func(notes []string) bool { return slices.Contains(timed(notes), want) }); !ok {
				t.Fatalf("W1's events: %q\nwant %q", notes, want)
			}
		})
	}
}

// french has g's notes in French, on a short tick.
func french(g *Gates) *Gates {
	g.lang = "fr"
	g.tick = 10 * time.Millisecond
	return g
}

// text says key, with params, in a language.
func text(key string, params map[string]string) func(lang string) string {
	return func(lang string) string { return locales.T(lang, key, params) }
}

// back says a gate taken back for the reason key, with params, in a language.
func back(key string, params map[string]string) func(lang string) string {
	return func(lang string) string {
		return locales.T(lang, "gate.note_taken_back", map[string]string{"why": locales.T(lang, key, params)})
	}
}

// grantOf takes the gate r asks in the background, as ask does, and gives the give function once granted.
func grantOf(t *testing.T, g *Gates, r Request, what string) func() {
	t.Helper()
	c, _ := ask(t, g, r)
	return await(t, c, what)
}

// held takes the gate r asks and waits for its grant.
func held(t *testing.T, g *Gates, r Request) *Hold {
	t.Helper()
	hold, err := g.Take(t.Context(), r, nil)
	if err != nil {
		t.Fatal(err)
	}
	return hold
}

// admission is the admission of task's command what, heavy, run by this test's process.
func admission(task, what string) Request {
	return Request{Shared: true, TaskID: task, What: what, PID: os.Getpid()}
}

// behind has W2's heavy proof wait to hold the stack of dolmen alone, behind W1's heavy turbo (Q684): a request of W1
// for the stack waits for its own task's hold through W2's.
func behind(t *testing.T, g *Gates) {
	t.Helper()
	_, waits := run(t, g, "stack", "W2", "proof")
	await(t, waits, "W2's wait for W1's turbo")
}

// beside is task's film.sh, which shares the stack of dolmen, run by this test's process.
func beside(task string) Request {
	return Request{Name: "stack", TaskID: task, What: "film.sh", PID: os.Getpid(), Beside: true}
}

// timed is notes with their durations as Ns.
func timed(notes []string) []string {
	out := make([]string, len(notes))
	for i, n := range notes {
		out[i] = times(n)
	}
	return out
}
