package engine

import (
	"testing"

	"github.com/crashkv/crashkv/orchestrator/workload"
)

// TestMockDurability_SyncWrites: with sync_writes=true every PUT is durable
// and survives a Kill.
func TestMockDurability_SyncWrites(t *testing.T) {
	m := NewMock(DurabilityConfig{
		Engine: "mock", WALEnabled: true, SyncWrites: true,
	})
	_ = m.Submit(workload.Op{Seq: 1, Type: workload.OpPut, Key: "a", Value: "1", IsBarrier: true})
	_ = m.Submit(workload.Op{Seq: 2, Type: workload.OpPut, Key: "b", Value: "2", IsBarrier: true})
	drainAcks(m.Acks(), 2)
	if err := m.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := m.Restart(); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Read()
	if got["a"] != "1" || got["b"] != "2" {
		t.Fatalf("recovered=%v", got)
	}
}

// TestMockDurability_NoSync: with sync_writes=false un-barriered PUTs do
// NOT survive a kill (they were buffered).
func TestMockDurability_NoSync(t *testing.T) {
	m := NewMock(DurabilityConfig{
		Engine: "mock", WALEnabled: true, SyncWrites: false,
	})
	_ = m.Submit(workload.Op{Seq: 1, Type: workload.OpPut, Key: "a", Value: "1"})
	_ = m.Submit(workload.Op{Seq: 2, Type: workload.OpPut, Key: "b", Value: "2"})
	drainAcks(m.Acks(), 2)
	if err := m.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := m.Restart(); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Read()
	if len(got) != 0 {
		t.Fatalf("expected empty recovery, got %v", got)
	}
}

// TestMockDurability_SyncBarrier: explicit SYNC promotes buffered writes
// to durable; everything after the last SYNC is at risk on a kill.
func TestMockDurability_SyncBarrier(t *testing.T) {
	m := NewMock(DurabilityConfig{Engine: "mock", WALEnabled: true})
	_ = m.Submit(workload.Op{Seq: 1, Type: workload.OpPut, Key: "a", Value: "1"})
	_ = m.Submit(workload.Op{Seq: 2, Type: workload.OpSync, IsBarrier: true})
	_ = m.Submit(workload.Op{Seq: 3, Type: workload.OpPut, Key: "b", Value: "2"})
	drainAcks(m.Acks(), 3)
	_ = m.Kill()
	_ = m.Restart()
	got, _ := m.Read()
	if got["a"] != "1" {
		t.Fatalf("durable 'a' should survive: got=%v", got)
	}
	if _, ok := got["b"]; ok {
		t.Fatalf("post-sync 'b' should be lost: got=%v", got)
	}
}

func drainAcks(ch <-chan AckEvent, n int) {
	for i := 0; i < n; i++ {
		<-ch
	}
}
