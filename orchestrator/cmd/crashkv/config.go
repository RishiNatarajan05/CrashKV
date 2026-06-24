package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/crashkv/crashkv/orchestrator/crash"
	"github.com/crashkv/crashkv/orchestrator/engine"
	"github.com/crashkv/crashkv/orchestrator/workload"
)

// RunConfig is the in-memory, fully-resolved input to runner.Run.
type RunConfig struct {
	RunID           string
	RunDir          string
	WorkloadLabel   string
	Workload        workload.Config
	Engine          engine.DurabilityConfig
	CrashMode       crash.Mode
	CrashSeed       int64
	CrashBarrierRate float64
	CrashExtraN     int
	DriverBinary    string
	UseMockEngine   bool
	SweepCSV        string
	Version         string
	GitSHA          string
}

// YAMLConfig is the on-disk experiment config (one file per experiments/*.yaml).
type YAMLConfig struct {
	Name      string          `yaml:"name"`
	Workload  workload.Config `yaml:"workload"`
	Engine    engineYAML      `yaml:"engine"`
	Crash     crashYAML       `yaml:"crash"`
	UseMock   bool            `yaml:"use_mock_engine"`
	RunsDir   string          `yaml:"runs_dir"`
}

type engineYAML struct {
	Engine          string `yaml:"engine"`
	WALEnabled      bool   `yaml:"wal_enabled"`
	SyncWrites      bool   `yaml:"sync_writes"`
	ManualWALFlush  bool   `yaml:"manual_wal_flush"`
	DataDirPrefix   string `yaml:"data_dir_prefix"`
}

type crashYAML struct {
	Mode         string  `yaml:"mode"`
	Seed         int64   `yaml:"seed"`
	BarrierRate  float64 `yaml:"barrier_rate"`
	ExtraN       int     `yaml:"extra_n"`
}

// SweepConfig is the multi-cell sweep used for the durability finding.
type SweepConfig struct {
	Name     string                       `yaml:"name"`
	Workload workload.Config              `yaml:"workload"`
	Cells    []engine.DurabilityConfig    `yaml:"cells"`
	Crash    crashYAML                    `yaml:"crash"`
	UseMock  bool                         `yaml:"use_mock_engine"`
	RunsDir  string                       `yaml:"runs_dir"`
	CSV      string                       `yaml:"csv"`
}

// LoadRunYAML reads a single-run experiment config.
func LoadRunYAML(path string) (YAMLConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return YAMLConfig{}, err
	}
	var y YAMLConfig
	if err := yaml.Unmarshal(b, &y); err != nil {
		return YAMLConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if y.RunsDir == "" {
		y.RunsDir = "runs"
	}
	return y, nil
}

// LoadSweepYAML reads a sweep config.
func LoadSweepYAML(path string) (SweepConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return SweepConfig{}, err
	}
	var y SweepConfig
	if err := yaml.Unmarshal(b, &y); err != nil {
		return SweepConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if y.RunsDir == "" {
		y.RunsDir = "runs"
	}
	if y.CSV == "" {
		y.CSV = filepath.Join(y.RunsDir, "sweep.csv")
	}
	return y, nil
}

// ResolveRun builds a RunConfig from a YAMLConfig, allocating a unique
// run id + data dir.
func ResolveRun(y YAMLConfig, overrideCrashMode crash.Mode, driverBinary, version, sha string) RunConfig {
	runID := newRunID(y.Name)
	runDir := filepath.Join(y.RunsDir, runID)
	dataDir := filepath.Join(runDir, "data")
	mode := crash.Mode(y.Crash.Mode)
	if overrideCrashMode != "" {
		mode = overrideCrashMode
	}
	if mode == "" {
		mode = crash.ModeNone
	}
	return RunConfig{
		RunID:         runID,
		RunDir:        runDir,
		WorkloadLabel: y.Name,
		Workload:      y.Workload,
		Engine: engine.DurabilityConfig{
			Engine:         orDefault(y.Engine.Engine, "rocksdb"),
			WALEnabled:     y.Engine.WALEnabled,
			SyncWrites:     y.Engine.SyncWrites,
			ManualWALFlush: y.Engine.ManualWALFlush,
			DataDir:        dataDir,
		},
		CrashMode:        mode,
		CrashSeed:        y.Crash.Seed,
		CrashBarrierRate: orZero(y.Crash.BarrierRate, 1.0),
		CrashExtraN:      y.Crash.ExtraN,
		DriverBinary:     driverBinary,
		UseMockEngine:    y.UseMock || driverBinary == "",
		Version:          version,
		GitSHA:           sha,
	}
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func orZero(v, d float64) float64 {
	if v == 0 {
		return d
	}
	return v
}

func newRunID(name string) string {
	return fmt.Sprintf("%s-%s", sanitize(name), time.Now().UTC().Format("20060102T150405.000"))
}

func sanitize(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
			out = append(out, c)
		default:
			out = append(out, '_')
		}
	}
	if len(out) == 0 {
		out = []byte("run")
	}
	return string(out)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
