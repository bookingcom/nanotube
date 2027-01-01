package target

import (
	"fmt"
	"testing"

	"github.com/bookingcom/nanotube/pkg/conf"
	"github.com/bookingcom/nanotube/pkg/metrics"
	codec "github.com/bookingcom/nanotube/pkg/streamcodec"
	"go.uber.org/zap"
)

// By default, stream output reserves at most 1 GiB for shared names and socket dictionaries combined, at most half for sockets, and fits the default input dictionary's byte and name limits.
//
//perf:rule
func TestPerfStreamOutputDictionaryEnvelope(t *testing.T) {
	main := conf.MakeDefault()
	total := main.StreamDictionaryBytes
	if total == 0 {
		total = 1 << 30
	}
	if total < 0 || total > 1<<30 {
		t.Fatalf("relay dictionary envelope: %d bytes, budget is 1 GiB", total)
	}
	main.TCPInitialConnCheck = false
	cfg := &conf.Clusters{Cluster: []conf.Cluster{{Name: "example", Type: conf.ToallCluster}}}
	for i := range 9 {
		cfg.Cluster[0].Hosts = append(cfg.Cluster[0].Hosts, conf.Host{Name: fmt.Sprintf("sink-%d", i), Stream: true, MTCP: 10})
	}
	ms := metrics.New()
	clusters, err := NewClusters(&main, cfg, zap.NewNop(), ms)
	if err != nil {
		t.Fatal(err)
	}
	var socketBytes int
	peerNames := main.StreamInputMaxNames
	if peerNames == 0 {
		peerNames = codec.DefaultMaxNames
	}
	for _, target := range clusters["example"].Hosts {
		h := target.(*HostMTCP)
		socketBytes += h.NumMTCP * h.streamOptions.DictionaryBytes
		if h.streamNames != ms.Stream.NameTable(total/2, main.StreamFullNames) {
			t.Fatal("hosts did not share one name table")
		}
		if h.streamOptions.PeerDictionaryBytes > main.StreamInputDictionaryLimit() || h.streamOptions.MaxNames > peerNames {
			t.Fatalf("stream output allowance %d bytes/%d names exceeds input limit %d bytes/%d names",
				h.streamOptions.PeerDictionaryBytes, h.streamOptions.MaxNames, main.StreamInputDictionaryLimit(), peerNames)
		}
	}
	if socketBytes > total/2 {
		t.Fatalf("sockets reserve %d bytes, more than half of the %d-byte relay dictionary budget", socketBytes, total)
	}
	if cfg.Cluster[0].Hosts[0].StreamOptions.DictionaryBytes != 0 {
		t.Fatal("construction mutated input configuration")
	}
	tooSmall := main
	tooSmall.StreamDictionaryBytes = 90 * 4096
	if _, err := NewClusters(&tooSmall, cfg, zap.NewNop(), metrics.New()); err == nil {
		t.Fatal("accepted socket shares below the encoder's minimum byte budget")
	}
	main.StreamDictionaryBytes = total * 2
	if _, err := NewClusters(&main, cfg, zap.NewNop(), ms); err == nil {
		t.Fatal("changed global reservation without restarting its owner")
	}
}

// Five sockets requesting 128 MiB and 400 requesting 32 MiB receive 128 MiB and 32 MiB respectively under a 32 GiB relay budget.
//
//perf:rule
func TestRelayDictionaryBudgetFollowsRequests(t *testing.T) {
	const mib = 1 << 20
	build := func(total int) (big, small int) {
		main := conf.MakeDefault()
		main.TCPInitialConnCheck = false
		main.StreamDictionaryBytes = total
		cfg := &conf.Clusters{Cluster: []conf.Cluster{{Name: "example", Type: conf.ToallCluster}}}
		cfg.Cluster[0].Hosts = append(cfg.Cluster[0].Hosts, conf.Host{Name: "misc", Stream: true, MTCP: 5, StreamOptions: conf.StreamOptions{DictionaryBytes: 128 * mib}})
		for i := range 40 {
			cfg.Cluster[0].Hosts = append(cfg.Cluster[0].Hosts, conf.Host{Name: fmt.Sprintf("sink-%d", i), Stream: true, MTCP: 10, StreamOptions: conf.StreamOptions{DictionaryBytes: 32 * mib}})
		}
		clusters, err := NewClusters(&main, cfg, zap.NewNop(), metrics.New())
		if err != nil {
			t.Fatal(err)
		}
		reserved := 0
		for _, target := range clusters["example"].Hosts {
			h := target.(*HostMTCP)
			reserved += h.NumMTCP * h.streamOptions.DictionaryBytes
			if h.Name == "misc" {
				big = h.streamOptions.DictionaryBytes
			} else {
				small = h.streamOptions.DictionaryBytes
			}
		}
		if reserved > total-total/2 {
			t.Fatalf("total=%d: socket shares %d exceed the socket budget %d", total, reserved, total-total/2)
		}
		return big, small
	}
	// 5×128 + 400×32 = 13440 MiB requested: a 32 GiB budget (16 GiB for sockets) grants every request.
	if big, small := build(32 << 30); big != 128*mib || small != 32*mib {
		t.Fatalf("fitting budget: got %d/%d, want full requests", big, small)
	}
	// 16 GiB (8 GiB for sockets) cannot: shares scale with requests, so misc keeps 4x a sink's share.
	big, small := build(16 << 30)
	if big >= 128*mib || small >= 32*mib || big/small != 4 {
		t.Fatalf("scaled budget: got %d/%d, want proportional shares below the requests", big, small)
	}
}

// Without an explicit stream frame target, LB and sticky outputs retain no more plaintext per replay batch than the configured TCP buffer or 4 KiB when unbuffered.
//
//perf:rule
func TestPerfRelayPoolReplayEnvelope(t *testing.T) {
	for _, kind := range []string{conf.LB, conf.StickyCluster, conf.ToallCluster} {
		for _, size := range []int{0, 4096, 65536} {
			for _, explicit := range []int{0, 32768} {
				main := conf.MakeDefault()
				main.TCPInitialConnCheck = false
				main.TCPOutBufSize = size
				cc := &conf.Clusters{Cluster: []conf.Cluster{{Name: "relays", Type: kind, Hosts: []conf.Host{{Name: "127.0.0.1", Stream: true, StreamOptions: conf.StreamOptions{MaxBytes: explicit}}}}}}
				cls, err := NewClusters(&main, cc, zap.NewNop(), metrics.New())
				if err != nil {
					t.Fatal(err)
				}
				got := cls["relays"].Hosts[0].(*Host).streamOptions.MaxBytes
				if explicit == 0 && (kind == conf.LB || kind == conf.StickyCluster) {
					budget := size
					if budget == 0 {
						budget = 4 << 10
					}
					if got <= 0 || got > budget {
						t.Fatalf("%s replay frame target %d bytes exceeds budget %d (TCP buffer %d)", kind, got, budget, size)
					}
					continue
				}
				want := (conf.StreamOptions{MaxBytes: explicit}).WithDefaults(main.TCPOutBufFlushPeriodSec).MaxBytes
				if got != want {
					t.Fatalf("kind=%s size=%d explicit=%d got=%d want=%d", kind, size, explicit, got, want)
				}
			}
		}
	}
}
