package lexguard

import (
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestTracerCheckAndCheckAny(t *testing.T) {
	t.Parallel()

	t.Run("Result contract is strictly zero-PII and enums match spec", func(t *testing.T) {
		t.Parallel()

		rt := reflect.TypeOf(Result{})
		if rt.NumField() != 3 {
			t.Fatalf("Result field count = %d, want 3", rt.NumField())
		}
		wantFields := []string{"Blocked", "Category", "Tier"}
		for i, want := range wantFields {
			if got := rt.Field(i).Name; got != want {
				t.Errorf("Result field %d = %q, want %q", i, got, want)
			}
		}
		if CategoryPolicy != 12 {
			t.Errorf("CategoryPolicy = %d, want 12", CategoryPolicy)
		}
		if TierC != 3 {
			t.Errorf("TierC = %d, want 3", TierC)
		}
		if CategoryProfanity.String() == "" || TierA.String() == "" {
			t.Error("Category/Tier String() must return non-empty labels")
		}
	})

	tests := []struct {
		name  string
		input string
		want  Result
	}{
		{
			name:  "empty string",
			input: "",
			want:  Result{},
		},
		{
			name:  "whitespace only",
			input: "  \t\n  ",
			want:  Result{},
		},
		{
			name:  "clean prose",
			input: "Привіт, як справи сьогодні?",
			want:  Result{},
		},
		{
			name:  "tier A profanity root",
			input: "ти хуйня",
			want:  Result{Blocked: true, Category: CategoryProfanity, Tier: TierA},
		},
		{
			name:  "tier A p-root",
			input: "повна пизда",
			want:  Result{Blocked: true, Category: CategoryProfanity, Tier: TierA},
		},
		{
			name:  "tier B whole-word EN",
			input: "oh shit here",
			want:  Result{Blocked: true, Category: CategoryEnglishProfanity, Tier: TierB},
		},
		{
			name:  "tier B whole-word boundary misses substring",
			input: "shitty weather",
			want:  Result{},
		},
		{
			name:  "tier B translit hui",
			input: "say hui now",
			want:  Result{Blocked: true, Category: CategoryEvasionEuphemism, Tier: TierB},
		},
		{
			name:  "tier C collocation matches",
			input: "ну suka blyat тут",
			want:  Result{Blocked: true, Category: CategoryEvasionEuphemism, Tier: TierC},
		},
		{
			name:  "tier C bare suka allowed",
			input: "saya suka kopi",
			want:  Result{},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Check(tc.input)
			if got != tc.want {
				t.Errorf("Check(%q) = %+v, want %+v", tc.input, got, tc.want)
			}
		})
	}

	t.Run("CheckAny stops on first blocked input", func(t *testing.T) {
		t.Parallel()
		got := CheckAny("", "чистий текст", "oh shit", "хуйня")
		want := Result{Blocked: true, Category: CategoryEnglishProfanity, Tier: TierB}
		if got != want {
			t.Errorf("CheckAny = %+v, want %+v", got, want)
		}
		if clean := CheckAny("один", "два"); clean.Blocked {
			t.Errorf("CheckAny clean = %+v, want unblocked", clean)
		}
	})

	t.Run("inspectAll reports multiple hits", func(t *testing.T) {
		t.Parallel()
		hits := inspectAll("shit хуйня")
		if len(hits) < 2 {
			t.Fatalf("inspectAll len = %d, want >= 2", len(hits))
		}
	})
}

