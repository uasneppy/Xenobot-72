package lexguard

import (
	"bytes"
	"html"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	brailleBlank        = 0x2800
	maxPooledScratchCap = 64 * 1024
)

var (
	// telegramBlockHTMLRe matches block-level Telegram HTML tags replaced with a space
	// so adjacent words across paragraph/line boundaries do not fuse.
	telegramBlockHTMLRe = regexp.MustCompile(`(?i)</?(?:pre|blockquote|p|br|div)(?:\s[^>]*)?/?>`)

	// telegramInlineHTMLRe matches inline Telegram HTML tags from a closed allowlist
	// replaced with "" so split-tag obfuscation (e.g. <b>х</b><b>у</b><b>й</b>) collapses,
	// while command/locale placeholders such as <текст> or <N|me|2h> stay intact.
	telegramInlineHTMLRe = regexp.MustCompile(
		`(?i)</?(?:b|strong|i|em|u|ins|s|strike|del|code|tg-spoiler|span|tg-emoji|a)(?:\s[^>]*)?>`,
	)

	// urlStripRe matches raw URLs stripped before matching while leaving @mentions intact.
	urlStripRe = regexp.MustCompile(`(?i)(?:https?://|tg://|www\.|t\.me/|telegram\.me/)\S*`)
)

type normalizedViews struct {
	viewA         []byte
	viewB         []byte
	viewC         []byte
	viewCDouble   []byte
	viewCHardcore []byte
	suspicious    []string
}

type checkScratch struct {
	buf1       []byte
	buf2       []byte
	canonBuf   []byte
	viewA      []byte
	viewB      []byte
	viewC      []byte
	viewCDbl   []byte
	viewCHard  []byte
	tmpTok1    []byte
	tmpTok2    []byte
	tmpTok3    []byte
	tmpTok4    []byte
	tmpTok5    []byte
	chunkBuf   []byte
	partSpans  [][2]int
	runAlnum   [][]byte
	runMask    [][]byte
	chunkRun   [][]byte
	suspicious []string
	normIter   norm.Iter
}

var scratchPool = sync.Pool{
	New: func() any {
		return &checkScratch{}
	},
}

func getScratch() *checkScratch {
	sc := scratchPool.Get().(*checkScratch)
	sc.suspicious = sc.suspicious[:0]
	sc.runAlnum = sc.runAlnum[:0]
	sc.runMask = sc.runMask[:0]
	sc.chunkRun = sc.chunkRun[:0]
	return sc
}

func putScratch(sc *checkScratch) {
	if cap(sc.canonBuf) > maxPooledScratchCap ||
		cap(sc.buf1) > maxPooledScratchCap ||
		cap(sc.buf2) > maxPooledScratchCap ||
		cap(sc.viewA) > maxPooledScratchCap ||
		cap(sc.viewB) > maxPooledScratchCap {
		return
	}
	clear(sc.suspicious)
	clear(sc.runAlnum)
	clear(sc.runMask)
	clear(sc.chunkRun)
	scratchPool.Put(sc)
}

// stripHTMLAndURLs strips Telegram HTML tags (block to space, inline to empty),
// decodes HTML entities after tag stripping, and removes raw URLs while leaving
// @mentions and locale placeholders (<текст>, <N|me|2h>) intact.
func stripHTMLAndURLs(s string) string {
	if strings.IndexByte(s, '<') >= 0 {
		s = telegramBlockHTMLRe.ReplaceAllString(s, " ")
		s = telegramInlineHTMLRe.ReplaceAllString(s, "")
	}
	if strings.IndexByte(s, '&') >= 0 {
		s = html.UnescapeString(s)
	}
	if hasURLMarker(s) {
		s = urlStripRe.ReplaceAllString(s, " ")
	}
	return s
}

func hasURLMarker(s string) bool {
	if strings.Contains(s, "://") {
		return true
	}
	if strings.IndexByte(s, '.') < 0 {
		return false
	}
	return containsASCIIFold(s, "www.") ||
		containsASCIIFold(s, "t.me/") ||
		containsASCIIFold(s, "telegram.me/")
}

func containsASCIIFold(s, sub string) bool {
	n := len(sub)
	if len(s) < n {
		return false
	}
	for i := 0; i <= len(s)-n; i++ {
		if strings.EqualFold(s[i:i+n], sub) {
			return true
		}
	}
	return false
}

