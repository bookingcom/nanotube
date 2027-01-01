package codec

import (
	"fmt"
	"runtime"
	"testing"
)

// Frame encoding keeps one workspace and at most four idle definition arenas per available Go processor.
//
//perf:rule
func TestPerfSharedFrameScratchBudget(t *testing.T) {
	processors := runtime.GOMAXPROCS(0)
	pool := frameWorkspaces()
	if got := len(pool.free); got != processors {
		t.Errorf("%d processors have %d frame workspaces", processors, got)
	}
	if got := cap(definitionArenas()); got > 4*processors {
		t.Fatalf("%d processors retain up to %d idle definition arenas", processors, got)
	}
}

// A raw snapshot of 1,024 known names uses at most 16 allocations.
//
//perf:rule
func TestPerfRawSnapshotAllocations(t *testing.T) {
	const names = 1024
	enc := encoder(t, Options{})
	for index := range names {
		add(t, enc, fmt.Sprintf("example.snapshot.%080d", index), 1, 2)
	}
	dec := decoder(t, Options{FrameSize: 4096})
	decodeAll(t, dec, flush(t, enc, nil), nil)
	if dec.NameCount() != names {
		t.Fatalf("expected %d names, got %d", names, dec.NameCount())
	}
	if allocs := testing.AllocsPerRun(10, func() {
		if _, err := dec.Snapshot(nil); err != nil {
			t.Fatal(err)
		}
	}); allocs > 16 {
		t.Fatalf("snapshot allocated %v times", allocs)
	}
}
