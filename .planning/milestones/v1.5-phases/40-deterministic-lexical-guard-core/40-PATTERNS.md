# Phase 40: Deterministic Lexical Guard Core - Pattern Map

**Mapped:** 2026-12-03
**Files analyzed:** 9
**Analogs found:** 9 / 9

## File Classification

| New/Modified File | Role | Data Flow | Closest Analog | Match Quality |
|-------------------|------|-----------|----------------|---------------|
| `xenobot/utils/lexguard/types.go` | model | request-response | `xenobot/modules/reactions.go` + `xenobot/utils/namecanon/canon.go` | exact |
| `xenobot/utils/lexguard/normalize.go` | utility | transform | `xenobot/utils/namecanon/canon.go` + `xenobot/utils/formatting/telegram_html.go` + `xenobot/modules/chat_send.go` + `xenobot/modules/reactions.go` | exact |
| `xenobot/utils/lexguard/lexicon_data.go` | config | transform | `xenobot/modules/reactions.go` + `xenobot/utils/xenopersona/xenopersona.go` | role-match |
| `xenobot/utils/lexguard/matcher.go` | service | request-response | `xenobot/utils/keyword_matcher/matcher.go` + `xenobot/modules/reactions.go` | exact |
| `xenobot/utils/lexguard/guard.go` | controller | request-response | `xenobot/utils/namecanon/canon.go` + `xenobot/utils/keyword_matcher/matcher.go` | exact |
| `xenobot/utils/lexguard/leaf_test.go` | test | file-I/O | `xenobot/utils/namecanon/leaf_test.go` + `xenobot/utils/chatprompt/leaf_test.go` | exact |
| `xenobot/utils/lexguard/guard_test.go` | test | request-response | `xenobot/utils/namecanon/canon_test.go` + `xenobot/utils/keyword_matcher/matcher_test.go` + `xenobot/utils/keyword_matcher/cache_test.go` | exact |
| `xenobot/utils/lexguard/corpus_test.go` | test | file-I/O | `xenobot/utils/formatting/help_locales_test.go` + `xenobot/utils/xenopersona/xenopersona_test.go` | exact |
| `xenobot/utils/lexguard/bench_test.go` | test | request-response | `xenobot/utils/keyword_matcher/bench_test.go` | exact |

## Pattern Assignments

### `xenobot/utils/lexguard/types.go` (model, request-response)

**Analogs:** `xenobot/utils/namecanon/canon.go` (leaf package doc + immutable value struct), `xenobot/modules/reactions.go` (typed outcome enum + zero-value-safe result struct)

**Package doc & leaf-boundary comment pattern** (`xenobot/utils/namecanon/canon.go`, lines 1-9):
```go
// Package namecanon is the one definition of a member's canonical names for the
// AI spam-name rule: the text that is sent to the model, the names hash that
// records a baseline, and the verdict key that caches a model answer.
//
// It imports the standard library and golang.org/x/text only, keeping it a
// standalone leaf package without pulling in xenobot/config or xenobot/db,
// whose init functions connect to PostgreSQL before main. It logs nothing and
// holds no state.
package namecanon
```

**Typed enum & zero-value-clean result struct pattern** (`xenobot/modules/reactions.go`, lines 703-725):
```go
// reactionAddOutcome is what applyReactionAdd did; its zero value is added.
type reactionAddOutcome int

const (
	// reactionAdded means the reaction was stored.
	reactionAdded reactionAddOutcome = iota
	// reactionBadEmoji means the emoji is not one of Telegram's reactions; nothing was written.
	reactionBadEmoji
	// reactionExists means the keyword already has a reaction and the caller asked not to overwrite it.
	reactionExists
)

type reactionAddResult struct {
	Outcome reactionAddOutcome
	Emoji   string
	Err     error
}
```
*Copy for `lexguard`:* Export `Category` (`uint8`, `CategoryNone = 0` .. `CategoryPolicy = 12`), `Tier` (`uint8`, `TierNone = 0`, `TierA = 1`, `TierB = 2`, `TierC = 3`), and zero-PII `Result{Blocked bool, Category Category, Tier Tier}` (`D-10`, never holding raw input or matched text). Keep `types.go` stdlib-free (no external imports needed).

---

