package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/crashkv/crashkv/orchestrator/crash"
	"github.com/crashkv/crashkv/orchestrator/engine"
	"github.com/crashkv/crashkv/orchestrator/manifest"
	"github.com/crashkv/crashkv/orchestrator/oracle"
	"github.com/crashkv/crashkv/orchestrator/report"
	"github.com/crashkv/crashkv/orchestrator/trace"
)

var (
	version = "0.1.0"
	gitSHA  = "" // overridden via -ldflags
)

func main() {
	root := &cobra.Command{
		Use:   "crashkv",
		Short: "Crash-consistency and durability-testing harness for LSM KV stores",
	}
	root.AddCommand(runCmd(), sweepCmd(), checkCmd(), reproduceCmd(), reportCmd())
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runCmd() *cobra.Command {
	var (
		configPath  string
		inject      string
		driverBin   string
		useMock     bool
		sweepCSV    string
	)
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run one experiment from a YAML config",
		RunE: func(cmd *cobra.Command, args []string) error {
			y, err := LoadRunYAML(configPath)
			if err != nil {
				return err
			}
			rc := ResolveRun(y, crash.Mode(inject), driverBin, version, gitSHA)
			if useMock {
				rc.UseMockEngine = true
			}
			if sweepCSV != "" {
				rc.SweepCSV = sweepCSV
			}
			res, err := Run(rc)
			if err != nil {
				return err
			}
			fmt.Printf("run %s complete: ops=%d throughput=%.0f ops/s legal_under_linearizable=%t lost_acked=%d\n",
				res.RunID, res.Summary.Ops, res.Summary.Throughput,
				modelLegal(res.OracleReps, oracle.ModelLinearizable),
				worstLostAcked(res.OracleReps))
			return nil
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "experiment YAML config")
	cmd.Flags().StringVar(&inject, "inject", "", "override crash mode: none|process-kill|lazyfs")
	cmd.Flags().StringVar(&driverBin, "driver", "engine-driver/build/crashkv_driver", "engine-driver binary")
	cmd.Flags().BoolVar(&useMock, "mock", false, "use in-process mock engine instead of the subprocess driver")
	cmd.Flags().StringVar(&sweepCSV, "sweep-csv", "", "if set, append this run's oracle reports to the sweep CSV")
	_ = cmd.MarkFlagRequired("config")
	return cmd
}

func sweepCmd() *cobra.Command {
	var (
		configPath string
		driverBin  string
		useMock    bool
	)
	cmd := &cobra.Command{
		Use:   "sweep",
		Short: "Run a durability-config sweep, producing the finding CSV",
		RunE: func(cmd *cobra.Command, args []string) error {
			y, err := LoadSweepYAML(configPath)
			if err != nil {
				return err
			}
			for _, cell := range y.Cells {
				yc := YAMLConfig{
					Name:     fmt.Sprintf("%s_%s", y.Name, cellLabel(cell)),
					Workload: y.Workload,
					Engine: engineYAML{
						Engine:         cell.Engine,
						WALEnabled:     cell.WALEnabled,
						SyncWrites:     cell.SyncWrites,
						ManualWALFlush: cell.ManualWALFlush,
					},
					Crash:   y.Crash,
					UseMock: y.UseMock || useMock,
					RunsDir: y.RunsDir,
				}
				rc := ResolveRun(yc, crash.Mode(y.Crash.Mode), driverBin, version, gitSHA)
				rc.SweepCSV = y.CSV
				res, err := Run(rc)
				if err != nil {
					fmt.Fprintf(os.Stderr, "cell %s: %v\n", yc.Name, err)
					continue
				}
				fmt.Printf("cell %s: lost_acked(linearizable)=%d throughput=%.0f ops/s\n",
					yc.Name, lostUnder(res.OracleReps, oracle.ModelLinearizable), res.Summary.Throughput)
			}
			fmt.Printf("sweep CSV: %s\n", y.CSV)
			return nil
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "sweep YAML config")
	cmd.Flags().StringVar(&driverBin, "driver", "engine-driver/build/crashkv_driver", "engine-driver binary")
	cmd.Flags().BoolVar(&useMock, "mock", false, "use mock engine")
	_ = cmd.MarkFlagRequired("config")
	return cmd
}

func checkCmd() *cobra.Command {
	var runDir string
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Re-run the oracle on a completed run's recorded trace + recovered image",
		RunE: func(cmd *cobra.Command, args []string) error {
			snap, err := trace.Load(runDir)
			if err != nil {
				return err
			}
			b, err := os.ReadFile(filepath.Join(runDir, "recovered.json"))
			if err != nil {
				return err
			}
			var got oracle.Recovered
			if err := json.Unmarshal(b, &got); err != nil {
				return err
			}
			reps := make([]oracle.Report, 0, len(oracle.AllModels))
			for _, m := range oracle.AllModels {
				reps = append(reps, oracle.Check(snap, got, m))
			}
			out, _ := json.MarshalIndent(reps, "", "  ")
			fmt.Println(string(out))
			return nil
		},
	}
	cmd.Flags().StringVar(&runDir, "run", "", "run directory")
	_ = cmd.MarkFlagRequired("run")
	return cmd
}

func reproduceCmd() *cobra.Command {
	var manifestPath string
	cmd := &cobra.Command{
		Use:   "reproduce",
		Short: "Re-run a recorded manifest bit-for-bit",
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := manifest.Load(manifestPath)
			if err != nil {
				return err
			}
			rc := RunConfig{
				RunID:            m.RunID + "-repro",
				RunDir:           filepath.Join(filepath.Dir(filepath.Dir(manifestPath)), m.RunID+"-repro"),
				WorkloadLabel:    string(m.Workload.Mix),
				Workload:         m.Workload,
				Engine:           m.Engine,
				CrashMode:        m.CrashSchedule.Mode,
				CrashSeed:        m.CrashSchedule.Seed,
				CrashBarrierRate: 1.0,
				DriverBinary:     m.DriverBinary,
				UseMockEngine:    m.DriverBinary == "",
				Version:          version,
				GitSHA:           gitSHA,
			}
			rc.Engine.DataDir = filepath.Join(rc.RunDir, "data")
			res, err := Run(rc)
			if err != nil {
				return err
			}
			fmt.Printf("reproduced %s -> %s\n", m.RunID, res.RunID)
			return nil
		},
	}
	cmd.Flags().StringVar(&manifestPath, "manifest", "", "path to manifest.json")
	_ = cmd.MarkFlagRequired("manifest")
	return cmd
}

