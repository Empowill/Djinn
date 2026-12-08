package machine

import (
	"fmt"
	"strings"
	"testing"

	machinev1 "github.com/empowill/djinn/gen/go/machine/v1"
)

// TestPeaks_CompoundBorrowsItsHeaviestPart (W1271, Q756 A): on 03/12 at 14:33 UTC W617 had one Bash command admitted,
// prettier, eslint, three tsc, a typecheck and a jest of 16 workers chained, its first run. Its key holds several
// commands: Head gives it none, so it borrowed no cost and the gates admitted it at zero, while the jest alone had been
// measured near 10 GiB. Five minutes later the jest took 9 GiB with the swap full and the machine thrashed before the
// brake froze it. A compound command never measured costs its heaviest part: measured itself, else by its head; the
// cost is borrowed (Head names the part, Held stays zero), so the gates still count the command unmeasured.
func TestPeaks_CompoundBorrowsItsHeaviestPart(t *testing.T) {
	t.Parallel()
	r := newCostsRig(t)
	ctx := t.Context()
	peaks := NewPeaks(r.db)
	const jest = "pnpm exec jest src/business/assistant"
	for _, run := range []*machinev1.CommandServiceRecordRequest{
		{Directory: r.dir, Command: jest, CpuSeconds: 600, PeakMemoryBytes: 9 << 30, HeldSeconds: 80},
		{Directory: r.dir, Command: "pnpm exec tsc --noEmit", CpuSeconds: 900, PeakMemoryBytes: 2 << 30, HeldSeconds: 60},
		{Directory: r.dir, Command: "go test ./internal/gate", CpuSeconds: 30, PeakMemoryBytes: 700 << 20},
	} {
		peaks.Record(ctx, run)
	}
	if got := peaks.Cost(ctx, "", r.dir, jest); got.Peak != 9<<30 {
		t.Fatalf("the jest alone costs %+v", got)
	}
	compound := "git diff --name-only | xargs pnpm exec prettier --write >/dev/null ; pnpm exec tsc --noEmit ; " + jest
	if got := peaks.Cost(ctx, "", r.dir, compound); got.Peak != 9<<30 || got.CPU.Seconds() != 900 || got.Head != "pnpm exec jest" || got.Held != 0 {
		t.Errorf("a never measured command chaining the measured jest costs %+v, not the jest's peak and the tsc's CPU, borrowed", got)
	}
	// W617's own chain was longer than a key: the jest past its first KeyLength characters still counts.
	long := strings.Repeat("pnpm exec eslint --max-warnings 0 src/business/assistant/components && ", 4) + "cd " + r.dir + " && " + jest
	if strings.Contains(Key(long, r.dir), "jest") {
		t.Fatalf("the test's chain fits in a key: %q", Key(long, r.dir))
	}
	if got := peaks.Cost(ctx, "", r.dir, long); got.Peak != 9<<30 {
		t.Errorf("a chain whose key cuts the measured jest off costs %+v", got)
	}
	// A part never measured borrows what the others of its head cost, and the chain borrows it in turn.
	if got := peaks.Cost(ctx, "", r.dir, "gofmt -l . ; go test ./internal/machine"); got.Peak != 700<<20 || got.Head != "go test" {
		t.Errorf("a chain ending in an unmeasured go test costs %+v, not the other go test's", got)
	}
	// None of its parts measured, nor any command of their heads: no cost yet.
	if got := peaks.Cost(ctx, "", r.dir, "mv a b && cargo build --release"); got != (Cost{}) {
		t.Errorf("a chain of parts never measured costs %+v", got)
	}
	// PR 53: a first part longer than a key leaves a key of one command; its measured sibling lent its small cost and
	// hid the jest after it.
	peaks.Record(ctx, &machinev1.CommandServiceRecordRequest{Directory: r.dir, Command: "pnpm exec eslint src", CpuSeconds: 20, PeakMemoryBytes: 300 << 20})
	longFirst := "pnpm exec eslint --max-warnings 0 " + strings.Repeat("src/business/assistant/components/a.tsx ", 8) + "&& " + jest
	if strings.Contains(Key(longFirst, r.dir), "&&") {
		t.Fatalf("the test's first part fits in a key: %q", Key(longFirst, r.dir))
	}
	if got := peaks.Cost(ctx, "", r.dir, longFirst); got.Peak != 9<<30 || got.Head != "pnpm exec jest" {
		t.Errorf("a chain whose first part fills its key costs %+v, not its jest's", got)
	}
	// PR 53: the sides of a pipe run at once, their peaks add up; the steps of a chain do not.
	for _, run := range []*machinev1.CommandServiceRecordRequest{
		{Directory: r.dir, Command: "python3 gen.py", CpuSeconds: 50, PeakMemoryBytes: 3 << 30},
		{Directory: r.dir, Command: "python3 import.py", CpuSeconds: 40, PeakMemoryBytes: 4 << 30},
		{Directory: r.dir, Command: "cargo build --release", CpuSeconds: 120, PeakMemoryBytes: 200 << 20},
	} {
		peaks.Record(ctx, run)
	}
	if got := peaks.Cost(ctx, "", r.dir, "python3 gen.py | python3 import.py"); got.Peak != 7<<30 || got.CPU.Seconds() != 90 {
		t.Errorf("a pipe of 3 and 4 GiB costs %+v, not their sum", got)
	}
	if got := peaks.Cost(ctx, "", r.dir, "python3 gen.py & python3 import.py"); got.Peak != 7<<30 {
		t.Errorf("a command in the background beside another costs %+v, not their sum", got)
	}
	// PR 53: a printf dropped before a pipe leaves its | in the key, yet the ; before it still parts the pipe from the
	// step before: the two 1 200 MiB scripts run one after the other, their peaks do not add up.
	for _, run := range []*machinev1.CommandServiceRecordRequest{
		{Directory: r.dir, Command: "python3 prep.py", CpuSeconds: 30, PeakMemoryBytes: 1200 << 20},
		{Directory: r.dir, Command: "python3 consume.py", CpuSeconds: 20, PeakMemoryBytes: 1200 << 20},
	} {
		peaks.Record(ctx, run)
	}
	for _, sequential := range []string{
		`python3 prep.py ; printf '%s\n' input | python3 consume.py`,
		`python3 prep.py && cd sub && printf '%s\n' input | python3 consume.py`,
	} {
		if got := peaks.Cost(ctx, "", r.dir, sequential); got.Peak != 1200<<20 || got.CPU.Seconds() != 30 {
			t.Errorf("%q costs %+v, not its heaviest step's", sequential, got)
		}
	}
	if got := peaks.Cost(ctx, "", r.dir, `python3 prep.py & printf '%s\n' input | python3 consume.py`); got.Peak != 2400<<20 {
		t.Errorf("a script in the background beside a pipe costs %+v, not both peaks", got)
	}
	// PR 53: what a & puts in the background runs beside every step after it, past a ; or a && and the parts the key
	// drops, until a wait outside a pipe, which a subshell runs with no job to wait for; a && list in the background costs its heaviest pipe.
	for _, c := range []struct {
		command string
		peak    uint64
		cpu     float64
	}{
		{`python3 prep.py & cd sub && printf '%s\n' input | python3 consume.py`, 2400 << 20, 50},
		{`python3 prep.py & cargo build --release ; python3 consume.py`, 2400 << 20, 150},
		{`python3 prep.py && python3 gen.py & python3 consume.py`, 4272 << 20, 70},
		{`python3 prep.py & wait ; python3 consume.py`, 1200 << 20, 30},
		{`python3 prep.py & wait | python3 consume.py`, 2400 << 20, 50},
		{`python3 prep.py & printf '%s\n' input | wait ; python3 consume.py`, 2400 << 20, 50},
	} {
		t.Run(c.command, func(t *testing.T) {
			if got := peaks.Cost(ctx, "", r.dir, c.command); got.Peak != c.peak || got.CPU.Seconds() != c.cpu {
				t.Errorf("costs %+v, not %d MiB and %v s of CPU", got, c.peak>>20, c.cpu)
			}
		})
	}
	// PR 53: the heaviest step in CPU still counts beside the heaviest in memory.
	if got := peaks.Cost(ctx, "", r.dir, "cargo build --release && go test ./internal/gate"); got.Peak != 700<<20 || got.CPU.Seconds() != 120 || got.Head != "go test" {
		t.Errorf("a chain of a CPU-heavy step and a memory-heavy one costs %+v, not both highs", got)
	}
	// A chain measured as a whole keeps its own cost.
	peaks.Record(ctx, &machinev1.CommandServiceRecordRequest{Directory: r.dir, Command: compound, CpuSeconds: 700, PeakMemoryBytes: 8 << 30, HeldSeconds: 90})
	if got := peaks.Cost(ctx, "", r.dir, compound); got.Peak != 8<<30 || got.Head != "" || got.Held == 0 {
		t.Errorf("a chain measured itself costs %+v, not its own runs'", got)
	}
	// PR 53: a worker's chain of thousands of parts over a table of thousands of measured commands is one lookup per
	// part, not a parse of the whole table: it cost minutes of CPU in djinn up, and every gate admission waited.
	// Parsing the table per part, 2 000 parts over 3 000 costs took more than 100 s; by lookups, 0.2 s of CPU.
	var all []*machinev1.CommandCost
	for i := range 1000 {
		all = append(all, &machinev1.CommandCost{Command: Key(fmt.Sprintf("go test ./internal/p%d", i), r.dir), Runs: 1, PeakMemoryBytes: 500 << 20, CpuSeconds: 10})
	}
	all = append(all, &machinev1.CommandCost{Command: Key(jest, r.dir), Runs: 1, PeakMemoryBytes: 9 << 30, CpuSeconds: 600})
	var chain []string
	for i := range 1000 {
		chain = append(chain, fmt.Sprintf("go test ./x/q%d", i))
	}
	if got := byParts(all, strings.Join(append(chain, jest), " ; "), r.dir); got.Peak != 9<<30 || got.Head != "pnpm exec jest" {
		t.Errorf("a chain of 1 000 parts ending in the jest costs %+v", got)
	}
	if got := byParts(all, strings.Join(chain, " ; "), r.dir); got.Peak != 500<<20 || got.Head != "go test" {
		t.Errorf("a chain of 1 000 unmeasured go tests costs %+v, not the others of their head", got)
	}
}