func isDroppedInvisible(r rune) bool {
	return unicode.Is(unicode.Cc, r) ||
		unicode.Is(unicode.Cf, r) ||
		unicode.Is(unicode.Co, r) ||
		unicode.Is(unicode.Me, r) ||
		unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) ||
		r == brailleBlank
}

// dropInvisibleBytesInto copies src into dst while dropping control (Cc),
// format (Cf), private-use (Co), enclosing mark (Me), default-ignorable runes,
// and the Braille blank (U+2800), mapping whitespace to ASCII space.
func dropInvisibleBytesInto(src, dst []byte) []byte {
	for i := 0; i < len(src); {
		b := src[i]
		if b < utf8.RuneSelf {
			switch {
			case b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f':
				dst = append(dst, ' ')
			case b < 0x20 || b == 0x7f:
				// drop Cc control bytes
			default:
				dst = append(dst, b)
			}
			i++
			continue
		}
		r, size := utf8.DecodeRune(src[i:])
		if unicode.IsSpace(r) {
			dst = append(dst, ' ')
		} else if !isDroppedInvisible(r) {
			dst = utf8.AppendRune(dst, r)
		}
		i += size
	}
	return dst
}

// canonicalizeText removes invisible runes before and after NFKC, lowercases,
// folds ё to е, strips Mn combining marks in a cluster-safe way preserving
// precomposed й and ї regardless of Zalgo mark CCC ordering, and elides
// intra-word apostrophes.
func canonicalizeText(s string) string {
	var sc checkScratch
	return string(canonicalizeInto(s, &sc))
}

func canonicalizeInto(s string, sc *checkScratch) []byte {
	sc.buf1 = append(sc.buf1[:0], s...)
	sc.buf2 = dropInvisibleBytesInto(sc.buf1, sc.buf2[:0])
	buf := sc.buf2

	if !norm.NFKC.IsNormal(buf) {
		sc.buf1 = norm.NFKC.Append(sc.buf1[:0], buf...)
		sc.buf2 = dropInvisibleBytesInto(sc.buf1, sc.buf2[:0])
		buf = sc.buf2
	}

	sc.buf1 = lowerAndFoldYoBytes(buf, sc.buf1[:0])
	buf = sc.buf1

	if hasStrippableMarks(buf) {
		sc.buf2 = stripCombiningMnBytes(buf, sc.buf2[:0], &sc.normIter)
		buf = sc.buf2
	}

	if hasAnyApostrophe(buf) {
		sc.canonBuf = elideIntraWordApostrophesBytes(buf, sc.canonBuf[:0])
		buf = sc.canonBuf
	}
	return buf
}

func lowerAndFoldYoBytes(src, dst []byte) []byte {
	for i := 0; i < len(src); {
		b := src[i]
		if b < utf8.RuneSelf {
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			dst = append(dst, b)
			i++
			continue
		}
		r, size := utf8.DecodeRune(src[i:])
		r = unicode.ToLower(r)
		if r == 'ё' {
			r = 'е'
		}
		dst = utf8.AppendRune(dst, r)
		i += size
	}
	return dst
}

func hasStrippableMarks(buf []byte) bool {
	for i := 0; i < len(buf); {
		b := buf[i]
		if b < utf8.RuneSelf {
			i++
			continue
		}
		r, size := utf8.DecodeRune(buf[i:])
		if (r >= 0x0430 && r <= 0x044F) || r == 'і' || r == 'ї' || r == 'є' || r == 'ґ' ||
			r == '—' || r == '–' || r == '«' || r == '»' || r == '№' {
			i += size
			continue
		}
		return true
	}
	return false
}

func stripCombiningMnBytes(src, dst []byte, iter *norm.Iter) []byte {
	iter.Init(norm.NFD, src)
	for !iter.Done() {
		dst = stripClusterMnBytes(iter.Next(), dst)
	}
	if !norm.NFC.IsNormal(dst) {
		dst = norm.NFC.Bytes(dst)
	}
	return dst
}

func stripClusterMnBytes(cluster, dst []byte) []byte {
	if len(cluster) == 0 {
		return dst
	}
	base, baseLen := utf8.DecodeRune(cluster)
	rest := cluster[baseLen:]

	if base == 'и' && clusterContainsRune(rest, '\u0306') {
		dst = utf8.AppendRune(dst, 'й')
		return appendNonMn(rest, dst)
	}
	if base == 'і' && clusterContainsRune(rest, '\u0308') {
		dst = utf8.AppendRune(dst, 'ї')
		return appendNonMn(rest, dst)
	}
	if !unicode.Is(unicode.Mn, base) {
		dst = utf8.AppendRune(dst, base)
	}
	return appendNonMn(rest, dst)
}

