package target

import (
	"testing"
	"time"

	"github.com/bookingcom/nanotube/pkg/rec"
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