### `xenobot/utils/lexguard/normalize.go` (utility, transform)

**Analogs:**
- Primary: `xenobot/utils/namecanon/canon.go` (invisible/bidi/braille stripping + `norm.NFKC`)
- HTML tags & entities: `xenobot/utils/formatting/telegram_html.go`
- URL stripping & `@handle` distinction: `xenobot/modules/chat_send.go`
- Unicode word-rune helper: `xenobot/modules/reactions.go`

**Imports pattern** (`xenobot/utils/namecanon/canon.go`, lines 11-20; `xenobot/utils/formatting/telegram_html.go`, lines 3-9):
```go
import (
	"html"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)
```

**Invisible/bidi/control/braille-blank stripping pattern** (`xenobot/utils/namecanon/canon.go`, lines 40, 113-139):
```go
const brailleBlank = 0x2800

// canonField drops what cannot be seen, applies NFKC, collapses whitespace,
// trims, then cuts to limit runes (no cut when limit is 0).
func canonField(s string, limit int) string {
	s = dropInvisible(s)
	s = norm.NFKC.String(s)
	s = dropInvisible(s)
	s = strings.Join(strings.Fields(s), " ")
	if limit > 0 {
		s = strings.TrimSpace(cutRunes(s, limit))
	}
	return s
}

// dropInvisible removes every control (Cc), format (Cf) and default-ignorable
// rune and the Braille blank, none of which a person can see. Whitespace is
// kept, so the control characters that separate words (tab, newline) still
// collapse to one space. Marks are kept: they carry the vowels of many scripts.
func dropInvisible(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return r
		case unicode.Is(unicode.Cc, r), unicode.Is(unicode.Cf, r),
			unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r), r == brailleBlank:
			return -1
		}
		return r
	}, s)
}
```
*Adapt for `lexguard` (`LEX-02` / Pitfall 1):* Guard `norm.NFKC.String(s)` with `if !norm.NFKC.IsNormalString(s)` on the hot path, fold `unicode.ToLower` + `ё → е`, and add cluster-safe `Mn` stripping via `norm.Iter` (`norm.NFD`) that preserves precomposed Ukrainian `й` (`U+0439`) and `ї` (`U+0457`) while dropping extra Zalgo combining marks (`U+0301`, `U+0336`, etc.).

**Closed Telegram HTML tag allowlist & entity pattern** (`xenobot/utils/formatting/telegram_html.go`, lines 11-16, 32-34):
```go
// telegramHTMLTagRe matches Telegram-supported HTML tags, including optional
// attributes. It is a closed allowlist so command placeholders such as
// <keyword> or <reply/username> are not treated as markup.
var telegramHTMLTagRe = regexp.MustCompile(
	`(?i)</?(?:b|strong|i|em|u|ins|s|strike|del|code|pre|blockquote|tg-spoiler|span|tg-emoji|a)(?:\s[^>]*)?>`,
)
```
*Adapt for `lexguard` (`D-09`):* Gate on `strings.IndexByte(s, '<') >= 0`, replace block tags (`pre`, `blockquote`, `p`, `br`, `div`) with `" "` and inline tags (`b`, `strong`, `i`, `em`, `u`, `ins`, `s`, `strike`, `del`, `code`, `tg-spoiler`, `span`, `tg-emoji`, `a`) with `""` so `<b>х</b><b>у</b><b>й</b>` collapses directly while `<текст>` placeholders survive; gate `html.UnescapeString` on `strings.IndexByte(s, '&') >= 0` *after* tag stripping.

