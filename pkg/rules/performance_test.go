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

// Building a prefix trie with one branch for each byte takes at most one allocation per branch plus one for the root.
//
//perf:rule
func TestPerfTrieBranchAllocations(t *testing.T) {
	const alphabet = 1 << 8
	var trie *PrefixTrie
	allocs := testing.AllocsPerRun(20, func() {
		trie = NewPrefixTrie()
		for branch := range alphabet {
			trie.Add([]byte{byte(branch)})
		}
	})
	if allocs > alphabet+1 {
		t.Fatalf("prefix trie used %.0f allocations for %d branches, budget is %d", allocs, alphabet, alphabet+1)
	}
	for branch := range alphabet {
		if !trie.Check([]byte{byte(branch)}) {
			t.Fatalf("missing prefix for byte %d", branch)
		}
	}
}
