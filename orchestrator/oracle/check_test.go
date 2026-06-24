package oracle

import (
	"testing"

	"github.com/crashkv/crashkv/orchestrator/trace"
	"github.com/crashkv/crashkv/orchestrator/workload"
)

// buildSnapshot constructs a trace.Snapshot from a list of issued ops and
// a durability frontier. The per-key history's `Durable` flag is
// derived from the frontier the same way trace.Trace would derive it.
func buildSnapshot(ops []workload.Op, frontier uint64) trace.Snapshot {
	snap := trace.Snapshot{
		Ops:               ops,
		DurabilityFrontier: frontier,
		History:           map[string][]trace.Version{},
	}
	for _, op := range ops {
		if op.Seq > snap.HighestSeq {
			snap.HighestSeq = op.Seq
		}
		if op.Type == workload.OpPut || op.Type == workload.OpDelete {
			snap.History[op.Key] = append(snap.History[op.Key], trace.Version{
				Seq:     op.Seq,
				Type:    op.Type,
				Value:   op.Value,
				Durable: op.Seq <= frontier,
			})
		}
	}
	return snap
}

// ---------- legal cases ------------------------------------------------

// Recovered state matches the durable image exactly: legal under any model.
func TestLegal_RecoveredMatchesDurable(t *testing.T) {
	snap := buildSnapshot([]workload.Op{
		{Seq: 1, Type: workload.OpPut, Key: "a", Value: "1"},
		{Seq: 2, Type: workload.OpPut, Key: "b", Value: "2"},
	}, /*frontier=*/ 2)
	got := Recovered{"a": "1", "b": "2"}
	for _, m := range AllModels {
		rep := Check(snap, got, m)
		if !rep.Legal {
			t.Fatalf("%s: expected legal, got violations: %+v", m, rep.Violations)
		}
	}
}

// In-flight (seq > frontier) PUT may or may not have landed. Both outcomes
// are legal under every model.
func TestLegal_InFlightWriteAbsentOK(t *testing.T) {
	snap := buildSnapshot([]workload.Op{
		{Seq: 1, Type: workload.OpPut, Key: "a", Value: "1"},
		{Seq: 2, Type: workload.OpPut, Key: "b", Value: "2"},
	}, /*frontier=*/ 1)
	got := Recovered{"a": "1"} // b was in-flight; dropped is legal
	for _, m := range AllModels {
		rep := Check(snap, got, m)
		if !rep.Legal {
			t.Fatalf("%s: in-flight absence flagged: %+v", m, rep.Violations)
		}
	}
}

// In-flight PUT landed. Legal under every model.
func TestLegal_InFlightWritePresentOK(t *testing.T) {
	snap := buildSnapshot([]workload.Op{
		{Seq: 1, Type: workload.OpPut, Key: "a", Value: "1"},
		{Seq: 2, Type: workload.OpPut, Key: "b", Value: "2"},
	}, /*frontier=*/ 1)
	got := Recovered{"a": "1", "b": "2"}
	for _, m := range AllModels {
		rep := Check(snap, got, m)
		if !rep.Legal {
			t.Fatalf("%s: in-flight presence flagged: %+v", m, rep.Violations)
		}
	}
}

// Linearizable forbids stale-value-from-window: if 'b' has two in-flight
// PUTs, only the LATEST value is legal under linearizable.
func TestLegal_LinearizableLatestInFlightOnly(t *testing.T) {
	snap := buildSnapshot([]workload.Op{
		{Seq: 1, Type: workload.OpPut, Key: "b", Value: "v1"},
		{Seq: 2, Type: workload.OpPut, Key: "b", Value: "v2"},
	}, /*frontier=*/ 0)

	// Latest in-flight = "v2": legal under linearizable.
	if rep := Check(snap, Recovered{"b": "v2"}, ModelLinearizable); !rep.Legal {
		t.Fatalf("linearizable should accept latest in-flight: %+v", rep.Violations)
	}
	// Earlier in-flight = "v1": ILLEGAL under linearizable, legal under
	// weak-ordering and reorderable.
	repLin := Check(snap, Recovered{"b": "v1"}, ModelLinearizable)
	if repLin.Legal {
		t.Fatal("linearizable should reject earlier in-flight value")
	}
	for _, m := range []PersistenceModel{ModelWeakOrdering, ModelReorderable} {
		rep := Check(snap, Recovered{"b": "v1"}, m)
		if !rep.Legal {
			t.Fatalf("%s should accept earlier in-flight: %+v", m, rep.Violations)
		}
	}
}

// ---------- violation cases --------------------------------------------

// Lost durable update: durable PUT vanishes from recovered state.
func TestViolation_LostDurableUpdate(t *testing.T) {
	snap := buildSnapshot([]workload.Op{
		{Seq: 1, Type: workload.OpPut, Key: "a", Value: "1"},
	}, /*frontier=*/ 1)
	got := Recovered{} // 'a' missing
	for _, m := range AllModels {
		rep := Check(snap, got, m)
		if rep.Legal {
			t.Fatalf("%s: should have flagged lost durable update", m)
		}
		if rep.Violations[0].Kind != LostDurableUpdate {
			t.Fatalf("%s: wrong kind: %s", m, rep.Violations[0].Kind)
		}
	}
}

