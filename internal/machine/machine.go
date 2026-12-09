// Package machine discovers what the machine has (cores, memory, disk, GPUs) and how loaded it is (load, pressure),
// and turns it into the number of workers Djinn runs at once, whether a new worker or a gate may start now, and
// whether a local model can run.
package machine

import (
	"cmp"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	djinnv1 "github.com/empowill/djinn/gen/go/djinn/v1"
)

// MiB is a mebibyte; GiB is a gibibyte.
const (
	MiB = 1 << 20
	GiB = 1 << 30
)

// Pressure is how much of the last 10 seconds tasks waited for a resource, in percent: Linux's pressure stall
// information.
type Pressure struct {
	Some float64 // at least one task waited
	Full float64 // every task waited
}

// Snapshot is the machine as read at one time. What the system does not give stays unknown.
type Snapshot struct {
	OS, Arch        string
	Cores           int
	MemoryTotal     uint64 // bytes; 0 when unknown
	MemoryAvailable uint64 // bytes available to new programs
	// SwapTotal and SwapFree are the swap's size and what is left of it, in bytes (Linux); 0 when unknown or without
	// swap.
	SwapTotal, SwapFree uint64
	Load1               float64
	LoadKnown           bool
	CPU, Memory         *Pressure // nil without PSI
	// MemoryLevel is macOS's memory pressure level (kern.memorystatus_vm_pressure_level): 1 normal, 2 warning,
	// 4 critical; 0 when unknown.
	MemoryLevel int
	Disk        *Disk // the data folder's; nil when unknown
	GPUs        []GPU
	Time        time.Time
	// WorkersResident is the resident memory of Djinn's running workers, in bytes (Monitor.SetWorkerMemory): memory
	// available already leaves it out, so what Djinn may commit counts it back in (CommitMemory); 0 when unknown.
	WorkersResident uint64
}

// SwapNearlyFull is the share of the swap left under which it counts as full (SwapFull): what is left takes no
// worker's growth any more. From 01/12 to 04/12/2026 (L131) the developer's 15 GiB swap had under 0.1 % left 40 % of
// the time, under 5 % 71 % of the time, under 10 % 77 %.
const SwapNearlyFull = 0.10

// SwapFull says whether the machine has a swap and less than SwapNearlyFull of it is left: the memory available then
// counts the file cache that the machine must read again as soon as it gives it up, and it thrashes long before the
// memory available runs out (L131: from 10 % available). false without swap, or where the swap is unknown.
func (s Snapshot) SwapFull() bool {
	return s.SwapTotal > 0 && float64(s.SwapFree) < SwapNearlyFull*float64(s.SwapTotal)
}

// ByPressure says whether the system's own memory pressure level judges the memory instead of the memory available:
// on macOS, which compresses then swaps rather than refuse, and always shows little free (L30, option 2). The memory
// available then holds no worker back (Slots, Monitor.Available) and no gate (Room): the level does (Pressure,
// GatePressure, Warned). The memory available stays what the window shows.
func (s Snapshot) ByPressure() bool {
	return s.OS == "darwin" && s.MemoryLevel > 0
}

// macOS's memory pressure levels that may hold new workers: warning at the Minimal and Medium notches, critical from
// High up.
const (
	MemoryWarning  = 2
	MemoryCritical = 4
)

// Policy turns a snapshot into a number of workers and a pressure verdict. Every threshold is a field: the
// defaults are DefaultPolicy.
type Policy struct {
	// Notch is the operating load slider notch that controls how much of the machine Djinn uses.
	Notch djinnv1.LoadNotch
	// Workers, when above 0, is the number of workers, whatever the machine (djinn up --workers).
	Workers int
	// One worker per CoresPerWorker cores, and per MemoryPerWorker bytes beyond MemoryReserve; the smaller wins,
	// between 1 and MaxWorkers.
	CoresPerWorker  int
	MemoryPerWorker uint64
	MemoryReserve   uint64
	MaxWorkers      int
	// WorkerMemory, when above 0, is the most memory a worker may hold, in bytes, where it runs in a systemd scope
	// of its own (Scopes, djinn up --worker-memory): past it, the kernel reclaims, then kills a process of the worker.
	// 0, the default: no ceiling. An expert setting, never tied to operating load notches.
	WorkerMemory uint64
	// WorkerMemoryGuard, when above 0, is an optional guardrail factor (typically 2 to 3) applied to the provider's
	// observed typical peak (median of latest WorkerPeaks finished workers) to set a dynamic MemoryMax ceiling for
	// each worker, at least its forecast (peak + WorkerMargin). 0, the default: disabled.
	// Without measurements (measured == 0), no ceiling is set. Never tied to operating load notches.
	WorkerMemoryGuard float64
	// The machine is under pressure when, over the last 10 seconds, tasks waited for the CPU at least CPUPressure
	// percent of the time, or for memory at least MemoryPressure percent (PSI "some").
	CPUPressure    float64
	MemoryPressure float64
	// Without PSI: when the load average per core reaches LoadPerCore, or the memory available falls below
	// MemoryFree of the total. On macOS, for now, neither: Djinn delegates to the system, and only its critical memory
	// pressure level holds a worker or a gate (pressure, Q103 B). MemoryLevel, the level that holds where a system
	// reports one but delegation does not apply: 0 means critical.
	LoadPerCore float64
	MemoryFree  float64
	MemoryLevel int
	// A gate goes to a command measured in its project only when the memory available, less the peaks of the
	// commands holding a gate, holds its peak plus CommandMargin (Room); a command never measured goes as it comes.
	// Djinn's recommendation: the developer may change it.
	CommandMargin uint64
	// Another worker starts only when the memory available, less what the workers running may still take, holds the
	// typical peak of a worker of its provider plus WorkerMargin. The typical peak is the median of the peaks of the
	// latest WorkerPeaks finished workers of that provider; WorkerPeak while none is measured. A running worker may
	// still take the typical peak of its provider less what it uses now; one not read yet, all of it.
	WorkerPeak   uint64
	WorkerPeaks  int
	WorkerMargin uint64
	// Percentile is the percentile of a worker's memory series it is engaged at (95, 80, 70, 60 or 50): a running
	// worker at that percentile of its own readings, a new one at the median of the latest WorkerPeaks finished
	// workers' value at it. The higher the notch, the lower: builds and tests spike a worker's memory, and the gates
	// already serialize them. 0 is 95.
	Percentile int
	// Share is the fraction of machine capacity this policy grants (0.20 to 1.50).
	Share float64
	// MemoryShare is the maximum fraction of total RAM Djinn may commit in peak forecasts (0.20 to 1.50).
	// On max (1.0), all RAM except WorkerMargin may be committed; overclock (1.50) may exceed what the rule engages.
	MemoryShare float64
	// Auto is whether the operating load is currently managed by auto mode.
	Auto bool
	// A local model runs on an NVIDIA or AMD GPU, its driver loaded, with ModelGPUMemory of its own; on Apple
	// Silicon with ModelMemory of unified memory; else on the CPU, slowly, with ModelMemory. Its weights need
	// ModelDisk free on the disk of the data folder.
	ModelGPUMemory uint64
	ModelMemory    uint64
	ModelDisk      uint64
}

