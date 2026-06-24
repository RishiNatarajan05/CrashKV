package workload

import (
	"fmt"
)

// Distribution names a key-selection distribution.
type Distribution string

const (
	DistUniform Distribution = "uniform"
	DistZipfian Distribution = "zipfian"
)

// Mix names an op-type mix preset.
type Mix string

const (
	MixReadHeavy  Mix = "read-heavy"
	MixWriteHeavy Mix = "write-heavy"
	MixMixed      Mix = "mixed"
)

// Config controls deterministic random/zipfian workload generation.
//
// Determinism guarantee: same Config + same Seed => byte-identical op stream.
type Config struct {
	Seed         int64        `yaml:"seed" json:"seed"`
	OpCount      int          `yaml:"op_count" json:"op_count"`
	KeySpace     int          `yaml:"key_space" json:"key_space"`
	KeySize      int          `yaml:"key_size" json:"key_size"`
	ValueSize    int          `yaml:"value_size" json:"value_size"`
	Distribution Distribution `yaml:"distribution" json:"distribution"`
	ZipfianTheta float64      `yaml:"zipfian_theta" json:"zipfian_theta"`
	Mix          Mix          `yaml:"mix" json:"mix"`
	// SyncEvery emits an explicit SYNC barrier every N ops (0 = never).
	SyncEvery int `yaml:"sync_every" json:"sync_every"`
	// SyncWrites marks every PUT/DELETE as a barrier (sync=true semantics).
	SyncWrites bool `yaml:"sync_writes" json:"sync_writes"`
}

// Validate fills in defaults and rejects nonsense.
func (c *Config) Validate() error {
	if c.OpCount <= 0 {
		return fmt.Errorf("op_count must be > 0")
	}
	if c.KeySpace <= 0 {
		return fmt.Errorf("key_space must be > 0")
	}
	if c.KeySize <= 0 {
		c.KeySize = 16
	}
	if c.ValueSize <= 0 {
		c.ValueSize = 64
	}
	if c.Distribution == "" {
		c.Distribution = DistUniform
	}
	if c.Distribution == DistZipfian && c.ZipfianTheta <= 0 {
		c.ZipfianTheta = 0.99
	}
	if c.Mix == "" {
		c.Mix = MixMixed
	}
	return nil
}

// ratios returns (readP, writeP, deleteP, scanP) summing to 1.
func (c *Config) ratios() (float64, float64, float64, float64) {
	switch c.Mix {
	case MixReadHeavy:
		return 0.95, 0.04, 0.005, 0.005
	case MixWriteHeavy:
		return 0.05, 0.90, 0.045, 0.005
	default:
		return 0.49, 0.45, 0.05, 0.01
	}
}
