// Package manifest captures every input needed to reproduce a run
// bit-for-bit: workload config, crash schedule, engine config + version,
// orchestrator git SHA, host info. `crashkv reproduce --manifest` reads
// one of these and re-drives the same run.
package manifest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/crashkv/crashkv/orchestrator/crash"
	"github.com/crashkv/crashkv/orchestrator/engine"
	"github.com/crashkv/crashkv/orchestrator/oracle"
	"github.com/crashkv/crashkv/orchestrator/workload"
)

// Manifest is the run-level reproducibility record.
type Manifest struct {
	RunID            string                  `json:"run_id"`
	CreatedAt        time.Time               `json:"created_at"`
	GitSHA           string                  `json:"git_sha"`
	Hostname         string                  `json:"hostname"`
	GoVersion        string                  `json:"go_version"`
	OrchestratorVer  string                  `json:"orchestrator_version"`
	Workload         workload.Config         `json:"workload"`
	Exhaustive       *workload.ExhaustiveConfig `json:"exhaustive,omitempty"`
	Engine           engine.DurabilityConfig `json:"engine"`
	CrashSchedule    crash.Schedule          `json:"crash_schedule"`
	OracleModels     []oracle.PersistenceModel `json:"oracle_models"`
	DriverBinary     string                  `json:"driver_binary"`
}

// New builds a Manifest with host/runtime fields populated.
func New(runID string) Manifest {
	host, _ := os.Hostname()
	return Manifest{
		RunID:     runID,
		CreatedAt: time.Now().UTC(),
		Hostname:  host,
		GoVersion: runtime.Version(),
	}
}

// Write persists the manifest under dir as manifest.json.
func Write(dir string, m Manifest) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o644)
}

// Load reads a manifest from disk.
func Load(path string) (Manifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse manifest: %w", err)
	}
	return m, nil
}