**URL stripping pattern keeping `@mentions`** (`xenobot/modules/chat_send.go`, lines 67-72):
```go
var (
	// chatLinkPattern matches the tokens Telegram would turn into a link in plain text.
	chatLinkPattern = regexp.MustCompile(`(?i)(?:https?://|tg://|www\.|t\.me/|telegram\.me/)\S*`)
	// chatHandlePattern matches an @ that starts a username-shaped token.
	chatHandlePattern = regexp.MustCompile(`@([A-Za-z0-9_])`)
)
```
*Adapt for `lexguard` (`D-09`):* Gate `chatLinkPattern` replacement with `" "` on cheap marker checks (`"://"`, `"www."`, `"t.me/"`, `"telegram.me/"`), while retaining `@mentions` in full and splitting `@user_123` on `_` so tokens inside handles are still checked.

**Unicode word-rune classification pattern** (`xenobot/modules/reactions.go`, lines 382-384):
```go
func isStaticWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}
```
*Adapt for `lexguard`:* Use `unicode.IsLetter(r) || unicode.IsDigit(r)` (with `_` treated as separator for `@pidor_123` / `f_u_c_k` tokenization and intra-token mask detection) instead of RE2 `\b`.

---

### `xenobot/utils/lexguard/lexicon_data.go` (config, transform)

**Analogs:** `xenobot/modules/reactions.go` (package-level lookup set), `xenobot/utils/xenopersona/xenopersona.go` (immutable package-level static data in a leaf package)

**Package-level static set pattern** (`xenobot/modules/reactions.go`, lines 348-360):
```go
var catStickerEmojis = map[string]struct{}{
	"🐱":   {},
	"😸":   {},
	"😹":   {},
	"😻":   {},
	"😼":   {},
	"😽":   {},
	"🙀":   {},
	"😿":   {},
	"😾":   {},
	"🐈":   {},
	"🐈‍⬛": {},
}
```

**Immutable package-level static data pattern** (`xenobot/utils/xenopersona/xenopersona.go`, lines 28-34):
```go
// staticText is built once: the persona, the separator, then the archive
// without its leading source comment.
var staticText = strings.TrimSpace(personaMD) + separator + stripLeadingComment(archiveMD)
```
*Copy for `lexguard`:* Store all 12-category canonical entries as compact static slices/tables (`tierAPrefixRules`, `tierAUnanchoredRules`, `tierBWordRules`, `tierCPhraseRules`, `safeWords`, `safePrefixes`, `maskedTokenSpecs`) with zero `TODO`/`FIXME` comments (`.golangci.yml:11` `godox`) and table-driven structure to keep `gocyclo` low (`.golangci.yml:17-21`).

---

### `xenobot/utils/lexguard/matcher.go` (service, request-response)

**Analogs:** `xenobot/utils/keyword_matcher/matcher.go` (Aho-Corasick compilation + concurrency-safe matching), `xenobot/modules/reactions.go` (UTF-8 rune boundary scanning without RE2 `\b`)

**Imports & `ahocorasick` concurrency-safe matching pattern** (`xenobot/utils/keyword_matcher/matcher.go`, lines 3-11, 46-52, 70-83):
```go
import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cloudflare/ahocorasick"
	log "github.com/sirupsen/logrus" // DO NOT copy logrus into lexguard (leaf rule)
)
```
```go
	lowerPatterns := make([]string, len(km.patterns))
	for i, pattern := range km.patterns {
		lowerPatterns[i] = strings.ToLower(pattern)
	}

	km.matcher = ahocorasick.NewStringMatcher(lowerPatterns)
```
```go
	// Matcher.Match is not safe for concurrent readers (it mutates m.counter and
	// node counters); MatchThreadSafe is the library's concurrency-safe variant.
	// The []byte conversion does not escape, so it allocates nothing and measures
	// no slower than an unsafe.StringData view; the plain copy is kept.
	hits := km.matcher.MatchThreadSafe([]byte(lowerText))
	if len(hits) == 0 {
		return "", false
	}

	firstIdx := hits[0]
	if firstIdx >= 0 && firstIdx < len(km.patterns) {
		return km.patterns[firstIdx], true
	}
	return "", false
```
*Adapt for `lexguard` (`LEX-03`, `D-11`):* Omit `log` and `sync.RWMutex` completely; build one immutable `masterAC *ahocorasick.Matcher` and parallel `ruleMeta []ruleEntry` slice in `init()` (canonicalizing patterns with the same normalizer used at runtime). On the hot path, call `masterAC.Contains(buf)` first (zero-alloc, read-only, `-race`-safe); call `masterAC.MatchThreadSafe(buf)` only when `Contains` returns `true` (`<1%` path) to look up `ruleMeta[idx]` and run `safeWords` token verification.

**UTF-8 rune boundary verification pattern** (`xenobot/modules/reactions.go`, lines 397-422):
```go
	for offset := 0; offset <= len(lowerText)-len(lowerKeyword); {
		idx := strings.Index(lowerText[offset:], lowerKeyword)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(lowerKeyword)
		beforeOK := true
		if start > 0 {
			r, _ := utf8.DecodeLastRuneInString(lowerText[:start])
			beforeOK = !isStaticWordRune(r)
		}
		afterOK := true
		if end < len(lowerText) {
			r, _ := utf8.DecodeRuneInString(lowerText[end:])
			afterOK = !isStaticWordRune(r)
		}
		if beforeOK && afterOK {
			return true
		}
		_, step := utf8.DecodeRuneInString(lowerText[start:])
		if step <= 0 {
			step = 1
		}
		offset = start + step
	}
