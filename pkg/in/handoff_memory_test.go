package in

import (
	"runtime"
	"sync/atomic"
	"testing"
)

// Reload skips explicit collections on a 32 MiB live heap and, on a 144 MiB live heap, collects before and after successor startup and again after 8 to 16 MiB of retired reader state is released.
//
//perf:rule
func TestPerfHandoffHeapBudget(t *testing.T) {
	const mib = 1 << 20
	for _, scenario := range []struct {
		name   string
		heap   uint64
		active bool
	}{
		{"small reload", 32 * mib, false},
		{"large reload", 144 * mib, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			if before.HeapAlloc >= scenario.heap {
				t.Fatalf("live test heap %d already exceeds fixture target %d", before.HeapAlloc, scenario.heap)
			}
			ballast := make([]byte, scenario.heap-before.HeapAlloc)
			runtime.ReadMemStats(&before)
			(&TCPInput{}).PrepareHandoffMemory()
			runtime.ReadMemStats(&after)
			collector := newHandoffMemory()
			var ready runtime.MemStats
			runtime.ReadMemStats(&ready)
			runtime.KeepAlive(ballast)
			if collector != nil {
				t.Cleanup(func() {
					collector.finish()
					<-collector.done
				})
			}
			wantCollections := uint32(0)
			if scenario.active {
				wantCollections = 1
			}
			preFork, afterReady := after.NumForcedGC-before.NumForcedGC, ready.NumForcedGC-after.NumForcedGC
			if preFork != wantCollections || afterReady != wantCollections || (collector != nil) != scenario.active {
				t.Fatalf("heap %d: pre-fork collections=%d, post-readiness collections=%d, active collector=%v", before.HeapAlloc, preFork, afterReady, collector != nil)
			}
			if collector == nil {
				return
			}
			var collections atomic.Int32
			collector.free = func() { collections.Add(1) }
			for released := 1; released <= 16; released++ {
				collector.completed <- mib
				collector.completed <- 0
				if collections.Load() > 0 {
					if released < 8 {
						t.Fatalf("reload collected after only %d MiB of reader releases", released)
					}
					return
				}
			}
			t.Fatal("reload did not collect after 16 MiB of reader releases")
		})
	}
}

// Two releases totaling 99 bytes and a third taking the total past a 100-byte collection threshold trigger one memory collection.
//
//perf:rule
func TestHandoffMemoryBatchesReleasedStorage(t *testing.T) {
	collections := 0
	m := startHandoffMemory(100, func() { collections++ })
	// Serial sends synchronize with the single collector. An extra send
	// fences its processing of the preceding batch without timing sleeps.
	m.completed <- 60
	m.completed <- 39
	m.completed <- 2
	m.finish()
	<-m.done
	if collections != 1 || m.released != 0 {
		t.Fatalf("released batch not collected: calls=%d remaining=%d", collections, m.released)
	}

	collections = 0
	m = startHandoffMemory(100, func() { collections++ })
	m.completed <- 1
	m.finish()
	<-m.done
	if collections != 1 {
		t.Fatal("final partial batch was not collected")
	}
	var small *handoffMemory
	small.track(&inputConn{})
	small.finish()
}

// Retiring stream readers trigger at most five batch memory collections, plus one final collection.
//
//perf:rule
func TestHandoffMemoryCapsCollections(t *testing.T) {
	collections := 0
	m := startHandoffMemory(100, func() { collections++ })
	for range 100 {
		m.completed <- 100
	}
	m.finish()
	<-m.done
	if collections != 6 || m.collections != 5 {
		t.Fatalf("want five batches plus final collection; got %d / %d", collections, m.collections)
	}
}

func TestHandoffMemoryObservesDelayedRelease(t *testing.T) {
	collections := 0
	m := startHandoffMemory(100, func() { collections++ })
	c := &inputConn{releaseBytes: 123, done: make(chan struct{})}
	m.track(c)
	m.track(&inputConn{done: make(chan struct{})}) // Zero-state reader never finishes.
	m.finish()
	select {
	case <-m.done:
		t.Fatal("collector did not wait for nonzero reader storage")
	default:
	}
	close(c.done)
	<-m.done
	if collections != 1 {
		t.Fatal("delayed storage was not collected")
	}
}
