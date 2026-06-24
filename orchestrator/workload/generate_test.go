package workload

import (
	"reflect"
	"testing"
)

// TestGenerateDeterminism: byte-identical op stream for identical (cfg, seed).
func TestGenerateDeterminism(t *testing.T) {
	cfg := Config{
		Seed: 1234, OpCount: 500, KeySpace: 64,
		KeySize: 8, ValueSize: 16,
		Distribution: DistZipfian, ZipfianTheta: 0.99,
		Mix: MixMixed, SyncEvery: 25, SyncWrites: false,
	}
	a, err := Generate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Generate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("non-deterministic generation: same seed produced different streams")
	}
}

// TestZipfianSkew: top key gets a disproportionate share of accesses at
// theta=0.99 across many ops.
func TestZipfianSkew(t *testing.T) {
	cfg := Config{
		Seed: 7, OpCount: 5000, KeySpace: 100,
		KeySize: 8, ValueSize: 8,
		Distribution: DistZipfian, ZipfianTheta: 0.99,
		Mix: MixMixed,
	}
	ops, err := Generate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, op := range ops {
		if op.Key != "" {
			counts[op.Key]++
		}
	}
	var topKey string
	topN := 0
	for k, n := range counts {
		if n > topN {
			topN = n
			topKey = k
		}
	}
	expectedUniform := len(ops) / 100
	if topN < 3*expectedUniform {
		t.Fatalf("zipfian top key %s hit only %d times (expected >> %d uniform)", topKey, topN, expectedUniform)
	}
}

// TestExhaustiveEnumerationCount: bounded-exhaustive is the B3 mode.
// For maxOps=2, keys={a}, values={1}, atoms = {PUT a 1, DELETE a, SYNC}
// (we include SYNC), so sequences = 3 + 3*3 = 12.
func TestExhaustiveEnumerationCount(t *testing.T) {
	got, err := Enumerate(ExhaustiveConfig{
		MaxOps: 2, Keys: []string{"a"}, Values: []string{"1"}, IncludeSync: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := 3 + 9
	if len(got) != want {
		t.Fatalf("len(enumerate)=%d want %d", len(got), want)
	}
}

// TestOpRoundtrip: Encode/Decode is symmetric, including values with whitespace.
func TestOpRoundtrip(t *testing.T) {
	cases := []Op{
		{Seq: 1, Type: OpPut, Key: "k1", Value: "hello world\nwith newline"},
		{Seq: 2, Type: OpDelete, Key: "k2"},
		{Seq: 3, Type: OpSync, IsBarrier: true},
		{Seq: 4, Type: OpGet, Key: "k3"},
		{Seq: 5, Type: OpScan, Key: "k0"},
	}
	for _, op := range cases {
		got, err := Decode(op.Encode())
		if err != nil {
			t.Fatalf("decode(%q): %v", op.Encode(), err)
		}
		op.IsBarrier = false // not on the wire
		if got != op {
			t.Fatalf("roundtrip mismatch: encoded=%q decoded=%+v want=%+v", op.Encode(), got, op)
		}
	}
}