func reportCmd() *cobra.Command {
	var (
		runDir string
		format string
	)
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Print a run's result in JSON or CSV",
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := os.ReadFile(filepath.Join(runDir, "result.json"))
			if err != nil {
				return err
			}
			if format == "csv" {
				var r report.RunResult
				if err := json.Unmarshal(b, &r); err != nil {
					return err
				}
				tmp := filepath.Join(runDir, "result.csv")
				if err := report.AppendSweepCSV(tmp, r); err != nil {
					return err
				}
				out, _ := os.ReadFile(tmp)
				fmt.Print(string(out))
				return nil
			}
			fmt.Println(string(b))
			return nil
		},
	}
	cmd.Flags().StringVar(&runDir, "run", "", "run directory")
	cmd.Flags().StringVar(&format, "format", "json", "json|csv")
	_ = cmd.MarkFlagRequired("run")
	return cmd
}

// ---- helpers ----------------------------------------------------------

func cellLabel(cfg engine.DurabilityConfig) string {
	w, s, m := "walX", "syncX", "mwfX"
	if cfg.WALEnabled {
		w = "wal1"
	} else {
		w = "wal0"
	}
	if cfg.SyncWrites {
		s = "sync1"
	} else {
		s = "sync0"
	}
	if cfg.ManualWALFlush {
		m = "mwf1"
	} else {
		m = "mwf0"
	}
	return fmt.Sprintf("%s_%s_%s_%s", cfg.Engine, w, s, m)
}

func modelLegal(reps []oracle.Report, m oracle.PersistenceModel) bool {
	for _, r := range reps {
		if r.Model == m {
			return r.Legal
		}
	}
	return false
}

func lostUnder(reps []oracle.Report, m oracle.PersistenceModel) int {
	for _, r := range reps {
		if r.Model == m {
			return r.LostAckedOps
		}
	}
	return 0
}

func worstLostAcked(reps []oracle.Report) int {
	w := 0
	for _, r := range reps {
		if r.LostAckedOps > w {
			w = r.LostAckedOps
		}
	}
	return w
}
