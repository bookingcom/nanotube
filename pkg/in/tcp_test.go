package in

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bookingcom/nanotube/pkg/conf"
	"github.com/bookingcom/nanotube/pkg/metrics"
	"github.com/bookingcom/nanotube/pkg/ratelimiter"
	"github.com/klauspost/compress/zstd"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/zap"
)

type firstShortReader struct {
	io.Reader
	first bool
}

func (r *firstShortReader) Read(p []byte) (int, error) {
	size := 4096
	if !r.first {
		r.first = true
		size = 1000
	}
	return r.Reader.Read(p[:min(len(p), size)])
}

func TestPlaintextReaderUpgradeLeavesNoHiddenHandoffBytes(t *testing.T) {
	first := append(bytes.Repeat([]byte{'a'}, 63000), []byte(" 1 100\n")...)
	second := append(bytes.Repeat([]byte{'b'}, 8000), []byte(" 2 101\n")...)
	wire := append(bytes.Clone(first), second...)
	source := &firstShortReader{Reader: bytes.NewReader(wire)}
	r := bufio.NewReaderSize(source, 4096)
	if _, err := r.Peek(1); err != nil {
		t.Fatal(err)
	}
	r = plaintextReader(r, source)
	if _, err := r.Peek(4); err != nil {
		t.Fatal(err)
	}
	got, err := r.ReadSlice('\n')
	if err != nil || !bytes.Equal(got, first) {
		t.Fatalf("long line: %v", err)
	}
	buffered, _ := r.Peek(r.Buffered())
	tail := bytes.Clone(buffered)
	rest, err := io.ReadAll(source)
	if err != nil {
		t.Fatal(err)
	}
	// Handoff serializes this reader's buffer, then the remaining raw source.
	// A nested small reader can hide an extra chunk between those two owners.
	if !bytes.Equal(append(tail, rest...), second) {
		t.Fatal("reader upgrade hid bytes from accepted-connection handoff")
	}
}

// pipeListener lets a completed client Write prove that the reader has received
// the records before shutdown, without waiting for the batch's flush interval.
type pipeListener struct {
	connections chan net.Conn
	closed      chan struct{}
	once        sync.Once
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.connections:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

func TestTCPShutdownDrainsOpenReaders(t *testing.T) {
	for _, limited := range []bool{false, true} {
		name := "idle-reader"
		if limited {
			name = "rate-limited-reader"
		}
		t.Run(name, func(t *testing.T) {
			listener := &pipeListener{connections: make(chan net.Conn, 1), closed: make(chan struct{})}
			server, client := net.Pipe()
			defer client.Close()
			defer listener.Close()
			listener.connections <- server
			queue := make(chan [][]byte, 10)
			stop := make(chan struct{})
			cfg := &conf.Main{MainQueueBatchSize: 100, BatchFlushPerdiodSec: 3600, IncomingConnIdleTimeoutSec: 3600, RateLimiterRetryDurationMs: 60000}
			ms := metrics.New()
			var limits []*ratelimiter.SlidingWindow
			if limited {
				limits = []*ratelimiter.SlidingWindow{ratelimiter.NewSlidingWindowRateLimiter(time.Hour, 0, nil)}
			}
			var wg sync.WaitGroup
			wg.Add(1)
			go AcceptAndListenTCPBuf(listener, queue, stop, limits, cfg, &wg, ms, zap.NewNop(), nil)
			done := make(chan struct{})
			go func() { wg.Wait(); close(done) }()
			data := []byte("first 1 100\nsecond 2 101\n")
			if limited {
				data = []byte("first 1 100\n")
			}
			if err := client.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := client.Write(data); err != nil {
				t.Fatal(err)
			}
			close(stop)
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("shutdown did not interrupt an open input reader")
			}
			close(queue)
			var got []byte
			for batch := range queue {
				for _, record := range batch {
					got = append(got, record...)
					got = append(got, '\n')
				}
			}
			if !bytes.Equal(got, data) {
				t.Fatalf("shutdown lost or duplicated records: got %q, want %q", got, data)
			}
		})
	}
}

func TestBatchCloseFlushesWithoutWaitingForPeriod(t *testing.T) {
	queue := make(chan [][]byte, 1)
	batch := NewBatchChan(queue, 100, 3600, metrics.New())
	batch.Push([]byte("pending 1 100"))
	done := make(chan struct{})
	go func() { batch.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("batch close waited for the periodic timer")
	}
	select {
	case records := <-queue:
		if len(records) != 1 || string(records[0]) != "pending 1 100" {
			t.Fatalf("unexpected final batch: %q", records)
		}
	default:
		t.Fatal("batch close lost the partially filled batch")
	}
}