// ManualNotches is the ordered list of 5 manual operating load notches.
var ManualNotches = []djinnv1.LoadNotch{
	djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL,
	djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM,
	djinnv1.LoadNotch_LOAD_NOTCH_HIGH,
	djinnv1.LoadNotch_LOAD_NOTCH_MAX,
	djinnv1.LoadNotch_LOAD_NOTCH_OVERCLOCK,
}

// NotchIndex returns the index of a notch among the manual notches (0 to 4),
// mapping LIGHT to MEDIUM (1).
func NotchIndex(n djinnv1.LoadNotch) int {
	switch n {
	case djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL:
		return 0
	case djinnv1.LoadNotch_LOAD_NOTCH_LIGHT, djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM:
		return 1
	case djinnv1.LoadNotch_LOAD_NOTCH_HIGH:
		return 2
	case djinnv1.LoadNotch_LOAD_NOTCH_MAX:
		return 3
	case djinnv1.LoadNotch_LOAD_NOTCH_OVERCLOCK:
		return 4
	default:
		return 1
	}
}

// NotchPolicy returns the policy of the operating load notch.
// Medium is the default policy Djinn runs with.
func NotchPolicy(notch djinnv1.LoadNotch) Policy {
	switch notch {
	case djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL:
		return Policy{
			Notch:           djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL,
			CoresPerWorker:  2,
			MemoryPerWorker: 2 * GiB,
			MemoryReserve:   2 * GiB,
			MaxWorkers:      16,
			// Strict PSI pressure thresholds. The CPU's "some" counts the time one task waited for a core: on 16
			// cores a go test's bursts of goroutines read 30 to 57 % on a machine half idle (W347), so 40.
			CPUPressure:    40,
			MemoryPressure: 5,
			// Strict load and memory limits without PSI: back off at 1 load per core or <20% free RAM (never on
			// macOS, which delegates to the system: pressure).
			LoadPerCore: 1.0,
			MemoryFree:  0.20,
			MemoryLevel: MemoryWarning,
			// 1 GiB gate margin: ample headroom for host commands.
			CommandMargin:  1024 << 20,
			WorkerPeak:     GiB,
			WorkerPeaks:    10,
			WorkerMargin:   512 << 20,
			Percentile:     95,
			Share:          0.20,
			MemoryShare:    0.20,
			ModelGPUMemory: 6 * GiB,
			ModelMemory:    16 * GiB,
			ModelDisk:      10 * GiB,
		}
	case djinnv1.LoadNotch_LOAD_NOTCH_LIGHT:
		// Deprecated light notch maps to medium.
		return NotchPolicy(djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM)
	case djinnv1.LoadNotch_LOAD_NOTCH_HIGH:
		return Policy{
			Notch:           djinnv1.LoadNotch_LOAD_NOTCH_HIGH,
			CoresPerWorker:  2,
			MemoryPerWorker: 2 * GiB,
			MemoryReserve:   2 * GiB,
			MaxWorkers:      16,
			// Tolerant PSI thresholds: permits temporary pressure spikes during parallel builds.
			CPUPressure:    80,
			MemoryPressure: 15,
			// Tolerant non-PSI thresholds: 3.0 load per core or <5% free RAM.
			LoadPerCore: 3.0,
			MemoryFree:  0.05,
			MemoryLevel: MemoryCritical,
			// 384 MiB gate margin: compact gate buffer allowing more concurrent gated commands.
			CommandMargin:  384 << 20,
			WorkerPeak:     GiB,
			WorkerPeaks:    10,
			WorkerMargin:   384 << 20,
			Percentile:     70,
			Share:          0.80,
			MemoryShare:    0.80,
			ModelGPUMemory: 6 * GiB,
			ModelMemory:    16 * GiB,
			ModelDisk:      10 * GiB,
		}
	case djinnv1.LoadNotch_LOAD_NOTCH_MAX:
		return Policy{
			Notch:           djinnv1.LoadNotch_LOAD_NOTCH_MAX,
			CoresPerWorker:  2,
			MemoryPerWorker: 2 * GiB,
			MemoryReserve:   2 * GiB,
			MaxWorkers:      16,
			// Aggressive PSI thresholds: keeps workers running unless heavily stalled.
			CPUPressure:    90,
			MemoryPressure: 25,
			// Aggressive non-PSI thresholds: 5.0 load per core or <2% free RAM.
			LoadPerCore: 5.0,
			MemoryFree:  0.02,
			MemoryLevel: MemoryCritical,
			// 256 MiB gate margin: minimum safe gate margin.
			CommandMargin:  256 << 20,
			WorkerPeak:     GiB,
			WorkerPeaks:    10,
			WorkerMargin:   256 << 20,
			Percentile:     60,
			Share:          1.0,
			MemoryShare:    1.0,
			ModelGPUMemory: 6 * GiB,
			ModelMemory:    16 * GiB,
			ModelDisk:      10 * GiB,
		}
	case djinnv1.LoadNotch_LOAD_NOTCH_OVERCLOCK:
		return Policy{
			Notch:           djinnv1.LoadNotch_LOAD_NOTCH_OVERCLOCK,
			CoresPerWorker:  2,
			MemoryPerWorker: 2 * GiB,
			MemoryReserve:   2 * GiB,
			MaxWorkers:      16,
			// Overclock accepts saturation and pressure.
			CPUPressure:    95,
			MemoryPressure: 40,
			LoadPerCore:    8.0,
			MemoryFree:     0.01,
			MemoryLevel:    MemoryCritical,
			// 128 MiB gate margin: very compact gate buffer.
			CommandMargin:  128 << 20,
			WorkerPeak:     GiB,
			WorkerPeaks:    10,
			WorkerMargin:   256 << 20,
			Percentile:     50,
			Share:          1.50,
			MemoryShare:    1.50,
			ModelGPUMemory: 6 * GiB,
			ModelMemory:    16 * GiB,
			ModelDisk:      10 * GiB,
		}
	case djinnv1.LoadNotch_LOAD_NOTCH_AUTO:
		// Auto mode dynamically chooses among the 5 notches; its initial fallback is Minimal.
		return NotchPolicy(djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL)
	default: // LOAD_NOTCH_MEDIUM or LOAD_NOTCH_UNSPECIFIED
		return Policy{
			Notch:           djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM,
			CoresPerWorker:  2,
			MemoryPerWorker: 2 * GiB,
			MemoryReserve:   2 * GiB,
			MaxWorkers:      16,
			// Standard PSI thresholds: 65% CPU wait (above a test run's bursts, W347), 10% memory wait.
			CPUPressure:    65,
			MemoryPressure: 10,
			// Standard non-PSI thresholds: 2.0 load per core or <10% free RAM, or macOS's warning.
			LoadPerCore: 2.0,
			MemoryFree:  0.10,
			MemoryLevel: MemoryWarning,
			// 512 MiB gate margin: default gate margin.
			CommandMargin:  512 << 20,
			WorkerPeak:     GiB,
			WorkerPeaks:    10,
			WorkerMargin:   512 << 20,
			Percentile:     80,
			Share:          0.50,
			MemoryShare:    0.50,
			ModelGPUMemory: 6 * GiB,
			ModelMemory:    16 * GiB,
			ModelDisk:      10 * GiB,
		}
	}
}

