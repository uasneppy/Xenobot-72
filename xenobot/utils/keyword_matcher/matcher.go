package keyword_matcher

import (
	"cmp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// KeywordMatcher finds which of a chat's words occur in a text. It keeps the words and nothing
// built from them: an Aho-Corasick trie costs about 4 KB per byte of word, and any group's admin
// chooses the words, so a trie per chat would let one group use up the bot's memory. It never
// changes after newKeywordMatcher but for lastUsed, so concurrent readers need no lock.
type KeywordMatcher struct {
	patterns []string
	lowered  []string
	lastUsed atomic.Int64
}

func newKeywordMatcher(patterns []string) *KeywordMatcher {
	km := &KeywordMatcher{
		patterns: slices.Clone(patterns),
		lowered:  make([]string, len(patterns)),
	}
	for i, pattern := range patterns {
		km.lowered[i] = strings.ToLower(pattern)
	}
	km.touch()
	return km
}

func (km *KeywordMatcher) touch() {
	km.lastUsed.Store(time.Now().UnixNano())
}

func (km *KeywordMatcher) lastUsedTime() time.Time {
	return time.Unix(0, km.lastUsed.Load())
}

// FirstMatch returns the pattern the scan of text meets first.
func (km *KeywordMatcher) FirstMatch(text string) (string, bool) {
	hits := km.scan(text)
	if len(hits) == 0 {
		return "", false
	}
	return km.patterns[hits[0]], true
}

// Matches returns every pattern that occurs in text, each once, in the order the scan meets them.
func (km *KeywordMatcher) Matches(text string) []string {
	hits := km.scan(text)
	matches := make([]string, 0, len(hits))
	for _, hit := range hits {
		matches = append(matches, km.patterns[hit])
	}
	return matches
}

// scan returns the indexes of the patterns that occur in text, ordered by where the first
// occurrence of each ends, the longer pattern first where two end together.
func (km *KeywordMatcher) scan(text string) []int {
	lowerText := strings.ToLower(text)
	type hit struct{ index, end, length int }
	var hits []hit
	for i, pattern := range km.lowered {
		if pattern == "" {
			continue
		}
		if at := strings.Index(lowerText, pattern); at >= 0 {
			hits = append(hits, hit{index: i, end: at + len(pattern), length: len(pattern)})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int {
		return cmp.Or(cmp.Compare(a.end, b.end), cmp.Compare(b.length, a.length))
	})
	indexes := make([]int, len(hits))
	for i, h := range hits {
		indexes[i] = h.index
	}
	return indexes
}
