// Package bench collects throughput, latency, recovery-time, and on-disk
// size measurements for a run. Latency is recorded with HdrHistogram so
// p99 tails are accurate.
package bench

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	hdr "github.com/HdrHistogram/hdrhistogram-go"
)

// Recorder collects per-op latency and run-level wall-clock stats.
type Recorder struct {
	mu        sync.Mutex
	h         *hdr.Histogram
	ops       uint64
	start     time.Time
	end       time.Time
	recovery  time.Duration
	dataDir   string
	diskBytes int64
}

// New constructs a Recorder. Histogram covers 1us..60s, 3 significant figures.
func New(dataDir string) *Recorder {
	return &Recorder{
		h:       hdr.New(1, 60*1000*1000, 3),
		dataDir: dataDir,
	}
}

// Start marks the beginning of the workload. Call once.
func (r *Recorder) Start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.start = time.Now()
}

// Stop marks the end of the workload (or crash time, whichever comes first).
func (r *Recorder) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.end = time.Now()
}

// Observe records one op's latency.
func (r *Recorder) Observe(latency time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v := latency.Microseconds()
	if v < 1 {
		v = 1
	}
	if v > 60*1000*1000 {
		v = 60 * 1000 * 1000
	}
	_ = r.h.RecordValue(v)
	r.ops++
}

// SetRecovery records the time taken to bring the engine back up + read
// out the recovered state after a crash.
func (r *Recorder) SetRecovery(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recovery = d
}

// MeasureDiskSize walks the data dir.
func (r *Recorder) MeasureDiskSize() {
	r.mu.Lock()
	defer r.mu.Unlock()
	var total int64
	_ = filepath.Walk(r.dataDir, func(_ string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		total += info.Size()
		return nil
	})
	r.diskBytes = total
}

// Summary is the run-level export.
type Summary struct {
	Ops          uint64        `json:"ops"`
	DurationSec  float64       `json:"duration_sec"`
	Throughput   float64       `json:"throughput_ops_per_sec"`
	P50Us        int64         `json:"p50_us"`
	P95Us        int64         `json:"p95_us"`
	P99Us        int64         `json:"p99_us"`
	RecoverySec  float64       `json:"recovery_sec"`
	DiskBytes    int64         `json:"disk_bytes"`
}

// Snapshot returns the current summary.
func (r *Recorder) Snapshot() Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	dur := r.end.Sub(r.start).Seconds()
	if dur <= 0 {
		dur = time.Since(r.start).Seconds()
	}
	tput := 0.0
	if dur > 0 {
		tput = float64(r.ops) / dur
	}
	return Summary{
		Ops:         r.ops,
		DurationSec: dur,
		Throughput:  tput,
		P50Us:       r.h.ValueAtQuantile(50),
		P95Us:       r.h.ValueAtQuantile(95),
		P99Us:       r.h.ValueAtQuantile(99),
		RecoverySec: r.recovery.Seconds(),
		DiskBytes:   r.diskBytes,
	}
}
