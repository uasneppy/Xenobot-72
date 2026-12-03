package lexguard

import (
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const brailleBlank = 0x2800

var (
	// telegramBlockHTMLRe matches block-level Telegram HTML tags replaced with a space
	// so adjacent words across paragraph/line boundaries do not fuse.
	telegramBlockHTMLRe = regexp.MustCompile(`(?i)</?(?:pre|blockquote|p|br|div)(?:\s[^>]*)?>`)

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

// dropInvisible drops control (Cc), format (Cf), enclosing mark (Me),
// default-ignorable runes, and the Braille blank (U+2800), mapping whitespace to ASCII space.
func dropInvisible(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.Is(unicode.Cc, r), unicode.Is(unicode.Cf, r),
			unicode.Is(unicode.Me, r),
			unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r), r == brailleBlank:
			return -1
		}
		return r
	}, s)
}

// canonicalizeText removes invisible runes before and after NFKC, lowercases,
// folds ё to е, strips Mn combining marks in a cluster-safe way preserving
// precomposed й and ї regardless of Zalgo mark CCC ordering, and elides
// intra-word apostrophes.
func canonicalizeText(s string) string {
	s = dropInvisible(s)
	if !norm.NFKC.IsNormalString(s) {
		s = norm.NFKC.String(s)
	}
	s = dropInvisible(s)
	s = lowerAndFoldYo(s)
	if !isPureASCII(s) {
		s = stripCombiningMn(s)
	}
	return elideIntraWordApostrophes(s)
}

func lowerAndFoldYo(s string) string {
	return strings.Map(func(r rune) rune {
		r = unicode.ToLower(r)
		if r == 'ё' {
			return 'е'
		}
		return r
	}, s)
}

func isPureASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func stripCombiningMn(s string) string {
	var b strings.Builder
	b.Grow(len(s))

	var iter norm.Iter
	iter.InitString(norm.NFD, s)
	for !iter.Done() {
		stripClusterMn(iter.Next(), &b)
	}
	out := b.String()
	if !norm.NFC.IsNormalString(out) {
		out = norm.NFC.String(out)
	}
	return out
}

func stripClusterMn(cluster []byte, b *strings.Builder) {
	if len(cluster) == 0 {
		return
	}
	base, baseLen := utf8.DecodeRune(cluster)
	rest := cluster[baseLen:]

	if base == 'и' && clusterContainsRune(rest, '\u0306') {
		b.WriteRune('й')
		writeNonMn(rest, b)
		return
	}
	if base == 'і' && clusterContainsRune(rest, '\u0308') {
		b.WriteRune('ї')
		writeNonMn(rest, b)
		return
	}
	if !unicode.Is(unicode.Mn, base) {
		b.WriteRune(base)
	}
	writeNonMn(rest, b)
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

func writeNonMn(buf []byte, b *strings.Builder) {
	for len(buf) > 0 {
		r, size := utf8.DecodeRune(buf)
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
		buf = buf[size:]
	}
}

func isApostropheRune(r rune) bool {
	return r == '\'' || r == '\u2019' || r == '\u02BC' || r == '`' || r == '\u2018'
}

func elideIntraWordApostrophes(s string) string {
	if !strings.ContainsAny(s, "'\u2019\u02BC`\u2018") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	var prev rune
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if isApostropheRune(r) && prev != 0 && unicode.IsLetter(prev) {
			next, _ := utf8.DecodeRuneInString(s[i+size:])
			if next != utf8.RuneError && unicode.IsLetter(next) {
				i += size
				continue
			}
		}
		b.WriteRune(r)
		prev = r
		i += size
	}
	return b.String()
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
	pre := stripHTMLAndURLs(raw)
	canon := canonicalizeText(pre)
	if strings.TrimSpace(canon) == "" {
		return normalizedViews{}
	}

	tokensA := collectViewATokens(canon)
	viewA := joinPaddedTokens(tokensA)

	tokensB, coalesced, spacedSuspicious := collectViewBTokens(canon)
	var viewB []byte
	if coalesced {
		viewB = joinPaddedTokens(tokensB)
	}

	repeatSource := tokensA
	if coalesced {
		repeatSource = make([]string, 0, len(tokensA)+len(tokensB))
		repeatSource = append(repeatSource, tokensA...)
		repeatSource = append(repeatSource, tokensB...)
	}

	suspicious := extractSuspiciousTokens(canon)
	if len(spacedSuspicious) > 0 {
		suspicious = append(suspicious, spacedSuspicious...)
	}

	return normalizedViews{
		viewA:         viewA,
		viewB:         viewB,
		viewC:         collapseRuns(repeatSource, 3, 1),
		viewCDouble:   collapseRuns(repeatSource, 3, 2),
		viewCHardcore: collapseRuns(repeatSource, 2, 1),
		suspicious:    suspicious,
	}
}