// DefaultPolicy is the policy Djinn runs with: medium operating load. A worker is mostly an agent waiting for its
// model; the heavy commands it runs (builds, tests, code generation) go through gates. Two cores and 2 GiB a worker
// leaves room for them.
func DefaultPolicy() Policy {
	return NotchPolicy(djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM)
}

// AvailableMemory returns the memory available to new programs: s.MemoryAvailable,
// or s.MemoryTotal when available is unknown.
func (p Policy) AvailableMemory(s Snapshot) uint64 {
	if s.MemoryAvailable > 0 {
		return s.MemoryAvailable
	}
	return s.MemoryTotal
}

// CommitMemory returns the memory Djinn could use with no worker running: the memory available plus what its
// running workers hold (s.WorkersResident), which the memory available already leaves out; at most the total. Counting
// the workers' own memory both out of what is available and into what they engage would count it twice.
func (p Policy) CommitMemory(s Snapshot) uint64 {
	return p.commitBase(s.MemoryTotal, p.AvailableMemory(s), s.WorkersResident)
}

// commitBase is available plus resident, at most total when total is known.
func (p Policy) commitBase(total, available, resident uint64) uint64 {
	if available == 0 {
		return 0
	}
	base := available + resident
	if total > 0 && base > total {
		base = max(total, available)
	}
	return base
}

// MemoryPercentile is the percentile a worker is engaged at (Percentile): 95 when unset.
func (p Policy) MemoryPercentile() int {
	if p.Percentile <= 0 || p.Percentile > 95 {
		return 95
	}
	return p.Percentile
}

// EngagedAt says at which percentile of its memory a worker is engaged, and why: "engaged at p50 (overclock)".
func (p Policy) EngagedAt() string {
	return fmt.Sprintf("engaged at p%d (%s)", p.MemoryPercentile(), p.NotchName())
}

// UsableMemory returns the memory Djinn could use beyond the reserve, its running workers' included:
// max(0, CommitMemory - MemoryReserve).
func (p Policy) UsableMemory(s Snapshot) uint64 {
	avail := p.CommitMemory(s)
	res := p.MemoryReserve
	if res == 0 {
		res = 2 * GiB
	}
	if avail > res {
		return avail - res
	}
	return 0
}

// WorkerForecast returns the forecast peak memory per worker (typical peak plus WorkerMargin).
// Without measurements, it returns WorkerPeak + WorkerMargin (1.5 GiB by default).
func (p Policy) WorkerForecast(peaks ...uint64) uint64 {
	forecast := p.WorkerMargin
	if typical, _ := p.Typical(peaks); typical > 0 {
		forecast += typical
	} else if p.WorkerPeak > 0 {
		forecast += p.WorkerPeak
	} else {
		forecast += GiB
	}
	if forecast == 0 {
		forecast = 1536 * MiB
	}
	return forecast
}