func clusterContainsRune(buf []byte, target rune) bool {
	for len(buf) > 0 {
		r, size := utf8.DecodeRune(buf)
		if r == target {
			return true
		}
		buf = buf[size:]
	}
	return false
}

func appendNonMn(buf, dst []byte) []byte {
	for len(buf) > 0 {
		r, size := utf8.DecodeRune(buf)
		if !unicode.Is(unicode.Mn, r) {
			dst = utf8.AppendRune(dst, r)
		}
		buf = buf[size:]
	}
	return dst
}

func isApostropheRune(r rune) bool {
	return r == '\'' || r == '\u2019' || r == '\u02BC' || r == '`' || r == '\u2018'
}

func hasAnyApostrophe(buf []byte) bool {
	for i := 0; i < len(buf); i++ {
		b := buf[i]
		if b == '\'' || b == '`' {
			return true
		}
		if b >= utf8.RuneSelf {
			r, size := utf8.DecodeRune(buf[i:])
			if isApostropheRune(r) {
				return true
			}
			i += size - 1
		}
	}
	return false
}

func elideIntraWordApostrophesBytes(src, dst []byte) []byte {
	var prev rune
	for i := 0; i < len(src); {
		r, size := utf8.DecodeRune(src[i:])
		if isApostropheRune(r) && prev != 0 && unicode.IsLetter(prev) {
			next, _ := utf8.DecodeRune(src[i+size:])
			if next != utf8.RuneError && unicode.IsLetter(next) {
				i += size
				continue
			}
		}
		dst = utf8.AppendRune(dst, r)
		prev = r
		i += size
	}
	return dst
}

// normalizePattern canonicalizes a lexicon pattern at compile time, replacing
// non-alphanumeric punctuation/whitespace with single spaces while preserving
// leading and trailing space boundary anchors.
func normalizePattern(pattern string) string {
	if pattern == "" {
		return ""
	}
	first, _ := utf8.DecodeRuneInString(pattern)
	last, _ := utf8.DecodeLastRuneInString(pattern)
	leadSpace := unicode.IsSpace(first)
	trailSpace := unicode.IsSpace(last)

	canon := canonicalizeText(pattern)
	var b strings.Builder
	b.Grow(len(canon) + 2)
	if leadSpace {
		b.WriteByte(' ')
	}
	inSpace := true
	hasContent := false
	for _, r := range canon {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			inSpace = false
			hasContent = true
		} else if !inSpace && hasContent {
			b.WriteByte(' ')
			inSpace = true
		}
	}
	if !hasContent {
		return ""
	}
	out := strings.TrimRight(b.String(), " ")
	if trailSpace {
		out += " "
	}
	return out
}

func buildViews(raw string) normalizedViews {
	var sc checkScratch
	return buildViewsWithScratch(raw, &sc)
}

func buildViewsWithScratch(raw string, sc *checkScratch) normalizedViews {
	pre := dropOrdinarySpellings(stripHTMLAndURLs(raw))
	canon := canonicalizeInto(pre, sc)
	if len(bytes.TrimSpace(canon)) == 0 {
		return normalizedViews{}
	}

	sc.viewA = append(sc.viewA[:0], ' ')
	sc.viewA = collectViewATokensInto(canon, sc.viewA, sc)
	if len(sc.viewA) <= 1 {
		sc.viewA = nil
	}

	viewB, coalesced := collectViewBAndSuspicious(canon, sc)
	if !coalesced {
		viewB = nil
	}

	sc.viewC = collapseRunsBytes(sc.viewA, viewB, 3, 1, sc.viewC)
	sc.viewCDbl = collapseRunsBytes(sc.viewA, viewB, 3, 2, sc.viewCDbl)
	sc.viewCHard = collapseRunsBytes(sc.viewA, viewB, 2, 1, sc.viewCHard)

	return normalizedViews{
		viewA:         sc.viewA,
		viewB:         viewB,
		viewC:         sc.viewC,
		viewCDouble:   sc.viewCDbl,
		viewCHardcore: sc.viewCHard,
		suspicious:    sc.suspicious,
	}
}

func isTokenRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '@' || r == '$' || r == '!'
}

