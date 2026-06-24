// Package oracle decides whether a recovered DB state is legal given an
// intent trace, a durability frontier, and a persistence model.
//
// This is the central contribution of CrashKV: a naive harness checks
// "recovered state == one expected state" (exact match) and produces both
// false positives (flagging legal in-flight outcomes) and false negatives
// (when the engine happens to land in *an* expected state but violated
// ordering). The oracle here treats correctness as "membership in a *set*
// of legal states under a parameterized persistence model" — the framing
// inherited from ALICE (Pillai et al., OSDI '14) and B3/CrashMonkey
// (Mohan et al., OSDI '18).
package oracle

// PersistenceModel parameterizes how aggressively writes may be reordered
// or partially persisted across the crash boundary. Each model defines a
// different "set of legal recovered states" for the same intent trace.
type PersistenceModel string

const (
	// ModelLinearizable: prefix-closed durability. Strongest model. Any
	// durably acked op is reflected, in order, in the recovered state.
	// In-flight (not yet acked durable) ops may or may not be reflected,
	// but their relative ordering must be respected.
	ModelLinearizable PersistenceModel = "linearizable"

	// ModelWeakOrdering: ops in the may-survive window may be reordered
	// within the window, but per-key happens-before is preserved and
	// each op's effect is atomic.
	ModelWeakOrdering PersistenceModel = "weak-ordering"

	// ModelReorderable: ALICE's default APM. Any un-barriered writes may
	// be reordered, dropped, or partially persisted; only writes covered
	// by a durability barrier are guaranteed to survive in order.
	ModelReorderable PersistenceModel = "reorderable"
)

// AllModels enumerates the models the oracle understands. CLI sweeps run
// the same trace against each and report which model best explains the
// recovered state.
var AllModels = []PersistenceModel{
	ModelLinearizable, ModelWeakOrdering, ModelReorderable,
}