// RuleMemory returns the memory the rule would engage on a machine with total RAM.
func (p Policy) RuleMemory(total uint64) uint64 {
	if total <= p.WorkerMargin {
		return 0
	}
	return total - p.WorkerMargin
}

// CommittableLimit is the maximum memory Djinn commits to peak forecasts, available being the memory Djinn could use
// with no worker running (CommitMemory: free + reclaimable + its running workers' own). Djinn's engaged memory never
// exceeds the notch's share of it beyond the reserve, with Overclock included only up to the reserve (at most
// available). It returns 0 when available is 0 or unknown.
func (p Policy) CommittableLimit(available uint64) uint64 {
	if available == 0 {
		return 0
	}
	res := p.MemoryReserve
	if res == 0 {
		res = 2 * GiB
	}
	var usable uint64
	if available > res {
		usable = available - res
	}
	if usable == 0 {
		return 0
	}
	share := p.Share
	if share <= 0 {
		share = p.MemoryShare
	}
	if share <= 0 {
		return 0
	}
	limit := uint64(math.Round(float64(usable) * share))
	if limit > available {
		limit = available
	}
	return limit
}

// NotchName returns the lowercase name of a load notch.
func NotchName(notch djinnv1.LoadNotch) string {
	switch notch {
	case djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL:
		return "minimal"
	case djinnv1.LoadNotch_LOAD_NOTCH_LIGHT:
		return "light"
	case djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM, djinnv1.LoadNotch_LOAD_NOTCH_UNSPECIFIED:
		return "medium"
	case djinnv1.LoadNotch_LOAD_NOTCH_HIGH:
		return "high"
	case djinnv1.LoadNotch_LOAD_NOTCH_MAX:
		return "max"
	case djinnv1.LoadNotch_LOAD_NOTCH_OVERCLOCK:
		return "overclock"
	case djinnv1.LoadNotch_LOAD_NOTCH_AUTO:
		return "auto"
	default:
		return "medium"
	}
}

// NotchName is the name of the policy's load notch.
func (p Policy) NotchName() string {
	return NotchName(p.Notch)
}

// NotchTitle returns the title-case name of a notch (e.g. "Minimal", "Medium", "High", "Max", "Overclock", "Auto").
func NotchTitle(notch djinnv1.LoadNotch) string {
	switch notch {
	case djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL:
		return "Minimal"
	case djinnv1.LoadNotch_LOAD_NOTCH_LIGHT:
		return "Light"
	case djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM, djinnv1.LoadNotch_LOAD_NOTCH_UNSPECIFIED:
		return "Medium"
	case djinnv1.LoadNotch_LOAD_NOTCH_HIGH:
		return "High"
	case djinnv1.LoadNotch_LOAD_NOTCH_MAX:
		return "Max"
	case djinnv1.LoadNotch_LOAD_NOTCH_OVERCLOCK:
		return "Overclock"
	case djinnv1.LoadNotch_LOAD_NOTCH_AUTO:
		return "Auto"
	default:
		return "Medium"
	}
}

// NotchTitle returns the title-case name of the policy's load notch.
func (p Policy) NotchTitle() string {
	return NotchTitle(p.Notch)
}

// ParseNotch parses a string into a LoadNotch.
func ParseNotch(s string) (djinnv1.LoadNotch, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "minimal":
		return djinnv1.LoadNotch_LOAD_NOTCH_MINIMAL, nil
	case "light":
		// Old saved "light" maps to Medium.
		return djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM, nil
	case "medium":
		return djinnv1.LoadNotch_LOAD_NOTCH_MEDIUM, nil
	case "high":
		return djinnv1.LoadNotch_LOAD_NOTCH_HIGH, nil
	case "max":
		return djinnv1.LoadNotch_LOAD_NOTCH_MAX, nil
	case "overclock":
		return djinnv1.LoadNotch_LOAD_NOTCH_OVERCLOCK, nil
	case "auto":
		return djinnv1.LoadNotch_LOAD_NOTCH_AUTO, nil
	default:
		return djinnv1.LoadNotch_LOAD_NOTCH_UNSPECIFIED, fmt.Errorf("unknown load notch %q: expected minimal, medium, high, max, overclock, or auto", s)
	}
}

// CPUSlots returns the worker slots allowed by the CPU rule before notch scaling:
// one worker per 2 cores, at least 1, up to MaxWorkers.
func (p Policy) CPUSlots(s Snapshot) int {
	cores := max(s.Cores, 1)
	cpw := p.CoresPerWorker
	if cpw <= 0 {
		cpw = 2
	}
	maxW := p.MaxWorkers
	if maxW <= 0 {
		maxW = 16
	}
	return min(max(cores/cpw, 1), maxW)
}

// MemorySlots returns the worker slots allowed by memory at 100% (usable memory / worker forecast) before notch scaling:
// usable memory is available plus the running workers' own, minus reserve (UsableMemory); forecast is measured peak
// per worker or default; at least 1, up to MaxWorkers.
// A machine whose memory is unknown, or judged by its pressure level (ByPressure), returns MaxWorkers.
func (p Policy) MemorySlots(s Snapshot, peaks ...uint64) int {
	avail := p.CommitMemory(s)
	maxW := p.MaxWorkers
	if maxW <= 0 {
		maxW = 16
	}
	if avail == 0 || s.ByPressure() {
		return maxW
	}
	usable := p.UsableMemory(s)
	forecast := p.WorkerForecast(peaks...)
	if usable == 0 {
		return 1
	}
	return min(max(int(usable/forecast), 1), maxW)
}