func collectViewATokensInto(canon, dst []byte, sc *checkScratch) []byte {
	start := -1
	for i := 0; i < len(canon); {
		b := canon[i]
		if b < utf8.RuneSelf {
			if isASCIIAlnum(b) || b == '@' || b == '$' || b == '!' {
				if start < 0 {
					start = i
				}
			} else if start >= 0 {
				dst = appendFoldedSegmentBytes(dst, canon[start:i], sc)
				start = -1
			}
			i++
			continue
		}
		r, size := utf8.DecodeRune(canon[i:])
		if isTokenRune(r) {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			dst = appendFoldedSegmentBytes(dst, canon[start:i], sc)
			start = -1
		}
		i += size
	}
	if start >= 0 {
		dst = appendFoldedSegmentBytes(dst, canon[start:], sc)
	}
	return dst
}

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func appendFoldedSegmentBytes(dst, seg []byte, sc *checkScratch) []byte {
	seg = bytes.Trim(seg, "!")
	if len(seg) == 0 {
		return dst
	}
	if bytes.IndexByte(seg, '@') >= 0 {
		dst = appendAtTokensBytes(dst, seg, sc)
	} else {
		dst = appendFoldedPairBytes(dst, seg, sc)
	}
	if bytes.ContainsAny(seg, "!$@") {
		sc.partSpans = collectAlnumSpans(seg, sc.partSpans[:0])
		if len(sc.partSpans) >= 2 {
			for _, sp := range sc.partSpans {
				dst = appendFoldedPairBytes(dst, seg[sp[0]:sp[1]], sc)
			}
		}
	}
	return dst
}

func appendAtTokensBytes(dst, seg []byte, sc *checkScratch) []byte {
	sc.tmpTok3 = stripByteInto(seg, '@', sc.tmpTok3[:0])
	if len(sc.tmpTok3) > 0 {
		dst = appendFoldedPairBytes(dst, sc.tmpTok3, sc)
	}
	if shouldEmitAtAsABytes(seg) {
		sc.tmpTok4 = replaceByteInto(seg, '@', 'a', sc.tmpTok4[:0])
		if !bytes.Equal(sc.tmpTok4, sc.tmpTok3) {
			dst = appendFoldedPairBytes(dst, sc.tmpTok4, sc)
		}
	}
	return dst
}

func stripByteInto(src []byte, drop byte, dst []byte) []byte {
	for _, b := range src {
		if b != drop {
			dst = append(dst, b)
		}
	}
	return dst
}

func replaceByteInto(src []byte, oldB, newB byte, dst []byte) []byte {
	for _, b := range src {
		if b == oldB {
			dst = append(dst, newB)
		} else {
			dst = append(dst, b)
		}
	}
	return dst
}

func shouldEmitAtAsABytes(seg []byte) bool {
	if len(seg) == 0 || seg[0] != '@' {
		return true
	}
	rest := seg[1:]
	if bytes.HasPrefix(rest, []byte("ss")) {
		return true
	}
	for _, b := range rest {
		if (b >= '0' && b <= '9') || b == '$' || b == '!' || b == '@' {
			return true
		}
	}
	return false
}

func needsMixedFold(p scriptProfile) bool {
	if !p.hasCyrillic && !p.hasLatin && !p.hasGreek {
		return false
	}
	if p.hasGreek || p.hasDigit || p.hasLeetSym {
		return true
	}
	return p.hasCyrillic && p.hasLatin
}

func appendFoldedPairBytes(dst, tok []byte, sc *checkScratch) []byte {
	if len(tok) == 0 {
		return dst
	}
	if isHexLiteralBytes(tok) || isAmountBytes(tok) || !needsMixedFold(classifyTokenBytes(tok)) {
		dst = append(dst, tok...)
		return append(dst, ' ')
	}
	p := classifyTokenBytes(tok)
	if p.hasCyrillic {
		sc.tmpTok1 = mapBytesRunes(tok, foldToCyrillicRune, sc.tmpTok1[:0])
		dst = appendTokenSpace(dst, sc.tmpTok1)
		if p.hasLatin {
			sc.tmpTok2 = mapBytesRunes(tok, foldToLatinRune, sc.tmpTok2[:0])
			if !bytes.Equal(sc.tmpTok2, sc.tmpTok1) {
				dst = appendTokenSpace(dst, sc.tmpTok2)
			}
		}
		return dst
	}
	sc.tmpTok1 = mapBytesRunes(tok, foldToLatinRune, sc.tmpTok1[:0])
	return appendTokenSpace(dst, sc.tmpTok1)
}

func appendTokenSpace(dst, tok []byte) []byte {
	if len(tok) == 0 {
		return dst
	}
	dst = append(dst, tok...)
	return append(dst, ' ')
}

