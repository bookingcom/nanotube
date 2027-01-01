package conf

import (
	"strings"
	"testing"
)

func perfDefaults(t *testing.T) Main {
	t.Helper()
	cfg, err := ReadMain(strings.NewReader("ClustersConfig='clusters.toml'\nRulesConfig='rules.toml'\n"))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// The main queue defaults to a 1,000-record batch target and a 5-second flush tick.
//
//perf:rule
func TestPerfMainBatchDefaults(t *testing.T) {
	cfg := perfDefaults(t)
	if cfg.MainQueueBatchSize != 1000 || cfg.BatchFlushPerdiodSec != 5 {
		t.Fatalf("main batching defaults: size=%d, flush=%d s", cfg.MainQueueBatchSize, cfg.BatchFlushPerdiodSec)
	}
}

// With ingress rate limiting enabled, the defaults use a 10-second window, 1-second checks, a 1,000-record threshold and 100 ms retries.
//
//perf:rule
func TestPerfRateLimiterDefaults(t *testing.T) {
	cfg := perfDefaults(t)
	if cfg.RateLimiterWindowSizeSec != 10 || cfg.RateLimiterIntervalMs != 1000 ||
		cfg.RateLimiterPerReaderRecordThreshold != 1000 || cfg.RateLimiterRetryDurationMs != 100 {
		t.Fatalf("rate limiter defaults: window=%d s, interval=%d ms, threshold=%d, retry=%d ms",
			cfg.RateLimiterWindowSizeSec, cfg.RateLimiterIntervalMs, cfg.RateLimiterPerReaderRecordThreshold, cfg.RateLimiterRetryDurationMs)
	}
}

// Kubernetes discovery defaults to 30-second polls with at most 10 seconds of jitter.
//
//perf:rule
func TestPerfDiscoveryDefaults(t *testing.T) {
	cfg := perfDefaults(t)
	if cfg.K8sContainerUpdPeriodSec != 30 || cfg.K8sObserveJitterRangeSec != 10 {
		t.Fatalf("discovery defaults: poll=%d s, jitter=%d s", cfg.K8sContainerUpdPeriodSec, cfg.K8sObserveJitterRangeSec)
	}
}

// Log sampling defaults to 10 initial entries and then every 1,000th entry per message and level in each 1-second window.
//
//perf:rule
func TestPerfLogSamplingDefaults(t *testing.T) {
	cfg := perfDefaults(t)
	if cfg.LogLimitInitial != 10 || cfg.LogLimitThereafter != 1000 || cfg.LogLimitWindowSec != 1 {
		t.Fatalf("log sampling defaults: initial=%d, thereafter=%d, window=%d s", cfg.LogLimitInitial, cfg.LogLimitThereafter, cfg.LogLimitWindowSec)
	}
}

// Enabled TCP reconnect jitter uses a default minimum amplitude of 200 ms.
//
//perf:rule
func TestPerfReconnectJitterDefault(t *testing.T) {
	if got := perfDefaults(t).TargetConnectionJitterMinAmplitudeMs; got != 200 {
		t.Fatalf("minimum reconnect jitter amplitude: %d ms", got)
	}
}

// The default TCP output connection refresh period is 0 seconds, so stale connection refresh is opt-in.
//
//perf:rule
func TestPerfTCPRefreshDefault(t *testing.T) {
	if got := perfDefaults(t).TCPOutConnectionRefreshPeriodSec; got != 0 {
		t.Fatalf("connection refresh period: %d s", got)
	}
}

// Plaintext TCP compression defaults to the fastest zstd level and a 1 MiB frame target.
//
//perf:rule
func TestPerfTCPCompressionDefaults(t *testing.T) {
	cfg := perfDefaults(t)
	if cfg.TCPOutZstdLevel != "fastest" || cfg.TCPOutZstdFrameSize != 1<<20 {
		t.Fatalf("compression defaults: level=%s, frame=%d bytes", cfg.TCPOutZstdLevel, cfg.TCPOutZstdFrameSize)
	}
}

// Stream input defaults to 64 MiB of dictionary and 128 MiB of cached routes per connection, with a 3 GiB aggregate allowance.
//
//perf:rule
func TestPerfStreamInputDefaults(t *testing.T) {
	cfg := perfDefaults(t)
	if cfg.StreamInputDictionaryLimit() != 64<<20 || cfg.StreamInputRouteLimit() != 128<<20 || cfg.StreamInputTotalLimit() != 3<<30 {
		t.Fatalf("stream input defaults: dictionary=%d, routes=%d, total=%d bytes",
			cfg.StreamInputDictionaryLimit(), cfg.StreamInputRouteLimit(), cfg.StreamInputTotalLimit())
	}
}

// Each stream output defaults to 4,194,304 names, a 12 MiB local dictionary and a 64 MiB peer dictionary allowance.
//
//perf:rule
func TestPerfStreamOutputDictionaryDefaults(t *testing.T) {
	options := (StreamOptions{}).WithDefaults(perfDefaults(t).TCPOutBufFlushPeriodSec)
	if options.MaxNames != 4<<20 || options.DictionaryBytes != 12<<20 || options.PeerDictionaryBytes != 64<<20 {
		t.Fatalf("stream dictionary defaults: %+v", options)
	}
}