// BindingResource reports which resource limits worker capacity: "memory" or "cpu".
func (p Policy) BindingResource(s Snapshot, peaks ...uint64) string {
	if p.AvailableMemory(s) > 0 && p.MemorySlots(s, peaks...) < p.CPUSlots(s) {
		return "memory"
	}
	return "cpu"
}

// BaseSlots is the number of worker slots the machine allows today under the standard rule:
// min of what CPU allows and what memory allows, up to 16, at least 1.
func (p Policy) BaseSlots(s Snapshot, peaks ...uint64) (int, string) {
	cores := max(s.Cores, 1)
	cpw := p.CoresPerWorker
	if cpw <= 0 {
		cpw = 2
	}
	cpuRule := fmt.Sprintf("one per %d cores of %d", cpw, cores)
	rawCPU := max(cores/cpw, 1)

	avail := p.CommitMemory(s)
	res := p.MemoryReserve
	if res == 0 {
		res = 2 * GiB
	}
	forecast := p.WorkerForecast(peaks...)
	memRule := fmt.Sprintf("one per %s of memory beyond %s, of %s", size(forecast), size(res), size(avail))

	maxW := p.MaxWorkers
	if maxW <= 0 {
		maxW = 16
	}

	if s.ByPressure() {
		// macOS's pressure level judges the memory (Pressure): the CPU rule alone counts the slots.
		avail, cpuRule = 0, cpuRule+", the memory judged by macOS's pressure level"
	}
	rawMem := maxW
	if avail > 0 {
		usable := p.UsableMemory(s)
		rawMem = max(int(usable/forecast), 1)
	}

	n := min(rawCPU, rawMem)
	rule := cpuRule
	switch {
	case avail > 0 && rawMem < rawCPU:
		rule = memRule
	case avail > 0 && rawMem == rawCPU:
		rule += ", and " + memRule
	}
	if n > maxW {
		return maxW, fmt.Sprintf("%d, the most Djinn runs (%s gives more)", maxW, rule)
	}
	return n, fmt.Sprintf("%d: %s", n, rule)
}

// BaseSlots returns the number of slots given by the current machine rule without notch scaling.
func BaseSlots(s Snapshot) int {
	n, _ := DefaultPolicy().BaseSlots(s)
	return n
}

// Slots is the most workers the machine runs at once, and the rule that gave it.
// Workers allowed = the notch's share of min(what the CPU rule allows, what the memory allows),
// where memory allows (memory Djinn may engage at that notch) / (the measured peak forecast per worker); the memory
// Djinn may engage counts its running workers' own back in (CommitMemory), so a worker's memory does not take a slot
// from the others. On macOS (ByPressure), the memory rule drops: the notch's share of the CPU rule counts the workers,
// and the pressure level holds new ones (Pressure).
func (p Policy) Slots(s Snapshot, peaks ...uint64) (int, string) {
	if p.Workers > 0 {
		return p.Workers, fmt.Sprintf("%d, set by djinn up --workers", p.Workers)
	}
	base, rule := p.BaseSlots(s, peaks...)
	share := p.share()
	workers := p.BarSlots(s)
	avail := p.CommitMemory(s)
	if avail > 0 && !s.ByPressure() {
		memEngaged := p.CommittableLimit(avail)
		forecast := p.WorkerForecast(peaks...)
		memAllowed := max(1, int(memEngaged/forecast))
		workers = min(workers, memAllowed)
	}
	if share == 1.0 {
		return workers, rule
	}
	pct := int(math.Round(share * 100))
	return workers, fmt.Sprintf("%d: %d%% of %d (%s)", workers, pct, base, rule)
}

// BarSlots is the most workers the notch itself lets run, before the memory's share of Slots: its share of the CPU
// rule's slots, at least 1; djinn up --workers when set. It changes only with the notch: lowering the notch pauses the
// workers above it, never a dip of the memory available, which pausing would not free.
func (p Policy) BarSlots(s Snapshot) int {
	if p.Workers > 0 {
		return p.Workers
	}
	return max(1, int(math.Round(p.share()*float64(p.CPUSlots(s)))))
}

// share is the policy's Share, or its notch's, or Medium's.
func (p Policy) share() float64 {
	switch {
	case p.Share > 0:
		return p.Share
	case p.Notch != 0:
		return NotchPolicy(p.Notch).Share
	}
	return 0.50
}

// NotchSlots is the most workers a notch lets run on the machine as it is now.
type NotchSlots struct {
	Notch djinnv1.LoadNotch
	Slots int
}

// Pressure says why the machine is under pressure, or "" when it is not. Under pressure, no worker starts and no
// gate is granted; what runs goes on.
func (p Policy) Pressure(s Snapshot) string {
	return p.pressure(s, cmp.Or(p.MemoryLevel, MemoryCritical))
}

// GatePressure says why the machine is under pressure for the gates, or "" when it is not: Pressure, but macOS's level
// holds a gate at critical only, whatever the notch. At warning, only a heavy command waits, and for MemoryWait at
// most (Warned): warning is frequent and passing on a busy Mac, and a gate waiting on it without end held the work.
func (p Policy) GatePressure(s Snapshot) string {
	return p.pressure(s, MemoryCritical)
}

