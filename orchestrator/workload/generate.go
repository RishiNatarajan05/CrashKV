package workload

import (
	"fmt"
	"math"
	"math/rand"
)

// Generate produces the deterministic op stream described by cfg.
// Same cfg + seed => byte-identical []Op.
func Generate(cfg Config) ([]Op, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	r := rand.New(rand.NewSource(cfg.Seed))
	keyPicker := newKeyPicker(cfg, r)
	rP, wP, dP, _ := cfg.ratios()

	out := make([]Op, 0, cfg.OpCount)
	var seq uint64
	for i := 0; i < cfg.OpCount; i++ {
		seq++
		u := r.Float64()
		var op Op
		switch {
		case u < rP:
			op = Op{Seq: seq, Type: OpGet, Key: cfg.keyFor(keyPicker())}
		case u < rP+wP:
			op = Op{
				Seq:       seq,
				Type:      OpPut,
				Key:       cfg.keyFor(keyPicker()),
				Value:     deterministicValue(r, cfg.ValueSize),
				IsBarrier: cfg.SyncWrites,
			}
		case u < rP+wP+dP:
			op = Op{Seq: seq, Type: OpDelete, Key: cfg.keyFor(keyPicker()), IsBarrier: cfg.SyncWrites}
		default:
			op = Op{Seq: seq, Type: OpScan, Key: cfg.keyFor(keyPicker())}
		}
		out = append(out, op)
		if cfg.SyncEvery > 0 && (i+1)%cfg.SyncEvery == 0 {
			seq++
			out = append(out, Op{Seq: seq, Type: OpSync, IsBarrier: true})
		}
	}
	return out, nil
}

// keyFor renders an integer key id into a padded string key.
func (c *Config) keyFor(id int) string {
	s := fmt.Sprintf("k%0*d", c.KeySize-1, id)
	if len(s) > c.KeySize {
		s = s[:c.KeySize]
	}
	return s
}

func deterministicValue(r *rand.Rand, n int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(b)
}

func newKeyPicker(cfg Config, r *rand.Rand) func() int {
	if cfg.Distribution == DistZipfian {
		z := newZipf(cfg.KeySpace, cfg.ZipfianTheta)
		return func() int { return z.Next(r) }
	}
	return func() int { return r.Intn(cfg.KeySpace) }
}

// zipf is a simple zipfian distribution over [0, n) with skew theta.
// Implementation follows Gray et al. "Quickly Generating Billion-Record
// Synthetic Databases" (1994) — the same approach YCSB uses.
type zipf struct {
	n     int
	theta float64
	zeta  float64
	eta   float64
	alpha float64
}

func newZipf(n int, theta float64) *zipf {
	zN := zetaSum(n, theta)
	zeta2 := zetaSum(2, theta)
	alpha := 1.0 / (1.0 - theta)
	eta := (1.0 - math.Pow(2.0/float64(n), 1.0-theta)) / (1.0 - zeta2/zN)
	return &zipf{n: n, theta: theta, zeta: zN, eta: eta, alpha: alpha}
}

func zetaSum(n int, theta float64) float64 {
	s := 0.0
	for i := 1; i <= n; i++ {
		s += 1.0 / math.Pow(float64(i), theta)
	}
	return s
}

func (z *zipf) Next(r *rand.Rand) int {
	u := r.Float64()
	uz := u * z.zeta
	if uz < 1.0 {
		return 0
	}
	if uz < 1.0+math.Pow(0.5, z.theta) {
		return 1
	}
	idx := int(float64(z.n) * math.Pow(z.eta*u-z.eta+1.0, z.alpha))
	if idx < 0 {
		return 0
	}
	if idx >= z.n {
		return z.n - 1
	}
	return idx
}
