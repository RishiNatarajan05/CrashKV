package workload

import (
	"fmt"
	"strconv"
	"strings"
)

type OpType string

const (
	OpPut    OpType = "PUT"
	OpGet    OpType = "GET"
	OpDelete OpType = "DELETE"
	OpScan   OpType = "SCAN"
	OpSync   OpType = "SYNC"
)

// Op is a single logical operation against the engine driver.
// Seq is assigned by the workload generator at emit time and is dense, 1-indexed.
type Op struct {
	Seq   uint64 `json:"seq"`
	Type  OpType `json:"type"`
	Key   string `json:"key,omitempty"`
	Value string `json:"value,omitempty"`
	// IsBarrier is true for ops that establish a durability barrier the
	// driver is required to honor (SYNC, or a sync=true write under
	// the active engine config).
	IsBarrier bool `json:"is_barrier,omitempty"`
}

// Encode renders the op into the wire format the engine-driver consumes.
//   SEQ OP KEY [VALUE]
// VALUE is hex-encoded so embedded whitespace and newlines never break
// the line protocol; the driver decodes symmetrically.
func (o Op) Encode() string {
	switch o.Type {
	case OpSync:
		return fmt.Sprintf("%d SYNC", o.Seq)
	case OpGet, OpDelete:
		return fmt.Sprintf("%d %s %s", o.Seq, o.Type, o.Key)
	case OpScan:
		return fmt.Sprintf("%d SCAN %s", o.Seq, o.Key)
	case OpPut:
		return fmt.Sprintf("%d PUT %s %s", o.Seq, o.Key, hexEncode(o.Value))
	}
	return ""
}

// Decode parses a wire-format op line. Used by the in-process mock engine
// and by tests; the C++ driver implements the same parser.
func Decode(line string) (Op, error) {
	fields := strings.SplitN(strings.TrimSpace(line), " ", 4)
	if len(fields) < 2 {
		return Op{}, fmt.Errorf("malformed op: %q", line)
	}
	seq, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return Op{}, fmt.Errorf("bad seq: %w", err)
	}
	op := Op{Seq: seq, Type: OpType(fields[1])}
	switch op.Type {
	case OpSync:
		return op, nil
	case OpGet, OpDelete, OpScan:
		if len(fields) < 3 {
			return Op{}, fmt.Errorf("missing key: %q", line)
		}
		op.Key = fields[2]
		return op, nil
	case OpPut:
		if len(fields) < 4 {
			return Op{}, fmt.Errorf("missing value: %q", line)
		}
		op.Key = fields[2]
		v, err := hexDecode(fields[3])
		if err != nil {
			return Op{}, err
		}
		op.Value = v
		return op, nil
	}
	return Op{}, fmt.Errorf("unknown op: %s", op.Type)
}

const hexChars = "0123456789abcdef"

func hexEncode(s string) string {
	if s == "" {
		return "-"
	}
	out := make([]byte, 0, len(s)*2)
	for i := 0; i < len(s); i++ {
		c := s[i]
		out = append(out, hexChars[c>>4], hexChars[c&0xf])
	}
	return string(out)
}

func hexDecode(s string) (string, error) {
	if s == "-" {
		return "", nil
	}
	if len(s)%2 != 0 {
		return "", fmt.Errorf("odd-length hex: %q", s)
	}
	out := make([]byte, len(s)/2)
	for i := 0; i < len(out); i++ {
		hi, ok1 := hexNibble(s[2*i])
		lo, ok2 := hexNibble(s[2*i+1])
		if !ok1 || !ok2 {
			return "", fmt.Errorf("bad hex: %q", s)
		}
		out[i] = (hi << 4) | lo
	}
	return string(out), nil
}

func hexNibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}