// pressure is Pressure, macOS's memory pressure level holding from level up. On macOS, Djinn leaves the machine's
// pressure to the system, which schedules and compresses memory itself (Q103 B, W166): only the critical level it
// reports holds a worker or a gate, whatever the notch; the load average, high on a busy Mac whose memory is mostly
// free (W163: 12 to 32 on 3 cores), and the memory available hold nothing.
func (p Policy) pressure(s Snapshot, level int) string {
	if s.OS == "darwin" {
		if s.MemoryLevel >= MemoryCritical {
			return "the system reports critical memory pressure"
		}
		return ""
	}
	switch {
	case s.CPU != nil && s.CPU.Some >= p.CPUPressure:
		return fmt.Sprintf("tasks waited for the CPU %.0f%% of the last 10 s (%.0f%% at most)", s.CPU.Some, p.CPUPressure)
	case s.Memory != nil && s.Memory.Some >= p.MemoryPressure:
		return fmt.Sprintf("tasks waited for memory %.0f%% of the last 10 s (%.0f%% at most)", s.Memory.Some, p.MemoryPressure)
	case s.MemoryLevel >= level:
		if s.MemoryLevel >= MemoryCritical {
			return "the system reports critical memory pressure"
		}
		return "the system reports memory pressure"
	case s.CPU == nil && s.LoadKnown && s.Cores > 0 && s.Load1/float64(s.Cores) >= p.LoadPerCore:
		return fmt.Sprintf("the load is %.1f on %d cores (%.1f a core at most)", s.Load1, s.Cores, p.LoadPerCore)
	case s.Memory == nil && s.MemoryLevel == 0 && s.MemoryTotal > 0 &&
		float64(s.MemoryAvailable) < p.MemoryFree*float64(s.MemoryTotal):
		return fmt.Sprintf("%s of memory available of %s (%.0f%% at least)", size(s.MemoryAvailable), size(s.MemoryTotal),
			p.MemoryFree*100)
	}
	return ""
}

// CommandPeakShare is the most of the machine's memory a command's peak counts for in Room: a peak measured past it,
// a tree gone wrong or a command learned under another's key, never asks more than the machine can give (W139).
const CommandPeakShare = 0.5

// Room says why the machine cannot hold the command yet, its measured peak memory being peak, or "" when it can: the
// memory available, less held (the peaks of the commands holding a gate, which may not have reached them yet), holds
// the peak plus CommandMargin, the peak counted at CommandPeakShare of the memory at most. A command never measured
// (peak 0), a machine whose memory is unknown, or a command that nothing measured holds a gate beside (held 0) has
// room: alone, waiting frees nothing for it (W139). On macOS (ByPressure), the memory available never holds a command:
// the pressure level does (GatePressure, Warned).
func (p Policy) Room(s Snapshot, command string, peak, held uint64) string {
	if peak == 0 || s.MemoryTotal == 0 || held == 0 || s.ByPressure() {
		return ""
	}
	capped := ""
	if most := uint64(float64(s.MemoryTotal) * CommandPeakShare); peak > most {
		peak, capped = most, fmt.Sprintf(" (counted at %.0f%% of %s)", CommandPeakShare*100, size(s.MemoryTotal))
	}
	free := s.MemoryAvailable - min(held, s.MemoryAvailable)
	if free >= peak+p.CommandMargin {
		return ""
	}
	why := fmt.Sprintf("%s peaks at %s%s, %s free", command, size(peak), capped, size(s.MemoryAvailable))
	return why + fmt.Sprintf(", %s of it for the commands holding a gate", size(min(held, s.MemoryAvailable)))
}

// Warned says why a heavy command waits for its gate while macOS reports memory pressure, warning or worse
// (MemoryLevel), or "" when it need not: what Room reads, Activity Monitor's Memory Used left out, does not see the
// compressor fill, and warning is the kernel's word that it does (Q86 A). Like Room, a command no measured command
// holds a gate beside (held 0) goes: waiting frees nothing of Djinn's for it. The gates bound this wait as Room's.
// Linux has no level (0): never.
func (p Policy) Warned(s Snapshot, command string, held uint64) string {
	if held == 0 || s.MemoryLevel < MemoryWarning {
		return ""
	}
	return fmt.Sprintf("the system reports %s memory pressure, and %s is heavy", levelName(s.MemoryLevel), command)
}

// levelName names macOS's memory pressure level.
func levelName(level int) string {
	switch {
	case level >= MemoryCritical:
		return "critical"
	case level >= MemoryWarning:
		return "warning"
	}
	return "normal"
}

// Typical is the typical peak memory of a worker, and how many measured peaks gave it: the median of the first
// WorkerPeaks of peaks, the latest first; WorkerPeak and 0 when none is measured. With an even count, the mean of the
// two in the middle.
func (p Policy) Typical(peaks []uint64) (uint64, int) {
	var measured []uint64
	for _, v := range peaks {
		if v > 0 && (p.WorkerPeaks <= 0 || len(measured) < p.WorkerPeaks) {
			measured = append(measured, v)
		}
	}
	n := len(measured)
	if n == 0 {
		return p.WorkerPeak, 0
	}
	slices.Sort(measured)
	if n%2 == 1 {
		return measured[n/2], n
	}
	return measured[n/2-1]/2 + measured[n/2]/2, n
}

// WorkerMemoryMax calculates the dynamic memory ceiling (MemoryMax in bytes) for a worker of a provider
// with observed peak and measured count, using the guardrail factor.
// When factor <= 0 or measured == 0, the guardrail sets no ceiling (returns 0).
// When measured > 0, it returns at least the current forecast (peak + WorkerMargin), and factor * peak if larger.
func (p Policy) WorkerMemoryMax(factor float64, peak uint64, measured int) uint64 {
	if factor <= 0 || measured == 0 {
		return 0
	}
	forecast := peak + p.WorkerMargin
	scaled := uint64(math.Round(float64(peak) * factor))
	return max(scaled, forecast)
}

// WorkerMemoryCeiling returns the memory ceiling in bytes for a worker of a provider,
// evaluating the guardrail (if WorkerMemoryGuard > 0) against the hard ceiling WorkerMemory.
// Returns 0 when no ceiling applies.
func (p Policy) WorkerMemoryCeiling(peak uint64, measured int) uint64 {
	guard := p.WorkerMemoryMax(p.WorkerMemoryGuard, peak, measured)
	switch {
	case p.WorkerMemory > 0 && guard > 0:
		return min(p.WorkerMemory, guard)
	case p.WorkerMemory > 0:
		return p.WorkerMemory
	default:
		return guard
	}
}

