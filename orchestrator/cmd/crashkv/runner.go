package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/crashkv/crashkv/orchestrator/bench"
	"github.com/crashkv/crashkv/orchestrator/crash"
	"github.com/crashkv/crashkv/orchestrator/engine"
	"github.com/crashkv/crashkv/orchestrator/manifest"
	"github.com/crashkv/crashkv/orchestrator/oracle"
	"github.com/crashkv/crashkv/orchestrator/report"
	"github.com/crashkv/crashkv/orchestrator/trace"
	"github.com/crashkv/crashkv/orchestrator/workload"
)

// Run executes one configured run: workload + optional crash + oracle.
// Returns a populated RunResult.
//
// The runner is intentionally linear and single-client:
//   1. issue every op, recording (a) intent log and (b) ack stream.
//   2. at each scheduled crash point, kill the engine, wait, restart,
//      scan-all to read recovered state, run the oracle, then bail out.
//   3. if no crash fires, run the oracle on a clean shutdown image.
//
// Multi-client / concurrent runs are out of scope (see README Limitations).
func Run(cfg RunConfig) (report.RunResult, error) {
	if err := os.MkdirAll(cfg.RunDir, 0o755); err != nil {
		return report.RunResult{}, err
	}
	tr, err := trace.Open(cfg.RunDir)
	if err != nil {
		return report.RunResult{}, err
	}
	defer tr.Close()

	ops, err := workload.Generate(cfg.Workload)
	if err != nil {
		return report.RunResult{}, err
	}

	sched := crash.Plan(ops, cfg.CrashMode, cfg.CrashSeed, cfg.CrashBarrierRate, cfg.CrashExtraN)
	inj, err := crash.NewInjector(cfg.CrashMode)
	if err != nil {
		return report.RunResult{}, err
	}

	man := manifest.New(cfg.RunID)
	man.Workload = cfg.Workload
	man.Engine = cfg.Engine
	man.CrashSchedule = sched
	man.OracleModels = oracle.AllModels
	man.DriverBinary = cfg.DriverBinary
	man.OrchestratorVer = cfg.Version
	man.GitSHA = cfg.GitSHA
	if err := manifest.Write(cfg.RunDir, man); err != nil {
		return report.RunResult{}, err
	}

	eng, err := openEngine(cfg)
	if err != nil {
		return report.RunResult{}, err
	}

	rec := bench.New(cfg.Engine.DataDir)
	rec.Start()

	ackPump := newAckPump(eng.Acks(), tr)
	go ackPump.run()

	crashIdxSet := map[int]struct{}{}
	for _, i := range sched.AfterIdx {
		crashIdxSet[i] = struct{}{}
	}

	var (
		crashed   bool
		oracleReps []oracle.Report
	)

	for i, op := range ops {
		if err := tr.Issue(op); err != nil {
			return report.RunResult{}, err
		}
		t0 := time.Now()
		if err := eng.Submit(op); err != nil {
			return report.RunResult{}, err
		}
		rec.Observe(time.Since(t0))
		if _, fire := crashIdxSet[i]; fire && cfg.CrashMode != crash.ModeNone {
			ackPump.waitDrain(50 * time.Millisecond)
			rec.Stop()
			if err := inj.Fire(eng); err != nil {
				return report.RunResult{}, err
			}
			_ = eng.Wait()
			ackPump.stop()
			crashed = true
			recoverStart := time.Now()
			if err := eng.Restart(); err != nil {
				return report.RunResult{}, err
			}
			got, err := eng.Read()
			if err != nil {
				return report.RunResult{}, err
			}
			rec.SetRecovery(time.Since(recoverStart))
			oracleReps = runOracle(tr.Snapshot(), got)
			persistOracleArtifacts(cfg.RunDir, oracleReps, tr.Snapshot(), got)
			break
		}
	}

	if !crashed {
		rec.Stop()
		ackPump.waitDrain(200 * time.Millisecond)
		// Clean-shutdown image: ask the engine for its current view.
		got, err := eng.Read()
		if err == nil {
			oracleReps = runOracle(tr.Snapshot(), got)
			persistOracleArtifacts(cfg.RunDir, oracleReps, tr.Snapshot(), got)
		}
	}

	rec.MeasureDiskSize()

	res := report.RunResult{
		RunID:       cfg.RunID,
		Workload:    cfg.WorkloadLabel,
		Engine:      cfg.Engine,
		Summary:     rec.Snapshot(),
		OracleReps:  oracleReps,
		CrashMode:   string(cfg.CrashMode),
		CrashPoints: len(sched.AfterIdx),
	}
	if err := report.WriteJSON(cfg.RunDir, res); err != nil {
		return res, err
	}
	if cfg.SweepCSV != "" {
		if err := report.AppendSweepCSV(cfg.SweepCSV, res); err != nil {
			return res, fmt.Errorf("append sweep csv: %w", err)
		}
	}
	return res, nil
}

func runOracle(snap trace.Snapshot, got oracle.Recovered) []oracle.Report {
	reps := make([]oracle.Report, 0, len(oracle.AllModels))
	for _, m := range oracle.AllModels {
		reps = append(reps, oracle.Check(snap, got, m))
	}
	return reps
}

func persistOracleArtifacts(dir string, reps []oracle.Report, snap trace.Snapshot, got oracle.Recovered) {
	// Persist the recovered image and the per-model oracle verdicts.
	_ = writeJSON(filepath.Join(dir, "recovered.json"), got)
	_ = writeJSON(filepath.Join(dir, "oracle.json"), reps)
	_ = writeJSON(filepath.Join(dir, "trace_snapshot.json"), snap)
}

func openEngine(cfg RunConfig) (engine.Engine, error) {
	if cfg.UseMockEngine {
		return engine.NewMock(cfg.Engine), nil
	}
	sp := engine.NewSubprocess(cfg.DriverBinary, cfg.Engine)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := sp.Start(ctx); err != nil {
		return nil, err
	}
	return sp, nil
}