func joinPaddedTokens(tokens []string) []byte {
	if len(tokens) == 0 {
		return nil
	}
	size := 1
	for _, tok := range tokens {
		size += len(tok) + 1
	}
	buf := make([]byte, 0, size)
	buf = append(buf, ' ')
	for _, tok := range tokens {
		buf = append(buf, tok...)
		buf = append(buf, ' ')
	}
	return buf
}

func isTokenRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '@' || r == '$' || r == '!'
}

func collectViewATokens(canon string) []string {
	var tokens []string
	start := -1
	for i, r := range canon {
		if isTokenRune(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			tokens = appendFoldedSegment(tokens, canon[start:i])
			start = -1
		}
	}
	if start >= 0 {
		tokens = appendFoldedSegment(tokens, canon[start:])
	}
	return tokens
}

func appendFoldedSegment(tokens []string, seg string) []string {
	seg = strings.Trim(seg, "!")
	if seg == "" {
		return tokens
	}
	if strings.IndexByte(seg, '@') >= 0 {
		tokens = appendAtTokens(tokens, seg)
	} else {
		tokens = appendFoldedPair(tokens, seg)
	}
	if strings.ContainsAny(seg, "!$@") {
		if parts := splitAlnumParts(seg); len(parts) >= 2 {
			for _, part := range parts {
				tokens = appendFoldedPair(tokens, part)
			}
		}
	}
	return tokens
}

func appendAtTokens(tokens []string, seg string) []string {
	stripped := strings.ReplaceAll(seg, "@", "")
	if stripped != "" {
		tokens = appendFoldedPair(tokens, stripped)
	}
	if shouldEmitAtAsA(seg) {
		replaced := strings.ReplaceAll(seg, "@", "a")
		if replaced != stripped {
			tokens = appendFoldedPair(tokens, replaced)
		}
	}
	return tokens
}

func shouldEmitAtAsA(seg string) bool {
	if !strings.HasPrefix(seg, "@") {
		return true
	}
	rest := seg[1:]
	if strings.HasPrefix(rest, "ss") {
		return true
	}
	for _, r := range rest {
		if unicode.IsDigit(r) || r == '$' || r == '!' || r == '@' {
			return true
		}
	}
	return false
}

func appendFoldedPair(tokens []string, tok string) []string {
	primary, secondary := foldMixedToken(tok)
	if primary != "" {
		tokens = append(tokens, primary)
	}
	if secondary != "" && secondary != primary {
		tokens = append(tokens, secondary)
	}
	return tokens
}

type scriptProfile struct {
	hasCyrillic bool
	hasLatin    bool
	hasGreek    bool
	hasDigit    bool
	hasLeetSym  bool
}

func classifyToken(tok string) scriptProfile {
	var p scriptProfile
	for _, r := range tok {
		switch {
		case unicode.Is(unicode.Cyrillic, r):
			p.hasCyrillic = true
		case unicode.Is(unicode.Latin, r):
			p.hasLatin = true
		case unicode.Is(unicode.Greek, r):
			p.hasGreek = true
		case r >= '0' && r <= '9':
			p.hasDigit = true
		case r == '$' || r == '!' || r == '@':
			p.hasLeetSym = true
		}
	}
	return p
}

