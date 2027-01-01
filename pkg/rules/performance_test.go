package rules

import (
	"regexp"
	"testing"
)

// A literal glob and a rejected regexp prefilter candidate each need zero regexp evaluations.
//
//perf:rule
func TestPerfRegexpFastPaths(t *testing.T) {
	accept, reject := regexp.MustCompile(`.`), regexp.MustCompile(`^$`)
	for _, fixture := range []struct {
		pattern, path string
		match         bool
	}{
		{`^example\..+\.count$`, "example.api.count", true},
		{`^example\.[0-9]+\.count$`, "other.42.count", false},
		{`^example\.[0-9]+\.count$`, "example.42.gauge", false},
	} {
		compiled := newMatcher(regexp.MustCompile(fixture.pattern))
		compiled.re = accept
		if fixture.match {
			compiled.re = reject
		}
		if compiled.Match([]byte(fixture.path)) != fixture.match {
			t.Errorf("%q against %q: want %t", fixture.pattern, fixture.path, fixture.match)
		}
	}
}

// Each prefix trie node uses a 256-entry direct lookup table.
//
//perf:rule
func TestPerfTrieFanout(t *testing.T) {
	trie := NewPrefixTrie()
	if got := len(trie.nxt); got != 256 {
		t.Fatalf("direct lookup slots: %d", got)
	}
}
