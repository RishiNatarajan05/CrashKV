// Package trace is the orchestrator's ground-truth record of what was issued
// to the engine and what the engine acknowledged as durable. It is the input
// to the correctness oracle.
//
// Two append-only streams are maintained per run:
//   - intent log:  every Op the orchestrator issued, in issue order.
//   - ack log:     every {seq, durable} ack the engine returned.
//
// From these streams the trace derives:
//   - the durability frontier: max seq for which the engine acked DURABLE
//     (this is the must-survive prefix on the issued side).
//   - the per-key version history: ordered list of (seq, op-type, value)
//     for every key ever touched. The oracle queries this to compute the
//     "last durable value" of K and the set of values K has ever held.
package trace

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/crashkv/crashkv/orchestrator/workload"
)

type ackRecord struct {
	Seq     uint64 `json:"seq"`
	Durable bool   `json:"durable"`
}

// Trace is the per-run intent + ack record. Safe for concurrent Append calls
// from the writer goroutine and the ack-reader goroutine.
type Trace struct {
	dir string

	mu          sync.Mutex
	intentFile  *os.File
	ackFile     *os.File
	intentBuf   *bufio.Writer
	ackBuf      *bufio.Writer
	ops         []workload.Op
	acks        map[uint64]bool // seq -> durable
	durableMax  uint64
	highestSeq  uint64
	history     map[string][]Version
	finalized   bool
}

// Version is one entry in the per-key history.
type Version struct {
	Seq     uint64           `json:"seq"`
	Type    workload.OpType  `json:"type"`
	Value   string           `json:"value,omitempty"`
	Durable bool             `json:"durable"`
}

// Open creates a Trace rooted at dir.
func Open(dir string) (*Trace, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	intent, err := os.Create(filepath.Join(dir, "intent.jsonl"))
	if err != nil {
		return nil, err
	}
	ack, err := os.Create(filepath.Join(dir, "acks.jsonl"))
	if err != nil {
		intent.Close()
		return nil, err
	}
	return &Trace{
		dir:        dir,
		intentFile: intent,
		ackFile:    ack,
		intentBuf:  bufio.NewWriter(intent),
		ackBuf:     bufio.NewWriter(ack),
		acks:       map[uint64]bool{},
		history:    map[string][]Version{},
	}, nil
}

// Issue records that the orchestrator is about to dispatch op.
// MUST be called before the op is sent to the engine driver.
func (t *Trace) Issue(op workload.Op) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	b, err := json.Marshal(op)
	if err != nil {
		return err
	}
	if _, err := t.intentBuf.Write(b); err != nil {
		return err
	}
	if err := t.intentBuf.WriteByte('\n'); err != nil {
		return err
	}
	if err := t.intentBuf.Flush(); err != nil {
		return err
	}
	if err := t.intentFile.Sync(); err != nil {
		return err
	}
	t.ops = append(t.ops, op)
	if op.Seq > t.highestSeq {
		t.highestSeq = op.Seq
	}
	if op.Type == workload.OpPut || op.Type == workload.OpDelete {
		t.history[op.Key] = append(t.history[op.Key], Version{
			Seq:   op.Seq,
			Type:  op.Type,
			Value: op.Value,
		})
	}
	return nil
}

// Ack records an engine ack. durable=true means the engine guarantees the
// op (and all prior barrier-covered ops) survive a crash.
func (t *Trace) Ack(seq uint64, durable bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	rec := ackRecord{Seq: seq, Durable: durable}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if _, err := t.ackBuf.Write(b); err != nil {
		return err
	}
	if err := t.ackBuf.WriteByte('\n'); err != nil {
		return err
	}
	if err := t.ackBuf.Flush(); err != nil {
		return err
	}
	if err := t.ackFile.Sync(); err != nil {
		return err
	}
	t.acks[seq] = durable
	if durable && seq > t.durableMax {
		t.durableMax = seq
		// Promote all earlier writes to durable in the per-key history:
		// a durable barrier covers everything issued before it.
		for k, vs := range t.history {
			for i := range vs {
				if vs[i].Seq <= seq {
					vs[i].Durable = true
				}
			}
			t.history[k] = vs
		}
	}
	return nil
}