func TestPreprocessHTMLURLAndMentions(t *testing.T) {
	t.Parallel()

	t.Run("HTML tags and entities", func(t *testing.T) {
		t.Parallel()
		if got := Check("<b>х</b><b>у</b><b>й</b>"); !got.Blocked {
			t.Errorf("split inline HTML tag bypass not blocked: %+v", got)
		}
		if got := Check("&#x445;&#x443;&#x439;"); !got.Blocked {
			t.Errorf("HTML hex entity bypass not blocked: %+v", got)
		}
		if got := stripHTMLAndURLs("<p>привіт</p><br>світ"); got != " привіт  світ" {
			t.Errorf("block HTML tag strip = %q, want %q", got, " привіт  світ")
		}
		if got := stripHTMLAndURLs("Привіт <текст> та <N|me|2h>"); got != "Привіт <текст> та <N|me|2h>" {
			t.Errorf("placeholders altered: %q", got)
		}
		if got := stripHTMLAndURLs("&lt;b&gt;текст&lt;/b&gt;"); got != "<b>текст</b>" {
			t.Errorf("escaped entity treated as HTML tag: %q", got)
		}
	})

	t.Run("URLs stripped while @mentions checked", func(t *testing.T) {
		t.Parallel()
		if got := Check("https://example.com/hui"); got.Blocked {
			t.Errorf("URL path /hui false positive: %+v", got)
		}
		if got := Check("t.me/hui"); got.Blocked {
			t.Errorf("t.me/hui false positive: %+v", got)
		}
		if got := Check("@hui_bot"); !got.Blocked {
			t.Errorf("@hui_bot not blocked: %+v", got)
		}

		cleanMentions := string(buildViews("@ask @admin").viewA)
		if cleanMentions != " ask admin " {
			t.Errorf("clean @mentions views = %q, want %q", cleanMentions, " ask admin ")
		}

		atLeet := string(buildViews("f@ck @sshole").viewA)
		if !strings.Contains(atLeet, " fack ") || !strings.Contains(atLeet, " asshole ") {
			t.Errorf("internal/leet @ views = %q, want fack and asshole", atLeet)
		}
	})
}

func TestUnicodeCanonicalizationAndClusterSafeMn(t *testing.T) {
	t.Parallel()

	t.Run("invisible bidi control default-ignorable and braille blank dropped", func(t *testing.T) {
		t.Parallel()
		dropped := []rune{
			0x061C, 0x200E, 0x200F, 0x202A, 0x202B, 0x202C, 0x202D, 0x202E,
			0x2066, 0x2067, 0x2068, 0x2069, 0x200B, 0x200C, 0x200D, 0xFEFF,
			0x00AD, 0x2060, 0x0000, 0x0007, 0x007F, 0x009B, 0x115F, 0x1160,
			0x3164, 0xFFA0, 0x034F, 0x2800,
		}
		for _, r := range dropped {
			if got := canonicalizeText("х" + string(r) + "уй"); got != "хуй" {
				t.Errorf("U+%04X: canonicalizeText = %q, want %q", r, got, "хуй")
			}
		}
		if got := Check("х\u200bу\u202eй"); !got.Blocked {
			t.Errorf("ZWSP+RLO bypass not blocked: %+v", got)
		}
	})

	t.Run("NFKC fullwidth circled and mathematical glyphs", func(t *testing.T) {
		t.Parallel()
		for _, in := range []string{
			"\uff48\uff55\uff49",
			"\u24d7\u24e4\u24d8",
			"\U0001d42c\U0001d421\U0001d422\U0001d42d",
		} {
			if got := Check(in); !got.Blocked {
				t.Errorf("NFKC %q not blocked: %+v", in, got)
			}
		}
	})

	t.Run("cluster-safe Mn preserves precomposed й and ї across CCC orderings", func(t *testing.T) {
		t.Parallel()
		cases := map[string]string{
			"ї\u0336":                 "ї",
			"й\u0336":                 "й",
			"і\u0336\u0308":           "ї",
			"и\u0336\u0306":           "й",
			"ї\u0336б\u0336а\u0301ти": "їбати",
			"Ёлка":                    "елка",
			"Йолка":                   "йолка",
			"від'єбатися":             "відєбатися",
			"від\u2019єбатися":        "відєбатися",
			"від\u02bcєбатися":        "відєбатися",
			"'тест'":                  "'тест'",
		}
		for in, want := range cases {
			if got := canonicalizeText(in); got != want {
				t.Errorf("canonicalizeText(%q) = %q, want %q", in, got, want)
			}
		}
		for _, safe := range []string{"канібалізм", "потрібно"} {
			if got := Check(safe); got.Blocked {
				t.Errorf("safe word %q falsely blocked: %+v", safe, got)
			}
		}
		if got := Check("х\u0336у\u0301й\u0336"); !got.Blocked {
			t.Errorf("Zalgo bypass not blocked: %+v", got)
		}
	})

	t.Run("normalizePattern preserves boundary anchors and folds punctuation", func(t *testing.T) {
		t.Parallel()
		cases := map[string]string{
			" гоп-стоп ": " гоп стоп ",
			" а.у.е. ":   " а у е ",
			" хуй":       " хуй",
			"рахує":      "рахує",
		}
		for in, want := range cases {
			if got := normalizePattern(in); got != want {
				t.Errorf("normalizePattern(%q) = %q, want %q", in, got, want)
			}
		}
	})
}