```
*Adapt for `lexguard`:* Extract space-delimited token boundaries around `meta.Pattern` inside the space-padded `buf` when `meta.SafeCheck` is true so `"рахує"` is excused by `safeWords` while `"рахує хуйню"` still locates the second occurrence and blocks (`40-RESEARCH.md:245`).

---

### `xenobot/utils/lexguard/guard.go` (controller, request-response)

**Analogs:** `xenobot/utils/namecanon/canon.go` (pure exported entrypoint + zero-value early exit), `xenobot/utils/keyword_matcher/matcher.go` (fast-fail first match)

**Exported entrypoint & zero-value early-exit pattern** (`xenobot/utils/namecanon/canon.go`, lines 58-72):
```go
func Of(first, last, username string) (Canon, bool) {
	c := Canon{
		First:    canonField(first, maxFirstRunes),
		Last:     canonField(last, maxLastRunes),
		Username: strings.ToLower(canonUsername(username)),
	}
	if c.First == "" && c.Last == "" && c.Username == "" {
		return Canon{}, false
	}
	if c.Last == "" && c.Username == "" && strings.EqualFold(c.First, deletedAccount) {
		return Canon{}, false
	}
	c.Hash = namesHash(c)
	return c, true
}
```
*Copy for `lexguard`:*
- `Check(text string) Result`: early-return `Result{}` on empty/whitespace input, run View A → View B → View C → suspicious-token RE2, fast-failing on the first unexcused match (`D-11`).
- `CheckAny(texts ...string) Result`: iterate inputs and return the first `res.Blocked` result.
- `inspectAll(text string) []hit`: package-internal diagnostic helper (`D-11`) used by `guard_test.go` / `corpus_test.go` to verify all hits without impacting `Check`'s hot path.

---

### `xenobot/utils/lexguard/leaf_test.go` (test, file-I/O)

**Analogs:** `xenobot/utils/namecanon/leaf_test.go` (exact `go/parser` leaf guard with `golang.org/x/text`), `xenobot/utils/chatprompt/leaf_test.go` (extra allowed package path)

**Leaf import guard pattern** (`xenobot/utils/namecanon/leaf_test.go`, lines 1-49):
```go
//go:build testtools

package namecanon

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestCanonPackageIsLeaf keeps the package a leaf: the standard library and
// golang.org/x/text only. An import of xenobot/config or xenobot/db would run
// their init functions, which connect to PostgreSQL before main.
func TestCanonPackageIsLeaf(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}

	checked := 0
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		checked++
		for _, spec := range parsed.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("%s: bad import %s", name, spec.Path.Value)
			}
			// Standard library paths have no dot in their first element.
			first, _, _ := strings.Cut(path, "/")
			if strings.Contains(first, ".") && path != "golang.org/x/text" && !strings.HasPrefix(path, "golang.org/x/text/") {
				t.Errorf("%s imports %q: namecanon may import the standard library and golang.org/x/text only", name, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no non-test source files found to check")
	}
}
```
*Adapt for `lexguard`:* Rename test to `TestLexguardPackageIsLeaf` and add `path != "github.com/cloudflare/ahocorasick"` to the allowlist condition (`40-RESEARCH.md:362-366`). Note that `//go:build testtools` is the project's standard build tag for `go/parser` leaf tests and `make lint` (`run.build-tags: ["testtools"]` in `.golangci.yml:6`).

---

### `xenobot/utils/lexguard/guard_test.go` (test, request-response)

**Analogs:** `xenobot/utils/namecanon/canon_test.go` (Unicode/invisible/NFKC test vectors), `xenobot/utils/keyword_matcher/matcher_test.go` (`t.Parallel()` table-driven tests), `xenobot/utils/keyword_matcher/cache_test.go` (concurrent `-race` goroutine subtest)

