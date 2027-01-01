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

// Eight available Go processors start four default batch routing workers.
//
//perf:rule
func TestPerfDefaultRoutingWorkers(t *testing.T) {
	previous := runtime.GOMAXPROCS(8)
	t.Cleanup(func() { runtime.GOMAXPROCS(previous) })
	synctest.Test(t, func(t *testing.T) {
		ms := metrics.New()
		release := make(chan struct{})
		clusters := target.Clusters{"out": {Name: "out", Type: conf.ToallCluster, Hosts: []target.Target{blockingPerfTarget{release: release}}}}
		rs, err := rules.Build(&conf.Rules{Rule: []conf.Rule{{Prefixes: []string{"example."}, Clusters: []string{"out"}}}}, clusters, false, ms)
		if err != nil {
			t.Fatal(err)
		}
		input := make(chan [][]byte, 8)
		for range cap(input) {
			input <- [][]byte{[]byte("example.count 1 2")}
		}
		close(input)
		done := ProcessBuf(input, rs, rewrites.Rewrites{}, conf.MakeDefault().WorkerPoolSize, true, false, zap.NewNop(), ms)
		synctest.Wait()
		consumed := cap(input) - len(input)
		close(release)
		<-done
		if consumed != 4 {
			t.Fatalf("blocked workers took %d batches, want 4", consumed)
		}
	})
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
