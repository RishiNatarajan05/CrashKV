package engine

import (
	"sort"
	"sync"

	"github.com/crashkv/crashkv/orchestrator/oracle"
	"github.com/crashkv/crashkv/orchestrator/workload"
)

// Mock is an in-process engine used by unit tests and by hosts without a
// real RocksDB build. It implements the durability semantics of the
// configured DurabilityConfig faithfully enough for the oracle to work:
//
//   - Non-durable PUT/DELETE goes to an in-memory "WAL buffer".
//   - SYNC (or a sync=true write) flushes the buffer to a "persistent"
//     map and emits DURABLE acks for every covered seq.
//   - Kill() drops the unflushed buffer (simulating power loss).
//   - Restart() makes the persistent map readable as the recovered state.
//
// Mock does NOT model engine bugs, so a Mock run should always pass the
// oracle. Its purpose is to exercise the harness end-to-end.
type Mock struct {
	cfg DurabilityConfig

	mu         sync.Mutex
	persistent map[string]string
	buffer     []workload.Op
	pending    []uint64 // seqs awaiting a durability barrier
	acks       chan AckEvent
	killed     bool
	closed     bool
}

func NewMock(cfg DurabilityConfig) *Mock {
	return &Mock{
		cfg:        cfg,
		persistent: map[string]string{},
		acks:       make(chan AckEvent, 1024),
	}
}

func (m *Mock) Config() DurabilityConfig { return m.cfg }
func (m *Mock) Acks() <-chan AckEvent    { return m.acks }

func (m *Mock) Submit(op workload.Op) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.killed || m.closed {
		return nil
	}
	switch op.Type {
	case workload.OpPut, workload.OpDelete:
		m.buffer = append(m.buffer, op)
		m.pending = append(m.pending, op.Seq)
		durable := m.cfg.SyncWrites || op.IsBarrier
		if durable {
			m.flushLocked()
		} else {
			m.acks <- AckEvent{Seq: op.Seq, Durable: false}
		}
	case workload.OpSync:
		m.flushLocked()
		m.acks <- AckEvent{Seq: op.Seq, Durable: true}
	case workload.OpGet, workload.OpScan:
		m.acks <- AckEvent{Seq: op.Seq, Durable: false}
	}
	return nil
}

func (m *Mock) flushLocked() {
	for _, op := range m.buffer {
		switch op.Type {
		case workload.OpPut:
			m.persistent[op.Key] = op.Value
		case workload.OpDelete:
			delete(m.persistent, op.Key)
		}
	}
	m.buffer = m.buffer[:0]
	for _, seq := range m.pending {
		m.acks <- AckEvent{Seq: seq, Durable: true}
	}
	m.pending = m.pending[:0]
}

func (m *Mock) Kill() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.killed {
		return nil
	}
	m.killed = true
	// Drop the unflushed buffer; simulate power loss.
	m.buffer = nil
	m.pending = nil
	if !m.closed {
		close(m.acks)
		m.closed = true
	}
	return nil
}

func (m *Mock) Wait() error { return nil }

func (m *Mock) Restart() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.killed = false
	m.buffer = nil
	m.pending = nil
	m.acks = make(chan AckEvent, 1024)
	m.closed = false
	return nil
}

func (m *Mock) Read() (oracle.Recovered, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(oracle.Recovered, len(m.persistent))
	for k, v := range m.persistent {
		out[k] = v
	}
	return out, nil
}

// Keys returns sorted keys in the persistent map. Helper for tests.
func (m *Mock) Keys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]string, 0, len(m.persistent))
	for k := range m.persistent {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