**Unicode invisible/NFKC subtest pattern** (`xenobot/utils/namecanon/canon_test.go`, lines 24-90):
```go
func TestCanonForm(t *testing.T) {
	t.Run("every format and control rune is dropped", func(t *testing.T) {
		dropped := map[string]rune{
			"arabic letter mark":      0x061C,
			"left-to-right mark":      0x200E,
			"right-to-left mark":      0x200F,
			"right-to-left override":  0x202E,
			"zero-width space":        0x200B,
			"zero-width non-joiner":   0x200C,
			"zero-width joiner":       0x200D,
			"byte order mark":         0xFEFF,
			"soft hyphen":             0x00AD,
			"word joiner":             0x2060,
			// ...
		}
		for name, r := range dropped {
			in := "A" + string(r) + "b"
			// assert canonical output
		}
	})
```

**Table-driven parallel test pattern** (`xenobot/utils/keyword_matcher/matcher_test.go`, lines 46-99):
```go
func TestFirstMatch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		patterns    []string
		text        string
		wantPattern string
		wantOK      bool
	}{
		// ...
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// assert Check(tc.text)
		})
	}
}
```

**Concurrent `-race` test pattern** (`xenobot/utils/keyword_matcher/cache_test.go`, lines 75-101):
```go
	t.Run("concurrent 10 goroutines", func(t *testing.T) {
		t.Parallel()
		var wg sync.WaitGroup
		const goroutines = 10
		wg.Add(goroutines)
		for i := 0; i < goroutines; i++ {
			go func() {
				defer wg.Done()
				// exercise Check concurrently under -race
			}()
		}
		wg.Wait()
	})
```

---

### `xenobot/utils/lexguard/corpus_test.go` (test, file-I/O)

**Analogs:** `xenobot/utils/formatting/help_locales_test.go` (reading all 8 `locales/*.yml` under `//go:build testtools`), `xenobot/utils/xenopersona/xenopersona_test.go` (scanning `persona.md`/`persona_uk.md`/`archive.md`)

**Locale file iteration pattern** (`xenobot/utils/formatting/help_locales_test.go`, lines 1-31):
```go
//go:build testtools

package formatting

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestAISpamHelpRendersWithoutRawMarkdown(t *testing.T) {
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		raw, err := os.ReadFile("../../../locales/" + code + ".yml")
		if err != nil {
			t.Fatalf("read %s: %v", code, err)
		}
		var data map[string]any
		if err := yaml.Unmarshal(raw, &data); err != nil {
			t.Fatalf("parse %s: %v", code, err)
		}
```
*Adapt for `lexguard` (`LEX-04`):* Read `../../../locales/<code >.yml` (either decoding `map[string]any` via `gopkg.in/yaml.v3` — permitted in `*_test.go` because `leaf_test.go` skips `_test.go` — or scanning YAML values directly, plus reading `../xenopersona/{persona.md,persona_uk.md,archive.md}` directly via `os.ReadFile` without importing `xenopersona`). Assert `Check` returns `Blocked == false` on every shipped line/entry, and verify `Check` blocks the multilingual UK/RU/Surzhyk/EN adversarial corpus across all 12 categories.

---

### `xenobot/utils/lexguard/bench_test.go` (test, request-response)

**Analog:** `xenobot/utils/keyword_matcher/bench_test.go`

**Benchmark & parallel benchmark pattern** (`xenobot/utils/keyword_matcher/bench_test.go`, lines 15-44):
```go
func BenchmarkFirstMatch(b *testing.B) {
	km := newKeywordMatcher(benchPatterns)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, ok := km.FirstMatch(benchMessage); !ok {
			b.Fatal("expected a match")
		}
	}
}

func BenchmarkFirstMatchParallel(b *testing.B) {
	km := newKeywordMatcher(benchPatterns)
	b.ReportAllocs()
	b.ResetTimer()
	var matched atomic.Bool
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, ok := km.FirstMatch(benchMessage); ok {
				matched.Store(true)
			}
		}
	})
	if !matched.Load() {
		b.Fatal("expected a match")
	}
}
```
*Copy for `lexguard`:* Implement `BenchmarkCheckClean`, `BenchmarkCheckLongBrief`, `BenchmarkCheckObfuscated`, and a `b.RunParallel` variant using `b.ReportAllocs()`, `b.ResetTimer()`, and `for b.Loop()` (`Go 1.24+`, module targets `go 1.26.0`).