func TestTCPCompressedPlaintextAutodetection(t *testing.T) {
	cfg := conf.MakeDefault()
	cfg.MainQueueBatchSize = 1
	cfg.BatchFlushPerdiodSec = 0
	cfg.IncomingConnIdleTimeoutSec = 5
	ms := metrics.New()
	queue := make(chan [][]byte, 10)
	server, client := net.Pipe()
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	wire := encoder.EncodeAll([]byte("example.one 1 2\nexample.two 3 4\n"), nil)
	done := make(chan struct{})
	go func() {
		scanForRecordsTCPBuf(server, queue, make(chan struct{}), nil, &cfg, ms, zap.NewNop(), nil)
		server.Close()
		close(done)
	}()
	if _, err := client.Write(wire); err != nil {
		t.Fatal(err)
	}
	client.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("compressed input did not finish")
	}
	var records [][]byte
	for len(queue) > 0 {
		records = append(records, (<-queue)...)
	}
	if len(records) != 2 || string(records[0]) != "example.one 1 2" || string(records[1]) != "example.two 3 4" {
		t.Fatalf("records: %q", records)
	}
}

func TestTCPIdleTimeoutIsNotAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := conf.MakeDefault()
		cfg.MainQueueBatchSize = 1
		cfg.BatchFlushPerdiodSec = 0
		cfg.IncomingConnIdleTimeoutSec = 1
		ms := metrics.New()
		queue := make(chan [][]byte, 10)
		server, client := net.Pipe()
		defer client.Close()
		done := make(chan struct{})
		go func() {
			scanForRecordsTCPBuf(server, queue, make(chan struct{}), nil, &cfg, ms, zap.NewNop(), nil)
			server.Close()
			close(done)
		}()
		if _, err := client.Write([]byte("example.one 1 2\n")); err != nil {
			t.Fatal(err)
		}
		// The client stays connected but sends nothing more, so the idle deadline closes it.
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("idle input was not closed")
		}
		if n := testutil.ToFloat64(ms.ErrorRecs); n != 0 {
			t.Fatalf("idle close counted as %v error records", n)
		}
		if len(queue) != 1 {
			t.Fatalf("records before idle close: %d", len(queue))
		}
	})
}

// A reload closes the old input sockets while routing may still hold a budget
// reservation. Parsed records, including the scanner's unread buffer, must
// continue through admission instead of being dropped on the stop signal.
func TestTCPBudgetShutdownDrainsBlockedReader(t *testing.T) {
	listener := &pipeListener{connections: make(chan net.Conn, 1), closed: make(chan struct{})}
	server, client := net.Pipe()
	defer client.Close()
	defer listener.Close()
	listener.connections <- server
	queue := make(chan [][]byte, 1)
	stop := make(chan struct{})
	cfg := &conf.Main{MainQueueBatchSize: 0, BatchFlushPerdiodSec: 3600, IncomingConnIdleTimeoutSec: 3600}
	budget := NewBatchBudget(1)
	ms := metrics.New()
	var wg sync.WaitGroup
	wg.Add(1)
	go AcceptAndListenTCPBuf(listener, queue, stop, nil, cfg, &wg, ms, zap.NewNop(), budget)
	data := []byte("first 1 100\nsecond 2 101\nthird 3 102\n")
	if err := client.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write(data); err != nil {
		t.Fatal(err)
	}
	// The entire source write is now in the reader; with one isolated batch
	// admitted, its remaining records must wait for processing to release it.
	close(stop)
	done := make(chan struct{})
	go func() { wg.Wait(); close(queue); close(done) }()
	var got []byte
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case batch, ok := <-queue:
			if !ok {
				if !bytes.Equal(got, data) {
					t.Fatalf("shutdown changed points: got %q, want %q", got, data)
				}
				if budget.Bytes() != 0 {
					t.Fatal("shutdown leaked batch reservations")
				}
				<-done
				return
			}
			for _, record := range batch {
				got = append(got, record...)
				got = append(got, '\n')
			}
			budget.Release(batch)
		case <-timer.C:
			t.Fatal("shutdown deadlocked with a blocked reader")
		}
	}
}

func scanForRecordsTCPBuf(conn net.Conn, queue chan<- [][]byte, term <-chan struct{}, rateLimiters []*ratelimiter.SlidingWindow, cfg *conf.Main, ms *metrics.Prom, lg *zap.Logger, budget *BatchBudget, stream ...StreamFactory) {
	c := &inputConn{Conn: conn, input: &TCPInput{cfg: cfg, ms: ms, lg: lg}}
	scanInput(c, queue, term, rateLimiters, cfg, ms, lg, budget, stream...)
}
