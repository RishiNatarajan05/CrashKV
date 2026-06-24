package oracle

// ViolationKind is the closed taxonomy the oracle reports.
type ViolationKind string

const (
	// LostDurableUpdate: a key K had a durably-acked PUT(K=v) at seq s, but
	// the recovered state shows either an older value or no value for K
	// and no later durable op explains the discrepancy.
	LostDurableUpdate ViolationKind = "lost-durable-update"

	// DeleteResurrection: a key K had a durably-acked DELETE at seq s, no
	// later op resurrected it durably, but the recovered state has K.
	DeleteResurrection ViolationKind = "delete-resurrection"

	// StaleRead: K is present in recovered state with value v_old, but a
	// later durable PUT(K=v_new) was acked before crash and no
	// later durable op explains v_old.
	StaleRead ViolationKind = "stale-read"

	// PhantomKey: K is present in recovered state but no issued op in the
	// intent trace ever wrote K (true corruption), OR K's recovered value
	// was never written by any op (any model rejects this), OR K's
	// presence violates ordering under the active model.
	PhantomKey ViolationKind = "phantom-key"
)

// Violation is one detected legality break.
type Violation struct {
	Kind          ViolationKind    `json:"kind"`
	Key           string           `json:"key"`
	Model         PersistenceModel `json:"model"`
	ExpectedValue string           `json:"expected_value,omitempty"`
	ExpectedAbsent bool            `json:"expected_absent,omitempty"`
	GotValue      string           `json:"got_value,omitempty"`
	GotAbsent     bool             `json:"got_absent,omitempty"`
	DurableSeq    uint64           `json:"durable_seq,omitempty"`
	Detail        string           `json:"detail,omitempty"`
}

// Report is the oracle's verdict for one (snapshot, recovered, model) check.
//
// Two loss counters are reported separately. They answer different questions:
//
//   LostAckedOps          — oracle-level: number of *durably* acked ops the
//                           recovered state contradicts. Always 0 under a
//                           well-behaved engine + persistence model.
//                           This is the "did the engine break its contract"
//                           number.
//
//   AckedOpsMissing       — application-level: number of writes the engine
//                           acked (DURABLE or not) whose effect did NOT
//                           survive the crash. Under sync=false / WAL-off
//                           configs this is by-design nonzero: the engine
//                           never promised durability, but the application
//                           treated the ack as success. This is the headline
//                           "silent data loss" number.
type Report struct {
	Model      PersistenceModel `json:"model"`
	Legal      bool             `json:"legal"`
	Violations []Violation      `json:"violations,omitempty"`
	// Stats for the run-level summary / sweep CSV.
	DurabilityFrontier uint64 `json:"durability_frontier"`
	HighestSeq         uint64 `json:"highest_seq"`
	InFlightCount      int    `json:"in_flight_count"`
	LostAckedOps       int    `json:"lost_acked_ops"`
	AckedOpsMissing    int    `json:"acked_ops_missing"`
}
