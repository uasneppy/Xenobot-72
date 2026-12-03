// Package lexguard provides a pure, deterministic, zero-DB lexical guard for
// detecting 12 categories of forbidden vocabulary and anti-bypass obfuscations
// across Ukrainian, Russian, Surzhyk, and English text.
//
// It imports only the Go standard library, golang.org/x/text, and
// github.com/cloudflare/ahocorasick, keeping it a standalone leaf package
// without pulling in xenobot/config or xenobot/db (whose init functions connect
// to PostgreSQL before main). It logs nothing, holds no mutable state, and
// returns zero-PII verdicts.
package lexguard

// Category identifies one of the 12 lexicon categories (plus CategoryNone).
// Values 1..12 correspond directly to sections 1..12 of the forbidden lexicon.
type Category uint8

const (
	CategoryNone               Category = 0
	CategoryProfanity          Category = 1  // 1. Ненормативна лексика та матюки
	CategoryPrisonJargon       Category = 2  // 2. Тюремний, кримінальний та блатний жаргон
	CategoryGopnikSlang        Category = 3  // 3. Гопницькі та агресивно-панібратські вислови
	CategoryInsults            Category = 4  // 4. Образи та принизливі звертання
	CategoryVulgarSexual       Category = 5  // 5. Вульгарна сексуальна лексика
	CategoryToiletVulgar       Category = 6  // 6. Туалетний гумор та огидні вульгаризми
	CategoryToxicInternetSlang Category = 7  // 7. Токсичний інтернет-сленг
	CategoryDiscriminatory     Category = 8  // 8. Дискримінаційні та дегуманізуючі вислови
	CategoryAggressivePhrases  Category = 9  // 9. Агресивні та принизливі фрази
	CategoryEnglishProfanity   Category = 10 // 10. Англомовна ненормативна лексика
	CategoryEvasionEuphemism   Category = 11 // 11. Заборона обходу обмежень (скорочення/евфемізми/трансліт)
	CategoryPolicy             Category = 12 // 12. Пріоритет поведінки та винятки
)

var categoryNames = [...]string{
	CategoryNone:               "none",
	CategoryProfanity:          "profanity",
	CategoryPrisonJargon:       "prison_jargon",
	CategoryGopnikSlang:        "gopnik_slang",
	CategoryInsults:            "insults",
	CategoryVulgarSexual:       "vulgar_sexual",
	CategoryToiletVulgar:       "toilet_vulgar",
	CategoryToxicInternetSlang: "toxic_internet_slang",
	CategoryDiscriminatory:     "discriminatory",
	CategoryAggressivePhrases:  "aggressive_phrases",
	CategoryEnglishProfanity:   "english_profanity",
	CategoryEvasionEuphemism:   "evasion_euphemism",
	CategoryPolicy:             "policy",
}

// String returns a zero-PII diagnostic/metric label for the category.
func (c Category) String() string {
	if int(c) < len(categoryNames) {
		return categoryNames[c]
	}
	return "unknown"
}

// Tier identifies the matching strictness tier of a matched rule.
type Tier uint8

const (
	TierNone Tier = 0
	TierA    Tier = 1 // Unambiguous profanity/slurs/insults across inflections & derivatives
	TierB    Tier = 2 // Strict Unicode whole-word boundaries (abbreviations, euphemisms, translit, masked)
	TierC    Tier = 3 // Context-dependent homonyms & polysemous words matched only in collocations
)

var tierNames = [...]string{
	TierNone: "none",
	TierA:    "tier_a",
	TierB:    "tier_b",
	TierC:    "tier_c",
}

// String returns a zero-PII diagnostic label for the tier.
func (t Tier) String() string {
	if int(t) < len(tierNames) {
		return tierNames[t]
	}
	return "unknown"
}

// Result is the zero-PII verdict returned by Check and CheckAny.
// It intentionally excludes raw input text, normalized text, and matched substrings.
type Result struct {
	Blocked  bool
	Category Category
	Tier     Tier
}
