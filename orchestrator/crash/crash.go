// Package crash chooses WHERE in the op stream to crash the engine and
// invokes the chosen injector. Crash points are intentionally biased to
// durability barriers: B3 (Mohan et al., OSDI '18) found that most
// crash-consistency bugs reproduce within a few ops *of* a fsync-class
// call. Uniform-random timing is a much weaker signal.
package crash

import (
	"fmt"
	"math/rand"

	"github.com/crashkv/crashkv/orchestrator/engine"
	"github.com/crashkv/crashkv/orchestrator/workload"
)

// Mode is the family of crash injector to use.
type Mode string

const (
	ModeNone        Mode = "none"
	ModeProcessKill Mode = "process-kill"
	// ModeLazyFS is reserved for Tier 2; the orchestrator accepts the flag
	// but the implementation is stubbed in this build.
	ModeLazyFS Mode = "lazyfs"
)

// Schedule is the sequence of crash points the orchestrator will fire.
// Each entry is a 0-indexed op position; the injector fires AFTER the
// op at that index has been submitted.
type Schedule struct {
	Mode      Mode    `json:"mode"`
	Seed      int64   `json:"seed"`
	AfterIdx  []int   `json:"after_idx"`
}

// Plan picks crash points for the given workload. Strategy:
//   - For each barrier op (IsBarrier true), include the immediately-following
//     index (the "post-barrier" point — the most fertile zone for bugs).
//   - Add a deterministic-random sprinkle of additional points so the
//     non-barrier code paths get some coverage too.
//
// rateBarriers in (0,1]: fraction of barrier-following points to include.
// extraN: additional random points to add.
func Plan(ops []workload.Op, mode Mode, seed int64, rateBarriers float64, extraN int) Schedule {
	r := rand.New(rand.NewSource(seed))
	picked := map[int]struct{}{}

	for i, op := range ops {
		if !op.IsBarrier {
			continue
		}
		if i+1 >= len(ops) {
			continue
		}
		if r.Float64() <= rateBarriers {
			picked[i+1] = struct{}{}
		}
	}
	for k := 0; k < extraN && len(ops) > 0; k++ {
		picked[r.Intn(len(ops))] = struct{}{}
	}

	var idxs []int
	for k := range picked {
		idxs = append(idxs, k)
	}
	// Sorted, ascending, for determinism.
	sortInts(idxs)
	return Schedule{Mode: mode, Seed: seed, AfterIdx: idxs}
}

func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j-1] > a[j]; j-- {
			a[j-1], a[j] = a[j], a[j-1]
		}
	}
}

// Injector fires a crash on the engine. Returns whether anything was done.
type Injector interface {
	Fire(eng engine.Engine) error
}

// NewInjector constructs the injector for the given mode.
func NewInjector(mode Mode) (Injector, error) {
	switch mode {
	case ModeNone:
		return noopInjector{}, nil
	case ModeProcessKill:
		return processKillInjector{}, nil
	case ModeLazyFS:
		// Stubbed for Tier 1; see README "Future Work".
		return noopInjector{}, fmt.Errorf("lazyfs injector not implemented in this build")
	}
	return nil, fmt.Errorf("unknown crash mode: %s", mode)
}

type noopInjector struct{}

func (noopInjector) Fire(_ engine.Engine) error { return nil }

type processKillInjector struct{}

func (processKillInjector) Fire(eng engine.Engine) error {
	return eng.Kill()
}