// Close flushes and closes the underlying files. Safe to call multiple times.
func (t *Trace) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finalized {
		return nil
	}
	t.finalized = true
	var firstErr error
	for _, f := range []func() error{
		t.intentBuf.Flush, t.ackBuf.Flush,
		t.intentFile.Sync, t.ackFile.Sync,
		t.intentFile.Close, t.ackFile.Close,
	} {
		if err := f(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Snapshot is the read-only view the oracle consumes. It is taken AFTER the
// engine crashes (or AFTER a normal run) and reflects everything the trace
// observed before that point.
type Snapshot struct {
	Ops               []workload.Op
	DurabilityFrontier uint64
	HighestSeq         uint64
	History            map[string][]Version
}

// Snapshot returns a deep copy of the current trace state.
func (t *Trace) Snapshot() Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	ops := make([]workload.Op, len(t.ops))
	copy(ops, t.ops)
	hist := make(map[string][]Version, len(t.history))
	for k, vs := range t.history {
		cp := make([]Version, len(vs))
		copy(cp, vs)
		hist[k] = cp
	}
	return Snapshot{
		Ops:               ops,
		DurabilityFrontier: t.durableMax,
		HighestSeq:         t.highestSeq,
		History:            hist,
	}
}

// Load reconstructs a Snapshot from the on-disk intent + ack logs in dir.
// Used by `crashkv check` to re-run the oracle on a completed run.
func Load(dir string) (Snapshot, error) {
	ops, err := readIntent(filepath.Join(dir, "intent.jsonl"))
	if err != nil {
		return Snapshot{}, err
	}
	acks, err := readAcks(filepath.Join(dir, "acks.jsonl"))
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{Ops: ops, History: map[string][]Version{}}
	for _, op := range ops {
		if op.Seq > snap.HighestSeq {
			snap.HighestSeq = op.Seq
		}
		if op.Type == workload.OpPut || op.Type == workload.OpDelete {
			snap.History[op.Key] = append(snap.History[op.Key], Version{
				Seq: op.Seq, Type: op.Type, Value: op.Value,
			})
		}
	}
	for _, a := range acks {
		if a.Durable && a.Seq > snap.DurabilityFrontier {
			snap.DurabilityFrontier = a.Seq
		}
	}
	for k, vs := range snap.History {
		for i := range vs {
			if vs[i].Seq <= snap.DurabilityFrontier {
				vs[i].Durable = true
			}
		}
		snap.History[k] = vs
	}
	return snap, nil
}

func readIntent(p string) ([]workload.Op, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var ops []workload.Op
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var op workload.Op
		if err := json.Unmarshal(sc.Bytes(), &op); err != nil {
			return nil, fmt.Errorf("intent decode: %w", err)
		}
		ops = append(ops, op)
	}
	return ops, sc.Err()
}

func readAcks(p string) ([]ackRecord, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var acks []ackRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var a ackRecord
		if err := json.Unmarshal(sc.Bytes(), &a); err != nil {
			return nil, fmt.Errorf("ack decode: %w", err)
		}
		acks = append(acks, a)
	}
	return acks, sc.Err()
}

// LastDurableValue returns (value, present) for key k under snap's durability
// frontier. present=false means the last durable op on k was a DELETE or k
// has no durable history.
func (s Snapshot) LastDurableValue(k string) (string, bool) {
	vs := s.History[k]
	for i := len(vs) - 1; i >= 0; i-- {
		if !vs[i].Durable {
			continue
		}
		if vs[i].Type == workload.OpDelete {
			return "", false
		}
		return vs[i].Value, true
	}
	return "", false
}

// EverWrittenValues returns the set of values key k has ever held under any op
// in the trace (durable or not). Used by the oracle to distinguish phantom
// keys from in-flight writes that may or may not have landed.
func (s Snapshot) EverWrittenValues(k string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, v := range s.History[k] {
		if v.Type == workload.OpPut {
			out[v.Value] = struct{}{}
		}
	}
	return out
}
