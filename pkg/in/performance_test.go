package in

import (
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/RussellLuo/slidingwindow"
	"github.com/bookingcom/nanotube/pkg/conf"
	"github.com/bookingcom/nanotube/pkg/metrics"
	"github.com/bookingcom/nanotube/pkg/ratelimiter"
	"go.uber.org/zap"
)

// By default, the main queue delivers a burst of 2,000 records in at most two batches and flushes a lone record within five seconds.
//
//perf:rule
func TestPerfMainQueueBatching(t *testing.T) {
	cfg := conf.MakeDefault()
	const burstSize = 2_000
	point := []byte("example.metric 1 2")
	queue := make(chan [][]byte, burstSize)
	batch := NewBatchChan(queue, int(cfg.MainQueueBatchSize), int(cfg.BatchFlushPerdiodSec), metrics.New())
	for range burstSize {
		batch.Push(point)
	}
	batch.Close()
	close(queue)
	var records, batches int
	for delivered := range queue {
		records += len(delivered)
		batches++
	}
	if records != burstSize || batches > 2 {
		t.Errorf("main queue delivered %d records in %d batches, want %d in at most two batches", records, batches, burstSize)
	}

	synctest.Test(t, func(t *testing.T) {
		queue := make(chan [][]byte, 1)
		batch := NewBatchChan(queue, int(cfg.MainQueueBatchSize), int(cfg.BatchFlushPerdiodSec), metrics.New())
		defer batch.Close()
		batch.Push(point)
		time.Sleep(5 * time.Second)
		synctest.Wait()
		select {
		case delivered := <-queue:
			if len(delivered) != 1 || string(delivered[0]) != string(point) {
				t.Fatalf("unexpected sparse batch: %q", delivered)
			}
		default:
			t.Fatal("main queue did not flush a lone record within five seconds")
		}
	})
}

// Copying 128 short input lines into a fresh 64 KiB arena needs one allocation.
//
//perf:rule
func TestPerfInputArena(t *testing.T) {
	line := []byte("example.metric 1 1700000000")
	var capacity int
	allocations := testing.AllocsPerRun(50, func() {
		var arena recArena
		for range 128 {
			runtime.KeepAlive(arena.copy(line))
		}
		capacity = cap(arena.chunk)
	})
	if capacity != 64<<10 || allocations != 1 {
		t.Fatalf("input arena: %d bytes, %v allocations", capacity, allocations)
	}
}

type perfInputSocket struct {
	net.Conn
	data             *strings.Reader
	reads, deadlines int
}

func (socket *perfInputSocket) Read(buf []byte) (int, error) {
	socket.reads++
	return socket.data.Read(buf)
}

func (socket *perfInputSocket) SetReadDeadline(time.Time) error {
	socket.deadlines++
	return nil
}

// Reading 128 plaintext points from one TCP buffer refreshes the deadline once per socket read, not once per point.
//
//perf:rule
func TestPerfTCPReadDeadline(t *testing.T) {
	socket := &perfInputSocket{data: strings.NewReader(strings.Repeat("example.metric 1 2\n", 128))}
	cfg := conf.MakeDefault()
	cfg.BatchFlushPerdiodSec = 0
	queue := make(chan [][]byte, 1)
	scanInput(&inputConn{Conn: socket, input: &TCPInput{cfg: &cfg}}, queue, nil, nil, &cfg, metrics.New(), zap.NewNop(), nil)
	if len(queue) != 1 || len(<-queue) != 128 || socket.reads != 2 || socket.deadlines != socket.reads {
		t.Fatalf("want one batch and two reads (payload, EOF): reads=%d, deadlines=%d", socket.reads, socket.deadlines)
	}
}

type perfCountingWindow struct {
	slidingwindow.LocalWindow
	checks int
}

func (window *perfCountingWindow) Sync(time.Time) { window.checks++ }

