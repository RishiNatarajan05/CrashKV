package oracle

import (
	"fmt"
	"sort"

	"github.com/crashkv/crashkv/orchestrator/trace"
	"github.com/crashkv/crashkv/orchestrator/workload"
)

// Recovered is the key->value image read out of the engine after restart.
// Absence from the map means the engine reported "not found" for that key.
type Recovered map[string]string

// Check returns the oracle's verdict on whether `got` is a legal recovered
// state for the given intent trace `snap` under persistence model `model`.
//
// Algorithm:
//
//  1. Build the must-survive set: for each key K, last-durable value or
//     "durably-absent" (last durable op was DELETE).
//  2. For each key in the must-survive set, check `got` reflects it.
//     A miss is a lost-durable-update, delete-resurrection, or stale-read
//     depending on what we see.
//  3. For each key in `got` not covered by the must-survive set, check that
//     SOME op in the may-survive window plausibly wrote that value, under
//     the active model's ordering rules. Otherwise it's a phantom-key.
//  4. Return a Report with full violation list and counters.
func Check(snap trace.Snapshot, got Recovered, model PersistenceModel) Report {
	rep := Report{
		Model:              model,
		Legal:              true,
		DurabilityFrontier: snap.DurabilityFrontier,
		HighestSeq:         snap.HighestSeq,
	}
	// Count in-flight ops (issued but past the durability frontier).
	for _, op := range snap.Ops {
		if op.Seq > snap.DurabilityFrontier &&
			(op.Type == workload.OpPut || op.Type == workload.OpDelete) {
			rep.InFlightCount++
		}
	}

	// Sorted keys for deterministic violation order in reports.
	allKeys := make([]string, 0, len(snap.History))
	for k := range snap.History {
		allKeys = append(allKeys, k)
	}
	for k := range got {
		if _, seen := snap.History[k]; !seen {
			allKeys = append(allKeys, k)
		}
	}
	sort.Strings(allKeys)

	for _, k := range allKeys {
		checkKey(k, snap, got, model, &rep)
	}

	rep.AckedOpsMissing = countAckedMissing(snap, got)

	if len(rep.Violations) > 0 {
		rep.Legal = false
	}
	return rep
}

// countAckedMissing counts issued PUT/DELETE ops whose effect is NOT
// reflected in the recovered state, regardless of durability. This is the
// "ack but did not survive" number that the durability sweep finding
// reports. It is per-key, not per-op: if PUT(k=v1) and PUT(k=v2) both
// fail to land, that's 1 lost key, not 2 (the application would have
// observed the latest write as the canonical value).
func countAckedMissing(snap trace.Snapshot, got Recovered) int {
	missing := 0
	for k, history := range snap.History {
		latest := lastIssued(history)
		if latest.Seq == 0 {
			continue
		}
		switch latest.Type {
		case workload.OpPut:
			if v, ok := got[k]; !ok || v != latest.Value {
				missing++
			}
		case workload.OpDelete:
			if _, ok := got[k]; ok {
				missing++
			}
		}
	}
	return missing
}

func lastIssued(history []trace.Version) trace.Version {
	if len(history) == 0 {
		return trace.Version{}
	}
	return history[len(history)-1]
}