// WorkerRoom says why the machine cannot hold another worker of provider yet, or "" when it can. Two checks:
//   - engaged (what the workers running are engaged at, their resident memory included) plus the new worker's
//     forecast stays within CommittableLimit of the memory Djinn could use with no worker running: available plus
//     resident, the running workers' resident memory, which available already leaves out;
//   - the memory available, less held (what the workers running may still take beyond what they hold), holds peak,
//     the typical memory of a worker of provider measured over measured workers (Typical), plus WorkerMargin.
//
// A machine whose memory is unknown (available 0) has room.
func (p Policy) WorkerRoom(total, available, resident, held, engaged uint64, provider string, peak uint64, measured int) string {
	forecast := peak + p.WorkerMargin
	if total > 0 && available > 0 {
		if limit := p.CommittableLimit(p.commitBase(total, available, resident)); limit > 0 && engaged+forecast > limit {
			why := fmt.Sprintf("load %s commits up to %s of memory", p.NotchName(), size(limit))
			if resident > 0 {
				why += fmt.Sprintf(" (%s available, %s held by the workers running)", size(available), size(resident))
			}
			if engaged > 0 {
				why += fmt.Sprintf(", %s already engaged", size(engaged))
			}
			return why + fmt.Sprintf(", needs %s at p%d", size(forecast), p.MemoryPercentile())
		}
	}
	free := available - min(held, available)
	if available == 0 || free >= forecast {
		return ""
	}
	how := "none measured yet"
	switch {
	case measured == 1:
		how = "the one measured"
	case measured > 1:
		how = fmt.Sprintf("the median of the last %d measured", measured)
	}
	why := fmt.Sprintf("a %s worker peaks at %s (%s), %s free", provider, size(peak), how, size(available))
	if held > 0 {
		why += fmt.Sprintf(", %s of it for the workers running", size(min(held, available)))
	}
	return why + fmt.Sprintf(", %s kept", size(p.WorkerMargin))
}

// LocalModel says whether a local open-weight model can run on the machine, and why: dispatch asks one only where it
// can (T07). The first usable GPU decides; without one, the memory.
func (p Policy) LocalModel(s Snapshot) (bool, string) {
	if s.Disk != nil && s.Disk.Available < p.ModelDisk {
		return false, fmt.Sprintf("%s free on the disk of %s, %s at least for a model's weights", size(s.Disk.Available),
			s.Disk.Path, size(p.ModelDisk))
	}
	var unusable []string
	for _, g := range s.GPUs {
		ok, why := p.usable(g, s.MemoryTotal)
		if ok {
			return true, why
		}
		unusable = append(unusable, why)
	}
	noGPU := "no GPU found"
	if len(unusable) > 0 {
		noGPU = strings.Join(unusable, "; ")
	}
	switch {
	case s.MemoryTotal >= p.ModelMemory:
		return true, fmt.Sprintf("on the CPU, slowly, with %s of memory: %s", size(s.MemoryTotal), noGPU)
	case s.MemoryTotal == 0:
		return false, noGPU + ", and the memory is unknown"
	}
	return false, fmt.Sprintf("%s, and %s of memory (%s at least without a GPU)", noGPU, size(s.MemoryTotal),
		size(p.ModelMemory))
}

// usable says whether a local model runs on the GPU g, the machine having memory bytes, and why.
func (p Policy) usable(g GPU, memory uint64) (bool, string) {
	switch {
	case g.Unified:
		m := cmp.Or(g.Memory, memory)
		if m < p.ModelMemory {
			return false, fmt.Sprintf("the %s has %s of unified memory, %s at least", g.Name, size(m), size(p.ModelMemory))
		}
		return true, fmt.Sprintf("on the %s, through %s, with %s of unified memory", g.Name, g.Driver, size(m))
	case g.Vendor != "nvidia" && g.Vendor != "amd":
		return false, fmt.Sprintf("the %s GPU %s is not counted: only NVIDIA, AMD and Apple ones are", g.Vendor, g.Name)
	case g.Vendor == "nvidia" && g.Driver != "nvidia", g.Vendor == "amd" && g.Driver != "amdgpu":
		return false, fmt.Sprintf("the %s has no driver a model runs on (%s)", g.Name, cmp.Or(g.Driver, "none"))
	case g.Memory == 0:
		return false, fmt.Sprintf("the memory of the %s is unknown", g.Name)
	case g.Memory < p.ModelGPUMemory:
		return false, fmt.Sprintf("the %s has %s of its own memory, %s at least", g.Name, size(g.Memory),
			size(p.ModelGPUMemory))
	}
	driver := g.Driver
	if g.DriverVersion != "" {
		driver += " " + g.DriverVersion
	}
	return true, fmt.Sprintf("on the %s, with %s of its own memory, driver %s", g.Name, size(g.Memory), driver)
}

// size writes bytes in GiB, or MiB below one.
func size(b uint64) string {
	if b < GiB {
		return fmt.Sprintf("%d MiB", b>>20)
	}
	return fmt.Sprintf("%.1f GiB", float64(b)/GiB)
}

// Monitor reads the machine at most once a second, for the scheduler and the gates.
type Monitor struct {
	policy Policy
	read   func() (Snapshot, error)
	every  time.Duration

	mu      sync.Mutex
	last    Snapshot
	at      time.Time
	workers func() uint64
	peak    func() uint64
}

// NewMonitor is a monitor of this machine with the policy p. read, when not nil, replaces reading the machine: the
// tests simulate it.
func NewMonitor(p Policy, read func() (Snapshot, error)) *Monitor {
	if read == nil {
		read = Read
	}
	return &Monitor{policy: p, read: read, every: time.Second}
}