// With default ingress rate limiting enabled, a 4,096-point TCP burst before the first tick makes one to five limiter calls, the accounting window spans at least five periodic checks, and denied readers retry at most ten times per second.
//
//perf:rule
func TestPerfIngressLimiterWorkBudget(t *testing.T) {
	cfg := conf.MakeDefault()
	windowSize := time.Duration(cfg.RateLimiterWindowSizeSec) * time.Second
	interval := time.Duration(cfg.RateLimiterIntervalMs) * time.Millisecond
	retry := time.Duration(cfg.RateLimiterRetryDurationMs) * time.Millisecond
	if interval <= 0 || windowSize/interval < 5 || retry < time.Second/10 {
		t.Fatalf("limiter budget: window=%s, check interval=%s, retry interval=%s", windowSize, interval, retry)
	}
	synctest.Test(t, func(t *testing.T) {
		const burstSize = 4_096
		socket := &perfInputSocket{data: strings.NewReader(strings.Repeat("example.metric 1 2\n", burstSize))}
		var window perfCountingWindow
		limiter, stop := slidingwindow.NewLimiter(windowSize, burstSize, func() (slidingwindow.Window, slidingwindow.StopFunc) {
			return &window, func() {}
		})
		defer stop()
		limits := []*ratelimiter.SlidingWindow{{Limiter: limiter}}
		queue := make(chan [][]byte, burstSize)
		scanInput(&inputConn{Conn: socket, input: &TCPInput{cfg: &cfg}}, queue, nil, limits, &cfg, metrics.New(), zap.NewNop(), nil)
		close(queue)
		var records int
		for batch := range queue {
			records += len(batch)
		}
		if records != burstSize || window.checks < 1 || window.checks > 5 {
			t.Fatalf("TCP burst delivered %d records with %d limiter calls, want %d records and one to five calls", records, window.checks, burstSize)
		}
	})
}

// Before the first rate-limit tick, 256 plaintext points with a 127-record threshold make two limiter calls.
//
//perf:rule
func TestPerfRateLimiterBatchCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		socket := &perfInputSocket{data: strings.NewReader(strings.Repeat("example.metric 1 2\n", 256))}
		cfg := conf.MakeDefault()
		cfg.BatchFlushPerdiodSec = 0
		cfg.RateLimiterPerReaderRecordThreshold = 127
		var window perfCountingWindow
		limiter, stop := slidingwindow.NewLimiter(time.Minute, 1024, func() (slidingwindow.Window, slidingwindow.StopFunc) {
			return &window, func() {}
		})
		defer stop()
		limits := []*ratelimiter.SlidingWindow{{Limiter: limiter}}
		queue := make(chan [][]byte, 1)
		scanInput(&inputConn{Conn: socket, input: &TCPInput{cfg: &cfg}}, queue, nil, limits, &cfg, metrics.New(), zap.NewNop(), nil)
		if len(queue) != 1 || len(<-queue) != 256 || window.checks != 2 || window.Count() != 256 {
			t.Fatalf("want one output batch and two limiter checks for 256 points: checks=%d charged=%d", window.checks, window.Count())
		}
	})
}

// An input batch queue with a 0-second flush period starts zero periodic flush goroutines.
//
//perf:rule
func TestPerfBatchNoPeriodicFlush(t *testing.T) {
	batch := NewBatchChan(make(chan [][]byte, 1), 2, 0, metrics.New())
	defer batch.Close()
	select {
	case <-batch.done:
	default:
		t.Fatal("disabled periodic flush still starts a worker")
	}
}

type perfPacketSocket struct {
	net.PacketConn
	buffers [][]byte
	stop    chan struct{}
	closed  chan struct{}
}

func (socket *perfPacketSocket) ReadFrom(buf []byte) (int, net.Addr, error) {
	if len(socket.buffers) == 2 {
		close(socket.stop)
		return 0, nil, net.ErrClosed
	}
	socket.buffers = append(socket.buffers, buf)
	return copy(buf, "example.metric 1 2\n"), nil, nil
}

func (socket *perfPacketSocket) Close() error {
	close(socket.closed)
	return nil
}

// Buffered UDP input reuses one 64 KiB read buffer across datagrams.
//
//perf:rule
func TestPerfUDPReadBuffer(t *testing.T) {
	socket := &perfPacketSocket{stop: make(chan struct{}), closed: make(chan struct{})}
	queue := make(chan [][]byte, 2)
	cfg := conf.MakeDefault()
	cfg.BatchFlushPerdiodSec = 0
	var readers sync.WaitGroup
	readers.Add(1)
	ListenUDPBuf(socket, queue, socket.stop, nil, &readers, &cfg, metrics.New(), zap.NewNop())
	<-socket.closed
	if len(socket.buffers) != 2 {
		t.Fatalf("read %d datagrams, want 2", len(socket.buffers))
	}
	first, second := socket.buffers[0], socket.buffers[1]
	if len(first) != 64<<10 || len(second) != len(first) || &first[0] != &second[0] {
		t.Fatalf("UDP did not reuse a 64 KiB buffer: lengths %d and %d", len(first), len(second))
	}
}
