// Package engine abstracts the "victim" key-value store under test.
//
// The default implementation is Subprocess: it spawns the C++ engine-driver
// binary and talks the line protocol over stdin/stdout/stderr. A Mock
// implementation simulates an engine in-process for unit tests and for
// development on hosts without RocksDB/LevelDB available.
package engine

import (
	"github.com/crashkv/crashkv/orchestrator/oracle"
	"github.com/crashkv/crashkv/orchestrator/workload"
)

// DurabilityConfig is the engine configuration the orchestrator pins for
// a run. The C++ driver reads it at startup and adapts its write path.
type DurabilityConfig struct {
	Engine          string `yaml:"engine" json:"engine"` // rocksdb | leveldb
	WALEnabled      bool   `yaml:"wal_enabled" json:"wal_enabled"`
	SyncWrites      bool   `yaml:"sync_writes" json:"sync_writes"`
	ManualWALFlush  bool   `yaml:"manual_wal_flush" json:"manual_wal_flush"`
	DataDir         string `yaml:"data_dir" json:"data_dir"`
}

// AckEvent is one line emitted by the driver's ack stream.
type AckEvent struct {
	Seq     uint64
	Durable bool
}

// Engine is the orchestrator's handle to a running engine-driver process
// (or in-process mock).
type Engine interface {
	// Submit dispatches an op. Returns immediately; the orchestrator reads
	// the ack asynchronously via Acks().
	Submit(op workload.Op) error
	// Acks is the channel of completed-op acks. Closed when the engine exits.
	Acks() <-chan AckEvent
	// Kill SIGKILLs the process. No-op for mock.
	Kill() error
	// Wait blocks until the process exits.
	Wait() error
	// Restart cold-restarts the engine on the same data dir. Used after a
	// crash to read the recovered state.
	Restart() error
	// Read returns the current key->value image. Used after restart to feed
	// the oracle. Implementations SHOULD use a full scan.
	Read() (oracle.Recovered, error)
	// Config returns the active durability config.
	Config() DurabilityConfig
}