type scriptProfile struct {
	hasCyrillic bool
	hasLatin    bool
	hasGreek    bool
	hasDigit    bool
	hasLeetSym  bool
}

func classifyTokenBytes(tok []byte) scriptProfile {
	var p scriptProfile
	for i := 0; i < len(tok); {
		b := tok[i]
		if b < utf8.RuneSelf {
			switch {
			case (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z'):
				p.hasLatin = true
			case b >= '0' && b <= '9':
				p.hasDigit = true
			case b == '$' || b == '!' || b == '@':
				p.hasLeetSym = true
			}
			i++
			continue
		}
		r, size := utf8.DecodeRune(tok[i:])
		switch {
		case unicode.Is(unicode.Cyrillic, r):
			p.hasCyrillic = true
		case unicode.Is(unicode.Latin, r):
			p.hasLatin = true
		case unicode.Is(unicode.Greek, r):
			p.hasGreek = true
		case unicode.IsDigit(r):
			p.hasDigit = true
		}
		i += size
	}
	return p
}

func isHexLiteralBytes(tok []byte) bool {
	if len(tok) <= 2 || tok[0] != '0' || tok[1] != 'x' {
		return false
	}
	for i := 2; i < len(tok); i++ {
		c := tok[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func mapBytesRunes(src []byte, fn func(rune) rune, dst []byte) []byte {
	for i := 0; i < len(src); {
		r, size := utf8.DecodeRune(src[i:])
		dst = utf8.AppendRune(dst, fn(r))
		i += size
	}
	return dst
}

var toCyrillicMap = map[rune]rune{
	'a': 'а', 'α': 'а',
	'b': 'в',
	'c': 'с',
	'e': 'е', 'ε': 'е',
	'h': 'н',
	'i': 'і', 'ι': 'і',
	'k': 'к', 'κ': 'к',
	'm': 'м',
	'o': 'о', 'ο': 'о',
	'p': 'р', 'ρ': 'р',
	't': 'т', 'τ': 'т',
	'x': 'х', 'χ': 'х',
	'y': 'у', 'u': 'у',
	'0': 'о', '1': 'і', '3': 'з', '4': 'а', '6': 'б',
	'@': 'а', '$': 'с',
}

func foldToCyrillicRune(r rune) rune {
	if mapped, ok := toCyrillicMap[r]; ok {
		return mapped
	}
	return r
}

var toLatinMap = map[rune]rune{
	'а': 'a', 'α': 'a',
	'с': 'c',
	'е': 'e', 'ε': 'e',
	'і': 'i', 'ι': 'i',
	'к': 'k', 'κ': 'k',
	'м': 'm',
	'о': 'o', 'ο': 'o',
	'р': 'p', 'ρ': 'p',
	'т': 't', 'τ': 't',
	'х': 'x', 'χ': 'x',
	'у': 'y',
	'0': 'o', '1': 'i', '3': 'e', '4': 'a', '5': 's', '7': 't', '8': 'b',
	'@': 'a', '$': 's', '!': 'i',
}

func foldToLatinRune(r rune) rune {
	if mapped, ok := toLatinMap[r]; ok {
		return mapped
	}
	return r
}

func nextSpaceField(buf []byte, pos int) ([]byte, int) {
	for pos < len(buf) && buf[pos] == ' ' {
		pos++
	}
	if pos >= len(buf) {
		return nil, pos
	}
	end := pos
	for end < len(buf) && buf[end] != ' ' {
		end++
	}
	return buf[pos:end], end
}

// collectViewBAndSuspicious scans whitespace-delimited fields in canon once to
// extract suspicious masked/leetspeak tokens and detect spaced or intra-chunk
// coalescing; viewB is only materialized if coalescing actually occurs.
func collectViewBAndSuspicious(canon []byte, sc *checkScratch) ([]byte, bool) {
	sc.runAlnum = sc.runAlnum[:0]
	sc.runMask = sc.runMask[:0]
	hasCoalescing := false

	for pos := 0; pos < len(canon); {
		field, nextPos := nextSpaceField(canon, pos)
		pos = nextPos
		if len(field) == 0 {
			break
		}
		collectFieldSuspicious(field, sc)

		if single, ok := singleAlnumFieldBytes(field); ok {
			sc.runAlnum = append(sc.runAlnum, single)
			sc.runMask = append(sc.runMask, single)
			continue
		}
		if isMaskRunFieldBytes(field) && len(sc.runMask) > 0 {
			sc.runMask = append(sc.runMask, field)
			continue
		}
		if isSeparatorOnlyFieldBytes(field) && len(sc.runAlnum) > 0 {
			continue
		}
		if flushSpacedCheck(sc) {
			hasCoalescing = true
		}
		if !hasCoalescing && needsCoalesceIntraChunkBytes(field, sc) {
			hasCoalescing = true
		}
	}
	if flushSpacedCheck(sc) {
		hasCoalescing = true
	}
	if !hasCoalescing {
		return nil, false
	}
	return buildViewBBytes(canon, sc), true
}

func flushSpacedCheck(sc *checkScratch) bool {
	coalesced := len(sc.runAlnum) >= 3 && hasAnyLetterByteSlices(sc.runAlnum)
	for len(sc.runMask) > 0 && isMaskRunFieldBytes(sc.runMask[len(sc.runMask)-1]) {
		sc.runMask = sc.runMask[:len(sc.runMask)-1]
	}
	if len(sc.runMask) >= 3 && hasAnyLetterByteSlices(sc.runMask) {
		sc.tmpTok1 = sc.tmpTok1[:0]
		for _, item := range sc.runMask {
			sc.tmpTok1 = append(sc.tmpTok1, item...)
		}
		if isSuspiciousTokenBytes(sc.tmpTok1) {
			sc.suspicious = append(sc.suspicious, string(sc.tmpTok1))
		}
	}
	sc.runAlnum = sc.runAlnum[:0]
	sc.runMask = sc.runMask[:0]
	return coalesced
}

func buildViewBBytes(canon []byte, sc *checkScratch) []byte {
	sc.viewB = append(sc.viewB[:0], ' ')
	sc.runAlnum = sc.runAlnum[:0]

	flush := func() {
		if len(sc.runAlnum) >= 3 && hasAnyLetterByteSlices(sc.runAlnum) {
			sc.tmpTok5 = sc.tmpTok5[:0]
			for _, item := range sc.runAlnum {
				sc.tmpTok5 = append(sc.tmpTok5, item...)
			}
			sc.viewB = appendFoldedSegmentBytes(sc.viewB, sc.tmpTok5, sc)
		} else {
			for _, ch := range sc.runAlnum {
				sc.viewB = appendFoldedSegmentBytes(sc.viewB, ch, sc)
			}
		}
		sc.runAlnum = sc.runAlnum[:0]
	}

	for pos := 0; pos < len(canon); {
		field, nextPos := nextSpaceField(canon, pos)
		pos = nextPos
		if len(field) == 0 {
			break
		}
		if single, ok := singleAlnumFieldBytes(field); ok {
			sc.runAlnum = append(sc.runAlnum, single)
			continue
		}
		if isSeparatorOnlyFieldBytes(field) && len(sc.runAlnum) > 0 {
			continue
		}
		flush()
		if merged, ok := coalesceIntraChunkBytes(field, sc); ok {
			sc.viewB = collectViewATokensInto(merged, sc.viewB, sc)
		} else {
			sc.viewB = collectViewATokensInto(field, sc.viewB, sc)
		}
	}
	flush()
	if len(sc.viewB) <= 1 {
		return nil
	}
	return sc.viewB
}

func singleAlnumFieldBytes(field []byte) ([]byte, bool) {
	if isFormatPlaceholderBytes(field) {
		return nil, false
	}
	if len(field) == 1 && field[0] >= '0' && field[0] <= '9' {
		return field, true
	}
	trimmed := trimNonAlnumBytes(field)
	if utf8.RuneCount(trimmed) != 1 {
		return nil, false
	}
	r, _ := utf8.DecodeRune(trimmed)
	if !unicode.IsLetter(r) {
		return nil, false
	}
	return trimmed, true
}

func trimNonAlnumBytes(field []byte) []byte {
	start := 0
	for start < len(field) {
		r, size := utf8.DecodeRune(field[start:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			break
		}
		start += size
	}
	end := len(field)
	for end > start {
		r, size := utf8.DecodeLastRune(field[start:end])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			break
		}
		end -= size
	}
	return field[start:end]
}

func isMaskRunFieldBytes(field []byte) bool {
	n := utf8.RuneCount(field)
	if n < 1 || n > 3 {
		return false
	}
	for _, b := range field {
		switch b {
		case '*', '#', '$', '!', '?', '@', '.', '_', '-':
		default:
			return false
		}
	}
	return true
}

func isFormatPlaceholderBytes(field []byte) bool {
	core := bytes.Trim(field, "()[]{}.,!?:;\"'«»*_~")
	if len(core) != 2 || core[0] != '%' {
		return false
	}
	return strings.IndexByte("sdvfqxtpbcogeXUT", core[1]) >= 0
}

func isSeparatorOnlyFieldBytes(field []byte) bool {
	for i := 0; i < len(field); {
		r, size := utf8.DecodeRune(field[i:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
		i += size
	}
	return len(field) > 0
}

func hasAnyLetterByteSlices(parts [][]byte) bool {
	for _, p := range parts {
		for i := 0; i < len(p); {
			r, size := utf8.DecodeRune(p[i:])
			if unicode.IsLetter(r) {
				return true
			}
			i += size
		}
	}
	return false
}

func needsCoalesceIntraChunkBytes(chunk []byte, sc *checkScratch) bool {
	sc.partSpans = collectAlnumSpans(chunk, sc.partSpans[:0])
	if len(sc.partSpans) < 2 {
		return false
	}
	runCount := 0
	hasLetter := false
	for _, sp := range sc.partSpans {
		part := chunk[sp[0]:sp[1]]
		if utf8.RuneCount(part) == 1 {
			runCount++
			r, _ := utf8.DecodeRune(part)
			if unicode.IsLetter(r) {
				hasLetter = true
			}
			if runCount >= 2 && hasLetter {
				return true
			}
		} else {
			runCount = 0
			hasLetter = false
		}
	}
	return false
}

func coalesceIntraChunkBytes(chunk []byte, sc *checkScratch) ([]byte, bool) {
	sc.partSpans = collectAlnumSpans(chunk, sc.partSpans[:0])
	if len(sc.partSpans) < 2 {
		return nil, false
	}
	sc.chunkBuf = sc.chunkBuf[:0]
	sc.chunkRun = sc.chunkRun[:0]
	didCoalesce := false

	flush := func() {
		if len(sc.chunkRun) >= 2 && hasAnyLetterByteSlices(sc.chunkRun) {
			for _, item := range sc.chunkRun {
				sc.chunkBuf = append(sc.chunkBuf, item...)
			}
			didCoalesce = true
		} else {
			for idx, item := range sc.chunkRun {
				if idx > 0 {
					sc.chunkBuf = append(sc.chunkBuf, ' ')
				}
				sc.chunkBuf = append(sc.chunkBuf, item...)
			}
		}
		sc.chunkRun = sc.chunkRun[:0]
	}

	for _, sp := range sc.partSpans {
		part := chunk[sp[0]:sp[1]]
		if utf8.RuneCount(part) == 1 {
			sc.chunkRun = append(sc.chunkRun, part)
			continue
		}
		flush()
		if len(sc.chunkBuf) > 0 {
			sc.chunkBuf = append(sc.chunkBuf, ' ')
		}
		sc.chunkBuf = append(sc.chunkBuf, part...)
	}
	flush()
	if !didCoalesce {
		return nil, false
	}
	return sc.chunkBuf, true
}

func collectAlnumSpans(chunk []byte, spans [][2]int) [][2]int {
	start := -1
	for i := 0; i < len(chunk); {
		b := chunk[i]
		if b < utf8.RuneSelf {
			if isASCIIAlnum(b) {
				if start < 0 {
					start = i
				}
			} else if start >= 0 {
				spans = append(spans, [2]int{start, i})
				start = -1
			}
			i++
			continue
		}
		r, size := utf8.DecodeRune(chunk[i:])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			spans = append(spans, [2]int{start, i})
			start = -1
		}
		i += size
	}
	if start >= 0 {
		spans = append(spans, [2]int{start, len(chunk)})
	}
	return spans
}

func collapseRunsBytes(viewA, viewB []byte, minRun, keepCount int, dst []byte) []byte {
	if !hasRepeatedLetterRunBytes(viewA, minRun) && !hasRepeatedLetterRunBytes(viewB, minRun) {
		return nil
	}
	dst = append(dst[:0], ' ')
	dst = appendCollapsedViewBytes(dst, viewA, minRun, keepCount)
	dst = appendCollapsedViewBytes(dst, viewB, minRun, keepCount)
	if len(dst) <= 1 {
		return nil
	}
	return dst
}

func hasRepeatedLetterRunBytes(buf []byte, minRun int) bool {
	if len(buf) == 0 {
		return false
	}
	var prev rune
	runLen := 0
	for i := 0; i < len(buf); {
		b := buf[i]
		if b < utf8.RuneSelf {
			if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') {
				if rune(b) == prev {
					runLen++
					if runLen >= minRun {
						return true
					}
				} else {
					prev = rune(b)
					runLen = 1
				}
			} else {
				prev = 0
				runLen = 0
			}
			i++
			continue
		}
		r, size := utf8.DecodeRune(buf[i:])
		if unicode.IsLetter(r) {
			if r == prev {
				runLen++
				if runLen >= minRun {
					return true
				}
			} else {
				prev = r
				runLen = 1
			}
		} else {
			prev = 0
			runLen = 0
		}
		i += size
	}
	return false
}

func appendCollapsedViewBytes(dst, view []byte, minRun, keepCount int) []byte {
	trimmed := bytes.TrimSpace(view)
	if len(trimmed) == 0 {
		return dst
	}
	var prev rune
	runLen := 0
	flush := func() {
		if runLen == 0 {
			return
		}
		emitCount := runLen
		if runLen >= minRun {
			emitCount = keepCount
		}
		for i := 0; i < emitCount; i++ {
			dst = utf8.AppendRune(dst, prev)
		}
		runLen = 0
		prev = 0
	}
	for i := 0; i < len(trimmed); {
		r, size := utf8.DecodeRune(trimmed[i:])
		if r == prev && unicode.IsLetter(r) {
			runLen++
		} else {
			flush()
			prev = r
			runLen = 1
		}
		i += size
	}
	flush()
	return append(dst, ' ')
}

const suspiciousTrimCutset = `.,!?:;"'()[]{}«»*_~`

// extractSuspiciousTokens strips outer Markdown/punctuation wrappers and keeps
// only tokens that mix at least one letter with at least one intra-token mask
// character or digit.
func extractSuspiciousTokens(canon string) []string {
	var sc checkScratch
	for pos := 0; pos < len(canon); {
		field, nextPos := nextSpaceField([]byte(canon), pos)
		pos = nextPos
		if len(field) == 0 {
			break
		}
		collectFieldSuspicious(field, &sc)
	}
	return sc.suspicious
}

func collectFieldSuspicious(field []byte, sc *checkScratch) {
	tok := bytes.Trim(field, suspiciousTrimCutset)
	if len(tok) == 0 {
		return
	}
	if isSuspiciousTokenBytes(tok) {
		sc.suspicious = append(sc.suspicious, string(tok))
	}
	if bytes.ContainsAny(tok, "!$@") {
		collectSplitSuspicious(tok, sc)
	}
}

func collectSplitSuspicious(tok []byte, sc *checkScratch) {
	sc.partSpans = sc.partSpans[:0]
	start := 0
	for i := 0; i <= len(tok); i++ {
		if i < len(tok) && tok[i] != '!' && tok[i] != '$' && tok[i] != '@' {
			continue
		}
		raw := tok[start:i]
		trimmedLeft := bytes.TrimLeft(raw, suspiciousTrimCutset)
		part := bytes.TrimRight(trimmedLeft, suspiciousTrimCutset)
		if len(part) > 0 {
			pStart := start + (len(raw) - len(trimmedLeft))
			sc.partSpans = append(sc.partSpans, [2]int{pStart, pStart + len(part)})
		}
		start = i + 1
	}
	if len(sc.partSpans) < 2 {
		return
	}
	for _, sp := range sc.partSpans {
		part := tok[sp[0]:sp[1]]
		if isSuspiciousTokenBytes(part) {
			sc.suspicious = append(sc.suspicious, string(part))
		}
	}
}

func isSuspiciousTokenBytes(tok []byte) bool {
	hasLetter := false
	hasMask := false
	for i := 0; i < len(tok); {
		b := tok[i]
		if b < utf8.RuneSelf {
			if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') {
				hasLetter = true
			} else if isMaskOrDigit(rune(b), i > 0) {
				hasMask = true
			}
			i++
			continue
		}
		r, size := utf8.DecodeRune(tok[i:])
		if unicode.IsLetter(r) {
			hasLetter = true
		} else if isMaskOrDigit(r, i > 0) {
			hasMask = true
		}
		i += size
	}
	return hasLetter && hasMask
}

func isMaskOrDigit(r rune, isInternal bool) bool {
	if r >= '0' && r <= '9' {
		return true
	}
	switch r {
	case '*', '#', '$', '!', '?', '.', '_', '-':
		return true
	case '@':
		return isInternal
	}
	return false
}
