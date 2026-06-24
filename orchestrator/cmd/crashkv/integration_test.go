package main

import (
	"path/filepath"
	"testing"

	"github.com/crashkv/crashkv/orchestrator/crash"
	"github.com/crashkv/crashkv/orchestrator/engine"
	"github.com/crashkv/crashkv/orchestrator/oracle"
	"github.com/crashkv/crashkv/orchestrator/workload"
)

// TestE2EIntegration: full run on the mock engine under sync=true with
// process-kill injection. Asserts zero violations across all models.
// This is the test wired up to `make integration` in CI.
func TestE2EIntegration(t *testing.T) {
	tmp := t.TempDir()
	rc := RunConfig{
		RunID:  "integration-test",
		RunDir: filepath.Join(tmp, "run"),
		WorkloadLabel: "integration",
		Workload: workload.Config{
			Seed: 1, OpCount: 150, KeySpace: 32,
			KeySize: 8, ValueSize: 16,
			Distribution: workload.DistUniform,
			Mix:          workload.MixMixed,
			SyncEvery:    25, SyncWrites: true,
		},
		Engine: engine.DurabilityConfig{
			Engine: "mock", WALEnabled: true, SyncWrites: true,
			DataDir: filepath.Join(tmp, "data"),
		},
		CrashMode:        crash.ModeProcessKill,
		CrashSeed:        42,
		CrashBarrierRate: 0.05,
		UseMockEngine:    true,
		Version:          "test",
	}
	res, err := Run(rc)
	if err != nil {
		t.Fatal(err)
	}
	for _, rep := range res.OracleReps {
		if !rep.Legal {
			t.Fatalf("model %s flagged violations: %+v", rep.Model, rep.Violations)
		}
		if rep.LostAckedOps != 0 {
			t.Fatalf("model %s lost %d acked ops under sync=true", rep.Model, rep.LostAckedOps)
		}
	}
	// Sanity: sync=true must produce zero AckedOpsMissing too — every
	// PUT/DELETE was a barrier, so the durability frontier covers them all.
	for _, rep := range res.OracleReps {
		if rep.AckedOpsMissing != 0 {
			t.Fatalf("model %s: %d acked ops missing under sync=true (should be 0)",
				rep.Model, rep.AckedOpsMissing)
		}
	}
	// At least one model must have run.
	if len(res.OracleReps) != len(oracle.AllModels) {
		t.Fatalf("expected %d oracle reports, got %d", len(oracle.AllModels), len(res.OracleReps))
	}
}
