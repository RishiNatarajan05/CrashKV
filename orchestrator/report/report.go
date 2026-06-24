// Package report serializes run summaries + oracle reports to CSV and JSON
// for the analysis/ plotting scripts.
package report

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/crashkv/crashkv/orchestrator/bench"
	"github.com/crashkv/crashkv/orchestrator/engine"
	"github.com/crashkv/crashkv/orchestrator/oracle"
)

// RunResult is the joined record written per run.
type RunResult struct {
	RunID       string                  `json:"run_id"`
	Workload    string                  `json:"workload"`
	Engine      engine.DurabilityConfig `json:"engine"`
	Summary     bench.Summary           `json:"summary"`
	OracleReps  []oracle.Report         `json:"oracle_reports"`
	CrashMode   string                  `json:"crash_mode"`
	CrashPoints int                     `json:"crash_points"`
}

// WriteJSON writes the result to result.json under dir.
func WriteJSON(dir string, r RunResult) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "result.json"), b, 0o644)
}

// AppendSweepCSV appends one row per (run, model) to path, creating the
// file with a header if it does not exist. This is the table the
// durability_sweep finding figure consumes.
func AppendSweepCSV(path string, r RunResult) error {
	exists := fileExists(path)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	if !exists {
		if err := w.Write([]string{
			"run_id", "workload", "engine", "wal", "sync", "manual_wal_flush",
			"crash_mode", "crash_points", "model",
			"durability_frontier", "highest_seq", "in_flight_count",
			"lost_acked_ops", "acked_ops_missing", "legal",
			"ops", "throughput_ops_per_sec", "p99_us", "recovery_sec", "disk_bytes",
		}); err != nil {
			return err
		}
	}
	for _, rep := range r.OracleReps {
		row := []string{
			r.RunID,
			r.Workload,
			r.Engine.Engine,
			fmt.Sprintf("%t", r.Engine.WALEnabled),
			fmt.Sprintf("%t", r.Engine.SyncWrites),
			fmt.Sprintf("%t", r.Engine.ManualWALFlush),
			r.CrashMode,
			strconv.Itoa(r.CrashPoints),
			string(rep.Model),
			strconv.FormatUint(rep.DurabilityFrontier, 10),
			strconv.FormatUint(rep.HighestSeq, 10),
			strconv.Itoa(rep.InFlightCount),
			strconv.Itoa(rep.LostAckedOps),
			strconv.Itoa(rep.AckedOpsMissing),
			fmt.Sprintf("%t", rep.Legal),
			strconv.FormatUint(r.Summary.Ops, 10),
			strconv.FormatFloat(r.Summary.Throughput, 'f', 2, 64),
			strconv.FormatInt(r.Summary.P99Us, 10),
			strconv.FormatFloat(r.Summary.RecoverySec, 'f', 4, 64),
			strconv.FormatInt(r.Summary.DiskBytes, 10),
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	return nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