func isHexLiteral(tok string) bool {
	if !strings.HasPrefix(tok, "0x") || len(tok) <= 2 {
		return false
	}
	for i := 2; i < len(tok); i++ {
		c := tok[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
		if !isHex {
			return false
		}
	}
	return true
}

func foldMixedToken(tok string) (string, string) {
	if tok == "" || isHexLiteral(tok) {
		return tok, ""
	}
	p := classifyToken(tok)
	hasLetter := p.hasCyrillic || p.hasLatin || p.hasGreek
	if !hasLetter {
		return tok, ""
	}
	if p.hasCyrillic && !p.hasLatin && !p.hasGreek && !p.hasDigit && !p.hasLeetSym {
		return tok, ""
	}
	if p.hasLatin && !p.hasCyrillic && !p.hasGreek && !p.hasDigit && !p.hasLeetSym {
		return tok, ""
	}
	if p.hasCyrillic {
		cyr := mapStringRunes(tok, foldToCyrillicRune)
		var lat string
		if p.hasLatin {
			lat = mapStringRunes(tok, foldToLatinRune)
		}
		return cyr, lat
	}
	return mapStringRunes(tok, foldToLatinRune), ""
}

func mapStringRunes(s string, fn func(rune) rune) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		b.WriteRune(fn(r))
	}
	return b.String()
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

// collectViewBTokens coalesces single-rune alphanumeric sequences separated by
// intra-token separators (run >= 2) or spaces (run >= 3), and also collects
// spaced leetspeak/masked obfuscation candidates (e.g. "x 0 й", "х * й", "f * c k").
func collectViewBTokens(canon string) ([]string, bool, []string) {
	fields := strings.Fields(canon)
	var out []string
	var spacedSuspicious []string
	var singleRun []string
	var maskedRun []string
	coalesced := false

	flushRun := func() {
		if len(singleRun) >= 3 && hasAnyLetterSlice(singleRun) {
			joined := strings.Join(singleRun, "")
			out = appendFoldedSegment(out, joined)
			coalesced = true
		} else {
			for _, ch := range singleRun {
				out = appendFoldedSegment(out, ch)
			}
		}
		for len(maskedRun) > 0 && isMaskRunField(maskedRun[len(maskedRun)-1]) {
			maskedRun = maskedRun[:len(maskedRun)-1]
		}
		if len(maskedRun) >= 3 && hasAnyLetterSlice(maskedRun) {
			joined := strings.Join(maskedRun, "")
			if isSuspiciousToken(joined) {
				spacedSuspicious = append(spacedSuspicious, joined)
			}
		}
		singleRun = singleRun[:0]
		maskedRun = maskedRun[:0]
	}

	for _, field := range fields {
		if single, ok := singleAlnumField(field); ok {
			singleRun = append(singleRun, single)
			maskedRun = append(maskedRun, single)
			continue
		}
		if isMaskRunField(field) && len(maskedRun) > 0 {
			maskedRun = append(maskedRun, field)
			continue
		}
		if isSeparatorOnlyField(field) && len(singleRun) > 0 {
			continue
		}
		flushRun()
		merged, didCoalesce := coalesceIntraChunk(field)
		if didCoalesce {
			coalesced = true
			out = append(out, collectViewATokens(merged)...)
		} else {
			out = append(out, collectViewATokens(field)...)
		}
	}
	flushRun()
	return out, coalesced, spacedSuspicious
}

