package target

import (
	"math/rand"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/bookingcom/nanotube/pkg/conf"
	"github.com/bookingcom/nanotube/pkg/metrics"
	"github.com/bookingcom/nanotube/pkg/rec"
	"go.uber.org/zap"
)

// A drained plaintext host queue holds at most four reusable chunks of 256 records each.
//
//perf:rule
func TestPerfQueueStorage(t *testing.T) {
	queue := newRecQueue(800000)
	if queue.head != nil || len(queue.free) != 0 {
		t.Fatal("empty queue preallocated record chunks")
	}
	records := make([]*rec.RecBytes, 6*256)
	if dropped := queue.push(records); dropped != 0 {
		t.Fatalf("dropped %d records", dropped)
	}
	queue.close()
	for chunk := queue.pop(); chunk != nil; chunk = queue.pop() {
		if chunk.n != 256 || len(chunk.recs) != 256 {
			t.Fatalf("queue drained %d records from %d slots", chunk.n, len(chunk.recs))
		}
		queue.recycle(chunk)
	}
	if got := len(queue.free); got > 4 {
		t.Fatalf("drained queue retained %d chunks", got)
	}
}

type perfCountingTCP struct {
	faultTCPConn
	writes, deadlines int
}

func (conn *perfCountingTCP) Write(data []byte) (int, error) {
	conn.writes++
	return conn.faultTCPConn.Write(data)
}

func (conn *perfCountingTCP) SetWriteDeadline(time.Time) error {
	conn.deadlines++
	return nil
}

// A buffered TCP batch of two small records sets one write deadline and makes one transport write when flushed.
//
//perf:rule
func TestPerfTCPBatchWrites(t *testing.T) {
	for _, multi := range []bool{false, true} {
		conn := &perfCountingTCP{faultTCPConn: faultTCPConn{prefix: 4096}}
		out := newOutputTestHost(t, 4096, multi, 2004, conn)
		point := &rec.RecBytes{Path: []byte("example.metric"), Val: []byte("1"), Time: []byte("2")}
		out.stage([]*rec.RecBytes{point, point})
		if conn.writes != 0 || conn.deadlines != 0 {
			t.Fatalf("multi=%v: buffered sends made %d writes and %d deadlines", multi, conn.writes, conn.deadlines)
		}
		switch host := out.Target.(type) {
		case *HostTCP:
			host.tryToFlushIfNecessary()
		case *HostMTCP:
			host.tryToFlushIfNecessary()
		default:
			t.Fatalf("unexpected target type %T", host)
		}
		if conn.writes != 1 || conn.deadlines != 1 || conn.wire.String() != "example.metric 1 2\nexample.metric 1 2\n" {
			t.Fatalf("multi=%v: flushed %d writes and %d deadlines, wire %q", multi, conn.writes, conn.deadlines, conn.wire.String())
		}
	}
}

func perfLoopbackHost(t *testing.T) conf.Host {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return conf.Host{Name: "127.0.0.1", Port: uint16(listener.Addr().(*net.TCPAddr).Port)}
}

// With TCP reconnect jitter enabled, the first warm retry can be spread across at least 100 ms and adds no more than 400 ms of delay.
//
//perf:rule
func TestPerfReconnectJitterEnvelope(t *testing.T) {
	endpoint := perfLoopbackHost(t)
	synctest.Test(t, func(t *testing.T) {
		cfg := conf.MakeDefault()
		cfg.TCPInitialConnCheck = false
		cfg.TargetConnectionJitter = true
		host := NewHostTCP("test", cfg, endpoint, zap.NewNop(), metrics.New())
		host.rnd = rand.New(rand.NewSource(1))
		host.Conn.attempted = true
		shortest, longest := time.Duration(1<<63-1), time.Duration(0)
		for range 16 {
			start := time.Now()
			host.ensureConnection()
			delay := time.Since(start)
			shortest, longest = min(shortest, delay), max(longest, delay)
			if err := host.Conn.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if longest-shortest < 100*time.Millisecond || longest > 400*time.Millisecond {
			t.Fatalf("warm retry delays spanned %s to %s, want at least 100 ms of spread and no delay over 400 ms", shortest, longest)
		}
	})
}

// With default TCP output settings, reusing a healthy connection after 24 hours idle makes no new dial.
//
//perf:rule
func TestPerfTCPIdleReuse(t *testing.T) {
	cfg := conf.MakeDefault()
	cfg.TCPInitialConnCheck = false
	endpoint := perfLoopbackHost(t)
	host := NewHostTCP("test", cfg, endpoint, zap.NewNop(), metrics.New())
	defer host.Conn.Close()
	conn := &faultTCPConn{}
	host.Conn.New(conn, cfg.TCPOutBufSize)
	host.Conn.LastConnUse = time.Now().Add(-24 * time.Hour)
	host.keepConnectionFresh()
	if conn.closed || host.Conn.Conn != conn {
		t.Fatal("default TCP output redialed a healthy connection after 24 hours idle")
	}
}
