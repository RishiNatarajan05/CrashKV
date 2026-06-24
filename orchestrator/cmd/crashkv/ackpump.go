package main

import (
	"sync"
	"time"

	"github.com/crashkv/crashkv/orchestrator/engine"
	"github.com/crashkv/crashkv/orchestrator/trace"
)

// ackPump drains the engine's ack channel into the trace's ack log.
// It runs in its own goroutine so the main loop can issue ops without
// blocking on durable acks.
type ackPump struct {
	in     <-chan engine.AckEvent
	tr     *trace.Trace
	done   chan struct{}
	doneMu sync.Mutex
	closed bool
}

func newAckPump(in <-chan engine.AckEvent, tr *trace.Trace) *ackPump {
	return &ackPump{in: in, tr: tr, done: make(chan struct{})}
}

func (p *ackPump) run() {
	defer p.markDone()
	for ev := range p.in {
		_ = p.tr.Ack(ev.Seq, ev.Durable)
	}
}

func (p *ackPump) markDone() {
	p.doneMu.Lock()
	defer p.doneMu.Unlock()
	if !p.closed {
		close(p.done)
		p.closed = true
	}
}

// waitDrain gives the pump up to d to drain currently-buffered acks.
// Returns true if the engine's ack channel was fully drained.
func (p *ackPump) waitDrain(d time.Duration) bool {
	deadline := time.After(d)
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-deadline:
			return false
		case <-tick.C:
			if len(p.in) == 0 {
				return true
			}
		case <-p.done:
			return true
		}
	}
}

// stop waits for the pump's goroutine to exit (the input channel must
// already be closed by the engine).
func (p *ackPump) stop() { <-p.done }
