package keyword_matcher

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cloudflare/ahocorasick"
	log "github.com/sirupsen/logrus"
)

type KeywordMatcher struct {
	matcher   *ahocorasick.Matcher
	patterns  []string
	mu        sync.RWMutex
	lastBuild time.Time
	lastUsed  atomic.Int64
}

func newKeywordMatcher(patterns []string) *KeywordMatcher {
	km := &KeywordMatcher{
		patterns: make([]string, len(patterns)),
	}
	copy(km.patterns, patterns)
	km.build()
	km.lastUsed.Store(time.Now().UnixNano())
	return km
}

func (km *KeywordMatcher) touch() {
	km.lastUsed.Store(time.Now().UnixNano())
}

func (km *KeywordMatcher) lastUsedTime() time.Time {
	return time.Unix(0, km.lastUsed.Load())
}

func (km *KeywordMatcher) build() {
	start := time.Now()
	if len(km.patterns) == 0 {
		km.matcher = nil
		return
	}

	lowerPatterns := make([]string, len(km.patterns))
	for i, pattern := range km.patterns {
		lowerPatterns[i] = strings.ToLower(pattern)
	}

	km.matcher = ahocorasick.NewStringMatcher(lowerPatterns)
	km.lastBuild = time.Now()

	log.WithFields(log.Fields{
		"patterns_count": len(km.patterns),
		"build_time":     time.Since(start),
	}).Debug("Built Aho-Corasick matcher")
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

// scan returns the indexes of the patterns that occur in text.
func (km *KeywordMatcher) scan(text string) []int {
	lowerText := strings.ToLower(text)

	km.mu.RLock()
	defer km.mu.RUnlock()

	if km.matcher == nil {
		return nil
	}

	// Matcher.Match is not safe for concurrent readers (it mutates m.counter and
	// node counters); MatchThreadSafe is the library's concurrency-safe variant.
	// The []byte conversion does not escape, so it allocates nothing and measures
	// no slower than an unsafe.StringData view; the plain copy is kept.
	return km.matcher.MatchThreadSafe([]byte(lowerText))
}