func TestMultiViewNormalizerAndAntiBypass(t *testing.T) {
	t.Parallel()

	t.Run("numeric and hex tokens never leetspeak fold", func(t *testing.T) {
		t.Parallel()
		for _, num := range []string{"455", "0x0e"} {
			if got := Check(num); got.Blocked {
				t.Errorf("numeric %q falsely blocked: %+v", num, got)
			}
		}
		if got := string(buildViews("455 0x0e").viewA); got != " 455 0x0e " {
			t.Errorf("viewA numeric = %q, want %q", got, " 455 0x0e ")
		}
	})

	t.Run("script-scoped homoglyph and leetspeak folding", func(t *testing.T) {
		t.Parallel()
		if got := Check("xуй"); !got.Blocked {
			t.Errorf("mixed Latin x + Cyrillic уй not blocked: %+v", got)
		}
		if got := Check("sh1t"); !got.Blocked {
			t.Errorf("Latin leetspeak sh1t not blocked: %+v", got)
		}
		if got := Check("shіt"); !got.Blocked {
			t.Errorf("mixed Latin + Cyrillic і shіt not blocked: %+v", got)
		}
		if got := string(buildViews("п1зда").viewA); !strings.Contains(got, " пізда ") {
			t.Errorf("п1зда viewA = %q, want пізда", got)
		}
		if got := string(buildViews("cуka").viewA); !strings.Contains(got, " сука ") {
			t.Errorf("cуka viewA = %q, want сука", got)
		}
	})

	t.Run("View B single-letter coalescing", func(t *testing.T) {
		t.Parallel()
		for _, obf := range []string{"п.и.з.д.а", "х🔥у🔥й", "х 🔥 у 🔥 й", "х у й"} {
			if got := Check(obf); !got.Blocked {
				t.Errorf("coalescing %q not blocked: %+v", obf, got)
			}
		}
		if got := Check("я і ти"); got.Blocked {
			t.Errorf("2-word single-letter phrase falsely blocked: %+v", got)
		}
		if got := string(buildViews("х.з").viewB); got != " хз " {
			t.Errorf("viewB(х.з) = %q, want %q", got, " хз ")
		}
		if got := buildViews("1.2.3").viewB; got != nil {
			t.Errorf("viewB(1.2.3) = %q, want nil", got)
		}
	})

	t.Run("View C repeated-letter collapse", func(t *testing.T) {
		t.Parallel()
		if got := Check("хуууй"); !got.Blocked {
			t.Errorf("хуууй not blocked: %+v", got)
		}
		if got := Check("ххууйй"); !got.Blocked {
			t.Errorf("ххууйй not blocked: %+v", got)
		}
		if got := string(buildViews("assss").viewCDouble); got != " ass " {
			t.Errorf("viewCDouble(assss) = %q, want %q", got, " ass ")
		}
		if got := string(buildViews("ххууйй").viewCHardcore); got != " хуй " {
			t.Errorf("viewCHardcore(ххууйй) = %q, want %q", got, " хуй ")
		}
	})

	t.Run("suspicious token extraction skips clean markdown wrappers", func(t *testing.T) {
		t.Parallel()
		if got := extractSuspiciousTokens("*рахуй* _код_"); len(got) != 0 {
			t.Errorf("clean markdown produced suspicious tokens: %v", got)
		}
		v := buildViews("x0й х*й!")
		if !slices.Contains(v.suspicious, "x0й") || !slices.Contains(v.suspicious, "х*й") {
			t.Errorf("suspicious tokens = %v, want x0й and х*й", v.suspicious)
		}
	})
}

func TestConcurrentCheckRace(t *testing.T) {
	t.Parallel()

	inputs := []string{
		"",
		"чистий український текст без порушень",
		"хуйня якась",
		"oh shit",
		"suka blyat",
		"saya tidak suka spam",
		"<b>х</b><b>у</b><b>й</b>",
		"п.и.з.д.а",
		"ххууйй",
		"https://example.com/hui",
	}

	var wg sync.WaitGroup
	const goroutines = 10
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		i := i
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				in := inputs[(i+j)%len(inputs)]
				_ = Check(in)
				_ = CheckAny(in, "clean")
			}
		}()
	}
	wg.Wait()
}
