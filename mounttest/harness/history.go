package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
)

// ReadHistory gives the calls in the order of N, each once. A last line that
// is cut off is ignored. Any other line that is no step is an error.
func ReadHistory(r io.Reader) ([]Op, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read the history: %w", err)
	}

	// A step has a line before its call and one after it, with the same N.
	ops := make(map[int]Op)
	lines := bytes.Split(data, []byte("\n"))
	last := len(lines) - 1
	for i, line := range lines {
		if i == last && (len(line) == 0 || isCutOff(line)) {
			break
		}
		// Pointers, so that a missing field differs from a zero.
		var step struct {
			N  *int `json:"i"`
			Op *Op  `json:"op"`
		}
		if err := json.Unmarshal(line, &step); err != nil {
			return nil, fmt.Errorf("line %d of the history is no step: %w", i+1, err)
		}
		if step.N == nil || *step.N < 0 || step.Op == nil || step.Op.Kind == "" {
			return nil, fmt.Errorf("line %d of the history is no step: it has no number or no call", i+1)
		}
		if earlier, ok := ops[*step.N]; ok && earlier != *step.Op {
			return nil, fmt.Errorf("line %d of the history has another call for step %d than an earlier line", i+1, *step.N)
		}
		ops[*step.N] = *step.Op
	}

	numbers := make([]int, 0, len(ops))
	for n := range ops {
		numbers = append(numbers, n)
	}
	sort.Ints(numbers)
	history := make([]Op, 0, len(numbers))
	for _, n := range numbers {
		history = append(history, ops[n])
	}
	return history, nil
}

// isCutOff says whether line is the beginning of a JSON value without its end.
func isCutOff(line []byte) bool {
	var v any
	return errors.Is(json.NewDecoder(bytes.NewReader(line)).Decode(&v), io.ErrUnexpectedEOF)
}

// Fill writes into p the bytes that belong to the places off, off+1, …
//
// None is zero, so a lost byte shows, and a wrong one tells which write it is
// from. off is not negative.
func Fill(fill uint64, off int64, p []byte) {
	var x uint64
	for i := range p {
		o := off + int64(i)
		if i == 0 || o%8 == 0 {
			x = fill + (uint64(o/8)+1)*0x9E3779B97F4A7C15
			x ^= x >> 30
			x *= 0xBF58476D1CE4E5B9
			x ^= x >> 27
			x *= 0x94D049BB133111EB
			x ^= x >> 31
		}
		b := byte(x >> (8 * (o % 8)))
		if b == 0 {
			b = 1
		}
		p[i] = b
	}
}
