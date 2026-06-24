package oracle

import (
	"github.com/crashkv/crashkv/orchestrator/trace"
	"github.com/crashkv/crashkv/orchestrator/workload"
)

// ReplayFunc executes a candidate op sequence and returns the resulting
// trace snapshot + recovered state for the same crash-injection schedule
// the original failing run used. Replays must be deterministic.
type ReplayFunc func(ops []workload.Op) (trace.Snapshot, Recovered, error)

// Shrink reduces a failing op sequence to a minimal subset that still
// reproduces the same violation kind on the same key under the same model.
//
// Strategy: delta-debugging style — repeatedly try removing one op at a
// time, accepting the shorter sequence whenever it still fails. This is
// O(n^2) in the workload length but the bounded-exhaustive workloads we
// target are tiny (<= ~10 ops), so this is fine.
func Shrink(ops []workload.Op, target Violation, replay ReplayFunc) ([]workload.Op, error) {
	current := append([]workload.Op(nil), ops...)
	for changed := true; changed; {
		changed = false
		for i := 0; i < len(current); i++ {
			candidate := removeAt(current, i)
			if len(candidate) == 0 {
				continue
			}
			renumber(candidate)
			snap, got, err := replay(candidate)
			if err != nil {
				continue
			}
			rep := Check(snap, got, target.Model)
			if reportContains(rep, target) {
				current = candidate
				changed = true
				break
			}
		}
	}
	return current, nil
}

func removeAt(ops []workload.Op, idx int) []workload.Op {
	out := make([]workload.Op, 0, len(ops)-1)
	out = append(out, ops[:idx]...)
	out = append(out, ops[idx+1:]...)
	return out
}

func renumber(ops []workload.Op) {
	for i := range ops {
		ops[i].Seq = uint64(i + 1)
	}
}

func reportContains(r Report, target Violation) bool {
	for _, v := range r.Violations {
		if v.Kind == target.Kind && v.Key == target.Key {
			return true
		}
	}
	return false
}
