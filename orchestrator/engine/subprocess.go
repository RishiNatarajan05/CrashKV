package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/crashkv/crashkv/orchestrator/oracle"
	"github.com/crashkv/crashkv/orchestrator/workload"
)

// Subprocess spawns the C++ engine-driver and talks the wire protocol.
type Subprocess struct {
	binary string
	cfg    DurabilityConfig

	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  io.ReadCloser
	stderr  io.ReadCloser
	acks    chan AckEvent
	waitErr error
	waitOnce sync.Once
}

func NewSubprocess(binary string, cfg DurabilityConfig) *Subprocess {
	return &Subprocess{binary: binary, cfg: cfg}
}

func (s *Subprocess) Config() DurabilityConfig { return s.cfg }
func (s *Subprocess) Acks() <-chan AckEvent    { return s.acks }

// Start launches the driver process. Must be called before Submit.
func (s *Subprocess) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	args := []string{
		"--engine", s.cfg.Engine,
		"--data-dir", s.cfg.DataDir,
		"--wal", boolFlag(s.cfg.WALEnabled),
		"--sync", boolFlag(s.cfg.SyncWrites),
		"--manual-wal-flush", boolFlag(s.cfg.ManualWALFlush),
	}
	cmd := exec.CommandContext(ctx, s.binary, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	s.cmd = cmd
	s.stdin = stdin
	s.stdout = stdout
	s.stderr = stderr
	s.acks = make(chan AckEvent, 1024)
	go s.readAcks()
	go drain(stderr)
	return nil
}

func boolFlag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func (s *Subprocess) readAcks() {
	defer close(s.acks)
	sc := bufio.NewScanner(s.stdout)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		ev, ok := parseAck(line)
		if !ok {
			fmt.Fprintf(os.Stderr, "driver: unparseable ack: %q\n", line)
			continue
		}
		s.acks <- ev
	}
}

// parseAck accepts "SEQ ack" or "SEQ ack DURABLE".
func parseAck(line string) (AckEvent, bool) {
	fields := strings.Fields(line)
	if len(fields) < 2 || fields[1] != "ack" {
		return AckEvent{}, false
	}
	seq, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return AckEvent{}, false
	}
	durable := len(fields) >= 3 && fields[2] == "DURABLE"
	return AckEvent{Seq: seq, Durable: durable}, true
}

func drain(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		fmt.Fprintf(os.Stderr, "driver: %s\n", sc.Text())
	}
}

func (s *Subprocess) Submit(op workload.Op) error {
	_, err := io.WriteString(s.stdin, op.Encode()+"\n")
	return err
}

func (s *Subprocess) Kill() error {
	s.mu.Lock()
	cmd := s.cmd
	s.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

func (s *Subprocess) Wait() error {
	s.waitOnce.Do(func() {
		if s.cmd == nil {
			return
		}
		s.waitErr = s.cmd.Wait()
	})
	return s.waitErr
}

// Restart cold-restarts the driver on the same data dir. Caller must have
// already Wait()-ed on the prior process.
func (s *Subprocess) Restart() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s.waitOnce = sync.Once{}
	s.waitErr = nil
	return s.Start(ctx)
}

// Read issues SCAN _ALL_ and parses the response.
//
// The driver responds to "0 SCAN_ALL" with one line per key:
//   KEY VALUE
// terminated by a line "0 SCAN_ALL_END".
func (s *Subprocess) Read() (oracle.Recovered, error) {
	if _, err := io.WriteString(s.stdin, "0 SCAN_ALL\n"); err != nil {
		return nil, err
	}
	out := oracle.Recovered{}
	sc := bufio.NewScanner(s.stdout)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "0 SCAN_ALL_END" {
			return out, nil
		}
		fields := strings.SplitN(line, " ", 2)
		if len(fields) != 2 {
			continue
		}
		out[fields[0]] = fields[1]
	}
	return out, sc.Err()
}

// AckStreamDecoder is exposed for tests that need to decode an ack-log file.
func AckStreamDecoder(r io.Reader, into chan<- AckEvent) error {
	dec := json.NewDecoder(r)
	for dec.More() {
		var ev AckEvent
		if err := dec.Decode(&ev); err != nil {
			return err
		}
		into <- ev
	}
	return nil
}