// Calm reads this machine as a Djinn under test sees it: its cores and memory, none of the memory taken, no load and
// no pressure. Its fake workers start whatever else the machine runs: other workers' builds and tests would hold them
// back past a test's wait (a macOS runner of the CI reads a load of 21 on 3 cores; this machine reached 42 on 16 while
// the e2e suite ran, W181). The pressure has its own tests (internal/machine, internal/gate).
func Calm() (Snapshot, error) {
	s, err := Read()
	return Snapshot{Cores: s.Cores, MemoryTotal: s.MemoryTotal, MemoryAvailable: s.MemoryTotal}, err
}

// SetWorkerMemory gives the resident memory of Djinn's running workers, in bytes, which each snapshot carries
// (Snapshot.WorkersResident): djinn up gives the harness's (harness.Harness.Resident). It must not call the monitor.
func (m *Monitor) SetWorkerMemory(resident func() uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.workers = resident
}

// SetWorkerPeak gives the typical measured peak memory of a worker, in bytes, 0 while none is measured: djinn up gives
// the harness's (harness.Harness.WorkerPeak). The slots weigh it in place of the notch's WorkerPeak, so that the
// scheduler, the load bar and djinn load get forecast a worker as its measures do. It must not call the monitor.
func (m *Monitor) SetWorkerPeak(peak func() uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.peak = peak
}

// peaks is the typical measured peak of a worker as Policy.Slots takes it: none while none is measured, and the
// notch's WorkerPeak holds.
func (m *Monitor) peaks() []uint64 {
	m.mu.Lock()
	peak := m.peak
	m.mu.Unlock()
	if peak == nil {
		return nil
	}
	if v := peak(); v > 0 {
		return []uint64{v}
	}
	return nil
}

// Snapshot is the machine, read at most a second ago, with the resident memory of Djinn's running workers read now. A
// reading that fails keeps what is known: the cores.
func (m *Monitor) Snapshot() Snapshot {
	s, workers := m.machine()
	if workers != nil {
		s.WorkersResident = workers()
	}
	return s
}

// machine is the machine, read at most a second ago, and the function giving the workers' resident memory.
func (m *Monitor) machine() (Snapshot, func() uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.at.IsZero() && time.Since(m.at) < m.every {
		return m.last, m.workers
	}
	var s Snapshot
	var err error
	if m.read != nil {
		s, err = m.read()
	}
	if m.read == nil || err != nil {
		s = Snapshot{Cores: runtime.NumCPU()}
	}
	s.OS, s.Arch = cmp.Or(s.OS, runtime.GOOS), cmp.Or(s.Arch, runtime.GOARCH)
	if s.Cores == 0 {
		s.Cores = runtime.NumCPU()
	}
	if s.Time.IsZero() {
		s.Time = time.Now()
	}
	m.last, m.at = s, time.Now()
	return s, m.workers
}

// Capacity is the most workers the machine runs at once and its rule, a worker forecast at its measured peak
// (SetWorkerPeak), and why it is under pressure ("" when it is not).
func (m *Monitor) Capacity() (slots int, rule, pressure string) {
	s := m.Snapshot()
	p := m.Policy()
	slots, rule = p.Slots(s, m.peaks()...)
	return slots, rule, p.Pressure(s)
}

// BarSlots is the most workers the notch n itself lets run now (Policy.BarSlots), djinn up --workers holding.
func (m *Monitor) BarSlots(n djinnv1.LoadNotch) int {
	p := NotchPolicy(n)
	p.Workers = m.Policy().Workers
	return p.BarSlots(m.Snapshot())
}

// NotchSlots is the most workers each manual notch lets run now, as the scheduler weighs them (Capacity): the load
// bar shows these, so that what it says a notch runs is what the scheduler lets run there (W577). djinn up --workers
// holds for every notch.
func (m *Monitor) NotchSlots() []NotchSlots {
	return notchSlots(m.Policy(), m.Snapshot(), m.peaks()...)
}

// notchSlots is what each manual notch lets run on the machine s, a worker at its measured peaks, the policy current's
// djinn up --workers holding.
func notchSlots(current Policy, s Snapshot, peaks ...uint64) []NotchSlots {
	out := make([]NotchSlots, 0, len(ManualNotches))
	for _, n := range ManualNotches {
		p := NotchPolicy(n)
		p.Workers, p.WorkerMemory = current.Workers, current.WorkerMemory
		slots, _ := p.Slots(s, peaks...)
		out = append(out, NotchSlots{Notch: n, Slots: slots})
	}
	return out
}

// Available is the memory available to new programs now that holds a worker back (Policy.WorkerRoom), in bytes; 0
// when unknown, and on macOS (Snapshot.ByPressure), where the pressure level holds the workers instead.
func (m *Monitor) Available() uint64 {
	s := m.Snapshot()
	if s.ByPressure() {
		return 0
	}
	return s.available()
}

// available is the memory available to new programs on the machine s, in bytes; 0 when unknown.
func (s Snapshot) available() uint64 {
	if s.MemoryTotal == 0 {
		return 0
	}
	return s.MemoryAvailable
}

// Total is the total memory of the machine in bytes; 0 when unknown.
func (m *Monitor) Total() uint64 {
	return m.Snapshot().MemoryTotal
}

// Pressure says why the machine is under pressure now, or "".
func (m *Monitor) Pressure() string { return m.Policy().Pressure(m.Snapshot()) }

// Policy is the monitor's policy.
func (m *Monitor) Policy() Policy {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.policy
}

// SetPolicy sets the monitor's policy.
func (m *Monitor) SetPolicy(p Policy) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.policy = p
}