---

## Shared Patterns

### Leaf Package Isolation
**Source:** `xenobot/utils/namecanon/canon.go` (lines 1-9) + `xenobot/utils/namecanon/leaf_test.go` (lines 1-49)
**Apply to:** All non-test files (`types.go`, `normalize.go`, `lexicon_data.go`, `matcher.go`, `guard.go`)
- Non-test files may import **only** Go stdlib, `golang.org/x/text/...`, and `github.com/cloudflare/ahocorasick`.
- Never import `xenobot/config`, `xenobot/db`, `xenobot/modules`, or logging packages (`log`/`logrus`), because `xenobot/config` `init()` → `xenobot/db` `init()` connects to PostgreSQL before `main()`.
- Enforced mechanically by `//go:build testtools` `TestLexguardPackageIsLeaf` in `leaf_test.go`.

### Concurrency-Safe Immutable Aho-Corasick Matching
**Source:** `xenobot/utils/keyword_matcher/matcher.go` (lines 51, 70-83)
**Apply to:** `matcher.go`, `guard.go`, `bench_test.go`
- Compile `masterAC` once in `init()` via `ahocorasick.NewStringMatcher(patterns)` and never mutate it.
- Never call `(*ahocorasick.Matcher).Match` (mutates internal counters non-atomically and fails `go test -race`).
- Use `masterAC.Contains(buf)` for the zero-alloc read-only Stage-1 fast path, and `masterAC.MatchThreadSafe(buf)` only on Stage-1 hits to resolve `ruleMeta[idx]`.

### Pure-Go Unicode Boundary & Invisible Normalization
**Source:** `xenobot/utils/namecanon/canon.go` (lines 113-139) + `xenobot/modules/reactions.go` (lines 382-424) + `xenobot/utils/formatting/telegram_html.go` (lines 14-16) + `xenobot/modules/chat_send.go` (line 69)
**Apply to:** `normalize.go`, `lexicon_data.go`, `matcher.go`
- Never rely on RE2 `\b` for Cyrillic/Ukrainian/Russian boundaries (ASCII-only in Go RE2). Use space-padded views (`" tok1 tok2 "`) + `unicode.IsLetter`/`unicode.IsDigit` checks (`reactions.go:382-384`).
- Apply identical canonicalization (`dropInvisible` → `norm.NFKC` → `dropInvisible` → `ToLower` → cluster-safe `Mn` strip preserving `й`/`ї` → apostrophe elision → `ё→е`) to dictionary patterns at `init()` and runtime inputs.
- Strip Telegram HTML tags using the closed allowlist (`telegram_html.go:14-16`) and URLs (`chat_send.go:69`) before normalization while preserving `@mentions`.

### Linter & Zero-PII Hygiene
**Source:** `.golangci.yml` (lines 9-21) + `AGENTS.md` (lines 15-16)
**Apply to:** All `xenobot/utils/lexguard/*.go` and `*_test.go` files
- No `TODO` / `FIXME` comments (`godox` linter enabled).
- Keep functions small and table-driven (`gocyclo` threshold `20`, CI warns `> 15`; `dupl` threshold `100`).
- Zero PII: `Result` holds only `{Blocked, Category, Tier}` — never return or log raw text or matched substrings.
- All `go/parser` leaf tests and shipped-file golden tests carry `//go:build testtools` and must pass `go test -tags testtools -race -count=1 ./xenobot/utils/lexguard/...`.

## No Analog Found

All 9 planned files have direct, git-tracked codebase analogs. No unmatched files.

## Metadata

**Analog search scope:** `xenobot/utils/namecanon/`, `xenobot/utils/keyword_matcher/`, `xenobot/utils/formatting/`, `xenobot/utils/chatprompt/`, `xenobot/utils/xenopersona/`, `xenobot/modules/`, `.golangci.yml`, `AGENTS.md`
**Files scanned:** 14
**Pattern extraction date:** 2026-12-03