func singleAlnumField(field string) (string, bool) {
	if isFormatPlaceholder(field) {
		return "", false
	}
	if len(field) == 1 && field[0] >= '0' && field[0] <= '9' {
		return field, true
	}
	trimmed := strings.TrimFunc(field, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if utf8.RuneCountInString(trimmed) != 1 {
		return "", false
	}
	r, _ := utf8.DecodeRuneInString(trimmed)
	if !unicode.IsLetter(r) {
		return "", false
	}
	return trimmed, true
}

func isMaskRunField(field string) bool {
	n := utf8.RuneCountInString(field)
	if n < 1 || n > 3 {
		return false
	}
	for _, r := range field {
		switch r {
		case '*', '#', '$', '!', '?', '@', '.', '_', '-':
		default:
			return false
		}
	}
	return true
}

func isFormatPlaceholder(field string) bool {
	core := strings.Trim(field, "()[]{}.,!?:;\"'«»*_~")
	if len(core) != 2 || core[0] != '%' {
		return false
	}
	return strings.ContainsRune("sdvfqxtpbcogeXUT", rune(core[1]))
}

func isSeparatorOnlyField(field string) bool {
	for _, r := range field {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return field != ""
}

func hasAnyLetterSlice(parts []string) bool {
	for _, p := range parts {
		for _, r := range p {
			if unicode.IsLetter(r) {
				return true
			}
		}
	}
	return false
}

func coalesceIntraChunk(chunk string) (string, bool) {
	parts := splitAlnumParts(chunk)
	if len(parts) < 2 {
		return "", false
	}
	var b strings.Builder
	var run []string
	didCoalesce := false

	flush := func() {
		if len(run) >= 2 && hasAnyLetterSlice(run) {
			for _, item := range run {
				b.WriteString(item)
			}
			didCoalesce = true
		} else {
			for idx, item := range run {
				if idx > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(item)
			}
		}
		run = run[:0]
	}

	for _, part := range parts {
		if utf8.RuneCountInString(part) == 1 {
			run = append(run, part)
			continue
		}
		flush()
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(part)
	}
	flush()
	if !didCoalesce {
		return "", false
	}
	return b.String(), true
}

func splitAlnumParts(chunk string) []string {
	var parts []string
	start := -1
	for i, r := range chunk {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			parts = append(parts, chunk[start:i])
			start = -1
		}
	}
	if start >= 0 {
		parts = append(parts, chunk[start:])
	}
	return parts
}

func collapseRuns(tokens []string, minRun, keepCount int) []byte {
	if len(tokens) == 0 {
		return nil
	}
	anyChanged := false
	collapsed := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		out, changed := collapseTokenRuns(tok, minRun, keepCount)
		if changed {
			anyChanged = true
		}
		collapsed = append(collapsed, out)
	}
	if !anyChanged {
		return nil
	}
	return joinPaddedTokens(collapsed)
}

func collapseTokenRuns(tok string, minRun, keepCount int) (string, bool) {
	var b strings.Builder
	changed := false
	var prev rune
	runLen := 0

	flushRun := func() {
		if runLen == 0 {
			return
		}
		emitCount := runLen
		if runLen >= minRun {
			emitCount = keepCount
			changed = true
		}
		for i := 0; i < emitCount; i++ {
			b.WriteRune(prev)
		}
	}

	for _, r := range tok {
		if r == prev && unicode.IsLetter(r) {
			runLen++
			continue
		}
		flushRun()
		prev = r
		runLen = 1
	}
	flushRun()
	if !changed {
		return tok, false
	}
	return b.String(), true
}

// extractSuspiciousTokens strips outer Markdown/punctuation wrappers and keeps
// only tokens that mix at least one letter with at least one intra-token mask
// character or digit.
func extractSuspiciousTokens(canon string) []string {
	var out []string
	for _, field := range strings.Fields(canon) {
		tok := strings.Trim(field, `.,!?:;"'()[]{}«»*_~`)
		if tok == "" {
			continue
		}
		if isSuspiciousToken(tok) {
			out = append(out, tok)
		}
		if strings.ContainsAny(tok, "!$@") {
			out = appendSplitSuspiciousParts(out, tok)
		}
	}
	return out
}

func appendSplitSuspiciousParts(out []string, tok string) []string {
	parts := strings.FieldsFunc(tok, func(r rune) bool {
		return r == '!' || r == '$' || r == '@'
	})
	if len(parts) < 2 {
		return out
	}
	for _, part := range parts {
		part = strings.Trim(part, `.,!?:;"'()[]{}«»*_~`)
		if part != "" && isSuspiciousToken(part) {
			out = append(out, part)
		}
	}
	return out
}

func isSuspiciousToken(tok string) bool {
	hasLetter := false
	hasMask := false
	for i, r := range tok {
		if unicode.IsLetter(r) {
			hasLetter = true
			continue
		}
		if isMaskOrDigit(r, i > 0) {
			hasMask = true
		}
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
