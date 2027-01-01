package main

import (
	"runtime"
	"testing"
	"testing/synctest"

	"github.com/bookingcom/nanotube/pkg/conf"
	"github.com/bookingcom/nanotube/pkg/metrics"
	"github.com/bookingcom/nanotube/pkg/rec"
	"github.com/bookingcom/nanotube/pkg/rewrites"
	"github.com/bookingcom/nanotube/pkg/rules"
	"github.com/bookingcom/nanotube/pkg/target"
	"go.uber.org/zap"
)

type blockingPerfTarget struct {
	target.Target
	release <-chan struct{}
}

func (host blockingPerfTarget) Push(*rec.RecBytes) { <-host.release }

// Default batch routing keeps at least one worker and uses at most half of the available Go processors when more than one is available.
//
//perf:rule
func TestPerfRoutingCPUHeadroom(t *testing.T) {
	for _, processors := range []int{1, 3, 8} {
		previous := runtime.GOMAXPROCS(processors)
		synctest.Test(t, func(t *testing.T) {
			ms := metrics.New()
			release := make(chan struct{})
			clusters := target.Clusters{"out": {Name: "out", Type: conf.ToallCluster, Hosts: []target.Target{blockingPerfTarget{release: release}}}}
			rs, err := rules.Build(&conf.Rules{Rule: []conf.Rule{{Prefixes: []string{"example."}, Clusters: []string{"out"}}}}, clusters, false, ms)
			if err != nil {
				t.Fatal(err)
			}
			input := make(chan [][]byte, processors+1)
			for range cap(input) {
				input <- [][]byte{[]byte("example.count 1 2")}
			}
			close(input)
			done := ProcessBuf(input, rs, rewrites.Rewrites{}, conf.MakeDefault().WorkerPoolSize, true, false, zap.NewNop(), ms)
			synctest.Wait()
			consumed := cap(input) - len(input)
			close(release)
			<-done
			if consumed < 1 || consumed > max(1, processors/2) {
				t.Errorf("%d processors: blocked workers took %d batches, want between 1 and %d", processors, consumed, max(1, processors/2))
			}
		})
		runtime.GOMAXPROCS(previous)
	}
}

// A batch of two routed plaintext records shares one receive timestamp.
//
//perf:rule
func TestPerfBatchTimestamp(t *testing.T) {
	ms := metrics.New()
	var log routeRecorder
	rs := cacheTestRules(t, ms, &log)
	procBuf([][]byte{[]byte("example.first 1 2"), []byte("example.second 3 4")},
		rs, rewrites.Rewrites{}, true, false, zap.NewNop(), ms, target.NewBatch(), nil)
	if len(log.records) != 4 || log.records[0].line == log.records[2].line ||
		log.records[0].received.IsZero() || !log.records[0].received.Equal(log.records[2].received) {
		t.Fatalf("two points must share a receive timestamp: %+v", log.records)
	}
}
