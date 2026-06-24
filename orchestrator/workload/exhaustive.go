package workload

import "fmt"

// ExhaustiveConfig drives B3-style bounded-exhaustive enumeration:
// every op sequence of length <= MaxOps over a tiny key space, starting
// from a fresh DB. Most published crash-consistency bugs reproduce in <=3 ops.
type ExhaustiveConfig struct {
	MaxOps      int      `yaml:"max_ops" json:"max_ops"`
	Keys        []string `yaml:"keys" json:"keys"`
	Values      []string `yaml:"values" json:"values"`
	IncludeSync bool     `yaml:"include_sync" json:"include_sync"`
	// SyncWrites: when true, every PUT/DELETE is treated as a barrier.
	SyncWrites bool `yaml:"sync_writes" json:"sync_writes"`
}

// Enumerate returns every well-formed op sequence of length <= cfg.MaxOps.
// Total count grows like (alphabet^MaxOps); keep MaxOps small (default 3)
// and the key/value alphabets small.
func Enumerate(cfg ExhaustiveConfig) ([][]Op, error) {
	if cfg.MaxOps <= 0 {
		return nil, fmt.Errorf("max_ops must be > 0")
	}
	if len(cfg.Keys) == 0 {
		cfg.Keys = []string{"a", "b"}
	}
	if len(cfg.Values) == 0 {
		cfg.Values = []string{"1", "2"}
	}
	atoms := buildAtoms(cfg)
	var all [][]Op
	for length := 1; length <= cfg.MaxOps; length++ {
		all = append(all, enumerateLen(atoms, length)...)
	}
	return all, nil
}

func buildAtoms(cfg ExhaustiveConfig) []Op {
	var atoms []Op
	for _, k := range cfg.Keys {
		for _, v := range cfg.Values {
			atoms = append(atoms, Op{Type: OpPut, Key: k, Value: v, IsBarrier: cfg.SyncWrites})
		}
		atoms = append(atoms, Op{Type: OpDelete, Key: k, IsBarrier: cfg.SyncWrites})
	}
	if cfg.IncludeSync {
		atoms = append(atoms, Op{Type: OpSync, IsBarrier: true})
	}
	return atoms
}

func enumerateLen(atoms []Op, length int) [][]Op {
	out := make([][]Op, 0)
	idx := make([]int, length)
	for {
		seq := make([]Op, length)
		for i := 0; i < length; i++ {
			op := atoms[idx[i]]
			op.Seq = uint64(i + 1)
			seq[i] = op
		}
		out = append(out, seq)
		// odometer increment
		i := length - 1
		for i >= 0 {
			idx[i]++
			if idx[i] < len(atoms) {
				break
			}
			idx[i] = 0
			i--
		}
		if i < 0 {
			return out
		}
	}
}
