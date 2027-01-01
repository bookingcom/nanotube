package rec

import (
	"runtime"
	"testing"
	"time"
)

// A parsed plaintext point needs at most two allocations, including the returned record and its serialized bytes.
//
//perf:rule
func TestPerfParsePlaintext(t *testing.T) {
	line := []byte(".example..metric. 1.5 1700000000")
	var parsed *RecBytes
	allocations := testing.AllocsPerRun(100, func() {
		var err error
		parsed, err = ParseRec(line, true, false, func() time.Time { return time.Time{} }, nil)
		if err != nil {
			t.Fatal(err)
		}
		runtime.KeepAlive(parsed.Bytes())
	})
	if allocations > 2 || string(parsed.Bytes()) != "example.metric 1.5 1700000000\n" {
		t.Fatalf("parse: %v allocations, record %q", allocations, parsed.Bytes())
	}
}

// Normalizing an already canonical metric path needs zero allocations.
//
//perf:rule
func TestPerfCanonicalPath(t *testing.T) {
	path := []byte("example.metric.host_relay")
	if allocations := testing.AllocsPerRun(100, func() {
		normalized, err := NormalizedPath(path, true)
		if err != nil || len(normalized) != len(path) || &normalized[0] != &path[0] {
			t.Fatalf("canonical path was not borrowed: %q (%v)", normalized, err)
		}
	}); allocations != 0 {
		t.Fatalf("canonical path allocated %v times", allocations)
	}
}
