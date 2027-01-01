package conf

import (
	"io"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func perfDefaults(t *testing.T) Main {
	t.Helper()
	cfg, err := ReadMain(strings.NewReader("ClustersConfig='clusters.toml'\nRulesConfig='rules.toml'\n"))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// By default, Kubernetes discovery schedules at most three polls per minute, with nonoverlapping jitter windows and at most 40 seconds between scans when scan time is negligible.
//
//perf:rule
func TestPerfDiscoveryCadence(t *testing.T) {
	cfg := perfDefaults(t)
	poll := time.Duration(cfg.K8sContainerUpdPeriodSec) * time.Second
	jitter := time.Duration(cfg.K8sObserveJitterRangeSec) * time.Second
	if 3*poll < time.Minute || jitter <= 0 || jitter >= poll || poll+jitter > 40*time.Second {
		t.Fatalf("discovery cadence: poll=%s, jitter window=%s, worst scan gap=%s", poll, jitter, poll+jitter)
	}
}

// Default log sampling keeps the first entry and at most 20 entries per burst of 10,000 identical entries in consecutive one-second windows.
//
//perf:rule
func TestPerfLogBurstBudget(t *testing.T) {
	cfg := perfDefaults(t)
	core := zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(io.Discard), zap.InfoLevel)
	sampler := zapcore.NewSamplerWithOptions(core, time.Duration(cfg.LogLimitWindowSec)*time.Second, cfg.LogLimitInitial, cfg.LogLimitThereafter)
	entry := zapcore.Entry{Level: zap.InfoLevel, Message: "repeated work", Time: time.Unix(1, 0)}
	for range 2 {
		var admitted int
		for index := range 10_000 {
			if checked := sampler.Check(entry, nil); checked != nil {
				checked.Write()
				admitted++
			} else if index == 0 {
				t.Fatal("first log entry of a burst was sampled out")
			}
		}
		if admitted > 20 {
			t.Fatalf("log burst admitted %d entries, budget is 20", admitted)
		}
		entry.Time = entry.Time.Add(time.Second)
	}
}

// Default stream input bounds accounted state at 3 GiB total, with one reader's dictionary and route allowances together using at most one-sixteenth of that budget.
//
//perf:rule
func TestPerfStreamInputMemoryEnvelope(t *testing.T) {
	cfg := perfDefaults(t)
	dictionary, routes, total := cfg.StreamInputDictionaryLimit(), cfg.StreamInputRouteLimit(), cfg.StreamInputTotalLimit()
	if total <= 0 || total > 3<<30 || dictionary <= 0 || routes <= 0 || dictionary+routes > total/16 {
		t.Fatalf("stream input memory envelope: dictionary=%d, routes=%d, total=%d bytes (reader budget=%d)", dictionary, routes, total, total/16)
	}
}