func checkKey(k string, snap trace.Snapshot, got Recovered, model PersistenceModel, rep *Report) {
	gotVal, gotPresent := got[k]
	history := snap.History[k]

	durableVal, durablePresent, lastDurableSeq := lastDurable(history)
	hasDurableEvent := lastDurableSeq != 0

	// Step 1: must-survive enforcement.
	if hasDurableEvent {
		switch {
		case durablePresent && !gotPresent:
			// Durable PUT lost OR a non-durable later DELETE replayed past
			// the frontier. Either way: under any model, durable PUT must
			// survive if no later durable op overwrote it.
			rep.Violations = append(rep.Violations, Violation{
				Kind:          LostDurableUpdate,
				Key:           k,
				Model:         model,
				ExpectedValue: durableVal,
				GotAbsent:     true,
				DurableSeq:    lastDurableSeq,
				Detail:        "durable PUT not reflected in recovered state",
			})
			rep.LostAckedOps++
			return
		case durablePresent && gotPresent && gotVal != durableVal:
			// Could be: (a) a later in-flight PUT landed (legal), or
			// (b) stale read of an earlier durable value (illegal), or
			// (c) phantom value never written by any op (illegal).
			if !explainedByInFlight(k, gotVal, lastDurableSeq, snap, model) {
				if everWritten(k, gotVal, snap) {
					rep.Violations = append(rep.Violations, Violation{
						Kind:          StaleRead,
						Key:           k,
						Model:         model,
						ExpectedValue: durableVal,
						GotValue:      gotVal,
						DurableSeq:    lastDurableSeq,
						Detail:        "recovered value is an older write; no later in-flight op explains it",
					})
				} else {
					rep.Violations = append(rep.Violations, Violation{
						Kind:       PhantomKey,
						Key:        k,
						Model:      model,
						GotValue:   gotVal,
						DurableSeq: lastDurableSeq,
						Detail:     "recovered value was never written by any issued op",
					})
				}
				rep.LostAckedOps++
				return
			}
		case !durablePresent && gotPresent:
			// Last durable op was DELETE. A reappearance must be explained
			// by a later in-flight PUT.
			if !explainedByInFlight(k, gotVal, lastDurableSeq, snap, model) {
				rep.Violations = append(rep.Violations, Violation{
					Kind:          DeleteResurrection,
					Key:           k,
					Model:         model,
					ExpectedAbsent: true,
					GotValue:      gotVal,
					DurableSeq:    lastDurableSeq,
					Detail:        "key durably deleted; no later in-flight PUT explains its reappearance",
				})
				rep.LostAckedOps++
				return
			}
		}
	}

	// Step 2: phantom check for keys with no durable history (or whose
	// recovered value already cleared step 1).
	if gotPresent && !hasDurableEvent {
		if !everWritten(k, gotVal, snap) {
			rep.Violations = append(rep.Violations, Violation{
				Kind:     PhantomKey,
				Key:      k,
				Model:    model,
				GotValue: gotVal,
				Detail:   "recovered key/value pair was never written by any issued op",
			})
			return
		}
		if !explainedByInFlight(k, gotVal, 0, snap, model) {
			rep.Violations = append(rep.Violations, Violation{
				Kind:     PhantomKey,
				Key:      k,
				Model:    model,
				GotValue: gotVal,
				Detail:   fmt.Sprintf("recovered value not legal under %s", model),
			})
		}
	}
}

// lastDurable returns (value, present, seq) for the most recent durable op
// on key k. seq=0 means no durable history.
func lastDurable(history []trace.Version) (string, bool, uint64) {
	for i := len(history) - 1; i >= 0; i-- {
		if !history[i].Durable {
			continue
		}
		if history[i].Type == workload.OpDelete {
			return "", false, history[i].Seq
		}
		return history[i].Value, true, history[i].Seq
	}
	return "", false, 0
}

// everWritten reports whether v was ever issued as a PUT on k.
func everWritten(k, v string, snap trace.Snapshot) bool {
	for _, ver := range snap.History[k] {
		if ver.Type == workload.OpPut && ver.Value == v {
			return true
		}
	}
	return false
}

// explainedByInFlight tests whether the recovered value gotVal for key k is
// consistent with SOME op in the may-survive window past sinceSeq, under the
// active persistence model.
//
//   - linearizable: gotVal must be the value of the LATEST in-flight PUT on k,
//     or k must be in the state produced by the latest in-flight op on k.
//   - weak-ordering: ANY in-flight PUT on k (after sinceSeq) is plausible,
//     since the window may reorder.
//   - reorderable: same as weak-ordering for membership; ordering across keys
//     is fully unconstrained.
func explainedByInFlight(k, gotVal string, sinceSeq uint64, snap trace.Snapshot, model PersistenceModel) bool {
	history := snap.History[k]
	// Collect in-flight ops on k strictly after sinceSeq.
	var window []trace.Version
	for _, v := range history {
		if v.Durable {
			continue
		}
		if v.Seq > sinceSeq {
			window = append(window, v)
		}
	}
	if len(window) == 0 {
		return false
	}
	switch model {
	case ModelLinearizable:
		last := window[len(window)-1]
		if last.Type == workload.OpDelete {
			// gotVal should not be present at all under linearizable.
			return false
		}
		return last.Value == gotVal
	case ModelWeakOrdering, ModelReorderable:
		for _, v := range window {
			if v.Type == workload.OpPut && v.Value == gotVal {
				return true
			}
		}
		return false
	}
	return false
}