// Delete resurrection: durable DELETE, key reappears, no later in-flight PUT.
func TestViolation_DeleteResurrection(t *testing.T) {
	snap := buildSnapshot([]workload.Op{
		{Seq: 1, Type: workload.OpPut, Key: "a", Value: "1"},
		{Seq: 2, Type: workload.OpDelete, Key: "a"},
	}, /*frontier=*/ 2)
	got := Recovered{"a": "1"}
	for _, m := range AllModels {
		rep := Check(snap, got, m)
		if rep.Legal {
			t.Fatalf("%s: should have flagged delete-resurrection", m)
		}
		if rep.Violations[0].Kind != DeleteResurrection {
			t.Fatalf("%s: wrong kind: %s", m, rep.Violations[0].Kind)
		}
	}
}

// Stale read: durable PUT of newer value exists, recovered shows older value.
func TestViolation_StaleRead(t *testing.T) {
	snap := buildSnapshot([]workload.Op{
		{Seq: 1, Type: workload.OpPut, Key: "a", Value: "old"},
		{Seq: 2, Type: workload.OpPut, Key: "a", Value: "new"},
	}, /*frontier=*/ 2)
	got := Recovered{"a": "old"}
	for _, m := range AllModels {
		rep := Check(snap, got, m)
		if rep.Legal {
			t.Fatalf("%s: should have flagged stale read", m)
		}
		if rep.Violations[0].Kind != StaleRead {
			t.Fatalf("%s: wrong kind: %s (%+v)", m, rep.Violations[0].Kind, rep.Violations)
		}
	}
}

// Phantom key: recovered key was never written by any op.
func TestViolation_PhantomKey(t *testing.T) {
	snap := buildSnapshot([]workload.Op{
		{Seq: 1, Type: workload.OpPut, Key: "a", Value: "1"},
	}, /*frontier=*/ 1)
	got := Recovered{"a": "1", "phantom": "corruption"}
	for _, m := range AllModels {
		rep := Check(snap, got, m)
		if rep.Legal {
			t.Fatalf("%s: should have flagged phantom", m)
		}
		var sawPhantom bool
		for _, v := range rep.Violations {
			if v.Kind == PhantomKey && v.Key == "phantom" {
				sawPhantom = true
			}
		}
		if !sawPhantom {
			t.Fatalf("%s: no phantom violation found: %+v", m, rep.Violations)
		}
	}
}

// Phantom value: key was written but never with the recovered value.
func TestViolation_PhantomValue(t *testing.T) {
	snap := buildSnapshot([]workload.Op{
		{Seq: 1, Type: workload.OpPut, Key: "a", Value: "real"},
	}, /*frontier=*/ 1)
	got := Recovered{"a": "fabricated"}
	for _, m := range AllModels {
		rep := Check(snap, got, m)
		if rep.Legal {
			t.Fatalf("%s: should have flagged phantom value", m)
		}
		if rep.Violations[0].Kind != PhantomKey {
			t.Fatalf("%s: wrong kind: %s", m, rep.Violations[0].Kind)
		}
	}
}

// LostAckedOps counter is correct.
func TestLostAckedCounter(t *testing.T) {
	snap := buildSnapshot([]workload.Op{
		{Seq: 1, Type: workload.OpPut, Key: "a", Value: "1"},
		{Seq: 2, Type: workload.OpPut, Key: "b", Value: "2"},
	}, /*frontier=*/ 2)
	rep := Check(snap, Recovered{}, ModelLinearizable)
	if rep.LostAckedOps != 2 {
		t.Fatalf("LostAckedOps=%d want 2", rep.LostAckedOps)
	}
}

// Shrink reduces a 5-op failing workload to a 1-op minimal repro.
func TestShrinkMinimizes(t *testing.T) {
	full := []workload.Op{
		{Seq: 1, Type: workload.OpPut, Key: "x", Value: "noise1"},
		{Seq: 2, Type: workload.OpPut, Key: "a", Value: "kept", IsBarrier: true},
		{Seq: 3, Type: workload.OpPut, Key: "y", Value: "noise2"},
		{Seq: 4, Type: workload.OpGet, Key: "z"},
		{Seq: 5, Type: workload.OpPut, Key: "w", Value: "noise3"},
	}
	replay := func(ops []workload.Op) (trace.Snapshot, Recovered, error) {
		var frontier uint64
		for _, op := range ops {
			if op.IsBarrier {
				if op.Seq > frontier {
					frontier = op.Seq
				}
			}
		}
		// Replay: drop key "a" to simulate engine bug.
		return buildSnapshot(ops, frontier), Recovered{}, nil
	}
	target := Violation{Kind: LostDurableUpdate, Key: "a", Model: ModelLinearizable}
	minimal, err := Shrink(full, target, replay)
	if err != nil {
		t.Fatal(err)
	}
	if len(minimal) != 1 || minimal[0].Key != "a" || minimal[0].Type != workload.OpPut {
		t.Fatalf("shrink failed to minimize: %+v", minimal)
	}
}
