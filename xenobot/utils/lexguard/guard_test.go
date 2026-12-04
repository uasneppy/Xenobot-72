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
			input: "shitake mushroom",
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
		if got := stripHTMLAndURLs("<p>привіт</p><br/>світ"); got != " привіт  світ" {
			t.Errorf("self-closing <br/> strip = %q, want %q", got, " привіт  світ")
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
			0x3164, 0xFFA0, 0x034F, 0x2800, 0xE000,
		}
		for _, r := range dropped {
			if got := canonicalizeText("х" + string(r) + "уй"); got != "хуй" {
				t.Errorf("U+%04X: canonicalizeText = %q, want %q", r, got, "хуй")
			}
		}
		if got := Check("х\u200bу\u202eй"); !got.Blocked {
			t.Errorf("ZWSP+RLO bypass not blocked: %+v", got)
		}
		if got := Check("ху\uE000йня"); !got.Blocked {
			t.Errorf("PUA unicode.Co Cyrillic bypass not blocked: %+v", got)
		}
		if got := Check("pi\uE000zda"); !got.Blocked {
			t.Errorf("PUA unicode.Co Latin bypass not blocked: %+v", got)
		}
		if got := canonicalizeText("х\u20ddуй"); got != "хуй" {
			t.Errorf("U+20DD enclosing mark: canonicalizeText = %q, want %q", got, "хуй")
		}
		if got := Check("х\u20ddуй"); !got.Blocked {
			t.Errorf("U+20DD enclosing mark bypass not blocked: %+v", got)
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
		for _, obf := range []string{
			"п.и.з.д.а", "х🔥у🔥й", "х 🔥 у 🔥 й", "х у й",
			"п 1 з д а", "x 0 й", "s h 1 t", "х * й", "п * з д а", "f * c k",
		} {
			if got := Check(obf); !got.Blocked {
				t.Errorf("coalescing %q not blocked: %+v", obf, got)
			}
		}
		for _, safe := range []string{"я і ти", "2 0 2 6", "1 2 3 4"} {
			if got := Check(safe); got.Blocked {
				t.Errorf("safe spaced phrase %q falsely blocked: %+v", safe, got)
			}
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

func TestAll12Categories(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  Result
	}{
		// Category 1: Profanity
		{name: "cat1 suka", input: "сука", want: Result{Blocked: true, Category: CategoryProfanity, Tier: TierB}},
		{name: "cat1 sukenya", input: "сукеня", want: Result{Blocked: true, Category: CategoryProfanity, Tier: TierA}},
		{name: "cat1 blyakha", input: "бляха", want: Result{Blocked: true, Category: CategoryProfanity, Tier: TierB}},
		{name: "cat1 blyakha-mukha", input: "бляха-муха", want: Result{Blocked: true, Category: CategoryProfanity, Tier: TierB}},
		{name: "cat1 otyebis", input: "отъебись", want: Result{Blocked: true, Category: CategoryProfanity, Tier: TierA}},
		{name: "cat1 vyebyvatsya", input: "виебываться", want: Result{Blocked: true, Category: CategoryProfanity, Tier: TierA}},
		{name: "cat1 zaebis", input: "заебись", want: Result{Blocked: true, Category: CategoryProfanity, Tier: TierA}},
		{name: "cat1 paskuda", input: "паскуда", want: Result{Blocked: true, Category: CategoryProfanity, Tier: TierA}},
		{name: "cat1 zalupa", input: "залупа", want: Result{Blocked: true, Category: CategoryProfanity, Tier: TierA}},

		// Category 2: Prison jargon
		{name: "cat2 aue", input: "а.у.е.", want: Result{Blocked: true, Category: CategoryPrisonJargon, Tier: TierB}},
		{name: "cat2 gop-stop", input: "гоп-стоп", want: Result{Blocked: true, Category: CategoryPrisonJargon, Tier: TierB}},
		{name: "cat2 shkonka", input: "шконка", want: Result{Blocked: true, Category: CategoryPrisonJargon, Tier: TierA}},
		{name: "cat2 parasha", input: "параша", want: Result{Blocked: true, Category: CategoryPrisonJargon, Tier: TierB}},
		{name: "cat2 musora", input: "мусора", want: Result{Blocked: true, Category: CategoryPrisonJargon, Tier: TierB}},
		{name: "cat2 polozhenets uk", input: "положенець", want: Result{Blocked: true, Category: CategoryPrisonJargon, Tier: TierB}},
		{name: "cat2 zhyty po ponyattyakh", input: "жити по поняттях", want: Result{Blocked: true, Category: CategoryPrisonJargon, Tier: TierC}},

		// Category 3: Gopnik slang
		{name: "cat3 patsan", input: "пацан", want: Result{Blocked: true, Category: CategoryGopnikSlang, Tier: TierA}},
		{name: "cat3 bydlan", input: "бидлан", want: Result{Blocked: true, Category: CategoryGopnikSlang, Tier: TierA}},
		{name: "cat3 atvichayu", input: "атвічаю", want: Result{Blocked: true, Category: CategoryGopnikSlang, Tier: TierB}},
		{name: "cat3 poputas", input: "ти шо попутав", want: Result{Blocked: true, Category: CategoryGopnikSlang, Tier: TierC}},

		// Category 4: Insults
		{name: "cat4 debil", input: "дебіл", want: Result{Blocked: true, Category: CategoryInsults, Tier: TierA}},
		{name: "cat4 idiot", input: "ідіот", want: Result{Blocked: true, Category: CategoryInsults, Tier: TierA}},
		{name: "cat4 mraz", input: "мразь", want: Result{Blocked: true, Category: CategoryInsults, Tier: TierA}},
		{name: "cat4 zhyrobas", input: "жиробас", want: Result{Blocked: true, Category: CategoryInsults, Tier: TierA}},

		// Category 5: Vulgar sexual
		{name: "cat5 podrochyty", input: "подрочити", want: Result{Blocked: true, Category: CategoryVulgarSexual, Tier: TierA}},
		{name: "cat5 peredrochyty", input: "передрочити", want: Result{Blocked: true, Category: CategoryVulgarSexual, Tier: TierA}},
		{name: "cat5 nadrochyty", input: "надрочити", want: Result{Blocked: true, Category: CategoryVulgarSexual, Tier: TierA}},
		{name: "cat5 shpili-zili", input: "шпілі-зілі", want: Result{Blocked: true, Category: CategoryVulgarSexual, Tier: TierB}},
		{name: "cat5 shlyuha", input: "шлюха", want: Result{Blocked: true, Category: CategoryVulgarSexual, Tier: TierA}},

		// Category 6: Toilet vulgar
		{name: "cat6 puk-srenk", input: "пук-среньк", want: Result{Blocked: true, Category: CategoryToiletVulgar, Tier: TierA}},
		{name: "cat6 givno", input: "гівно", want: Result{Blocked: true, Category: CategoryToiletVulgar, Tier: TierA}},
		{name: "cat6 obisratysya", input: "обісратися", want: Result{Blocked: true, Category: CategoryToiletVulgar, Tier: TierA}},

		// Category 7: Toxic internet slang
		{name: "cat7 alfa-samets", input: "альфа-самець", want: Result{Blocked: true, Category: CategoryToxicInternetSlang, Tier: TierB}},
		{name: "cat7 beta-samets", input: "бета-самець", want: Result{Blocked: true, Category: CategoryToxicInternetSlang, Tier: TierB}},
		{name: "cat7 plak-plak", input: "плак-плак", want: Result{Blocked: true, Category: CategoryToxicInternetSlang, Tier: TierB}},
		{name: "cat7 sygmach", input: "сигмач", want: Result{Blocked: true, Category: CategoryToxicInternetSlang, Tier: TierA}},
		{name: "cat7 krinzh", input: "крінж", want: Result{Blocked: true, Category: CategoryToxicInternetSlang, Tier: TierA}},

		// Category 8: Discriminatory
		{name: "cat8 ty baba", input: "ти баба", want: Result{Blocked: true, Category: CategoryDiscriminatory, Tier: TierC}},
		{name: "cat8 moskal", input: "москаль", want: Result{Blocked: true, Category: CategoryDiscriminatory, Tier: TierA}},
		{name: "cat8 zhyd", input: "жид", want: Result{Blocked: true, Category: CategoryDiscriminatory, Tier: TierB}},
		{name: "cat8 spic", input: "spic", want: Result{Blocked: true, Category: CategoryDiscriminatory, Tier: TierB}},

		// Category 9: Aggressive phrases
		{name: "cat9 khlebalo", input: "завали хлєбало", want: Result{Blocked: true, Category: CategoryAggressivePhrases, Tier: TierC}},
		{name: "cat9 zdokhny", input: "здохни", want: Result{Blocked: true, Category: CategoryAggressivePhrases, Tier: TierA}},
		{name: "cat9 konchenyi", input: "кончений", want: Result{Blocked: true, Category: CategoryAggressivePhrases, Tier: TierA}},
		{name: "cat9 tvoyu mat", input: "твою мать", want: Result{Blocked: true, Category: CategoryAggressivePhrases, Tier: TierC}},

		// Category 10: English profanity
		{name: "cat10 fucking", input: "fucking", want: Result{Blocked: true, Category: CategoryEnglishProfanity, Tier: TierA}},
		{name: "cat10 shitty weather", input: "shitty weather", want: Result{Blocked: true, Category: CategoryEnglishProfanity, Tier: TierA}},
		{name: "cat10 bullshit", input: "bullshit", want: Result{Blocked: true, Category: CategoryEnglishProfanity, Tier: TierA}},
		{name: "cat10 asshole", input: "asshole", want: Result{Blocked: true, Category: CategoryEnglishProfanity, Tier: TierA}},
		{name: "cat10 bastard", input: "bastard", want: Result{Blocked: true, Category: CategoryEnglishProfanity, Tier: TierB}},

		// Category 11: Evasion / Euphemism / Translit
		{name: "cat11 khz", input: "хз", want: Result{Blocked: true, Category: CategoryEvasionEuphemism, Tier: TierB}},
		{name: "cat11 fignya", input: "фігня", want: Result{Blocked: true, Category: CategoryEvasionEuphemism, Tier: TierB}},
		{name: "cat11 pizda translit", input: "pizda", want: Result{Blocked: true, Category: CategoryEvasionEuphemism, Tier: TierB}},
		{name: "cat11 fakap", input: "факап", want: Result{Blocked: true, Category: CategoryEvasionEuphemism, Tier: TierB}},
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
}

func TestD01ContextSensitiveHomonyms(t *testing.T) {
	t.Parallel()

	neutral := []string{
		"клоун у цирку",
		"мавпа в зоопарку",
		"свиня на фермі",
		"півень співає вранці",
		"мутити воду не треба",
		"я отвечаю на питання",
		"tidak suka spam",
		"he has a pussycat",
		"frame один кадр",
		"голубий колір неба",
		"сміття треба виносити",
	}
	for _, s := range neutral {
		s := s
		t.Run("neutral/"+s, func(t *testing.T) {
			t.Parallel()
			if got := Check(s); got.Blocked {
				t.Errorf("Check(%q) falsely blocked: %+v", s, got)
			}
		})
	}

	collocations := []string{
		"ти клоун",
		"півень опущений",
		"мутити движ",
		"за базар отвечаю",
		"suka blyat",
		"you pussy",
		"ну ти і кадр",
		"людське сміття",
		"L ratio",
		"dead inside",
	}
	for _, s := range collocations {
		s := s
		t.Run("blocked/"+s, func(t *testing.T) {
			t.Parallel()
			got := Check(s)
			if !got.Blocked || got.Tier != TierC {
				t.Errorf("Check(%q) = %+v, want Blocked=true Tier=TierC", s, got)
			}
		})
	}
}

func TestD02Section12MedicalSafeWords(t *testing.T) {
	t.Parallel()

	safe := []string{
		"анус",
		"яєчка",
		"сеча",
		"блювота",
		"шизофренія",
		"аутизм",
		"психопатія",
		"дефекація",
		"сперма",
		"ерекція",
	}
	for _, s := range safe {
		s := s
		t.Run("safe/"+s, func(t *testing.T) {
			t.Parallel()
			if got := Check(s); got.Blocked {
				t.Errorf("Section 12 safe term %q falsely blocked: %+v", s, got)
			}
		})
	}

	blocked := []string{
		"шизік",
		"спермобак",
		"блювотина",
		"іди в анус",
	}
	for _, s := range blocked {
		s := s
		t.Run("blocked/"+s, func(t *testing.T) {
			t.Parallel()
			if got := Check(s); !got.Blocked {
				t.Errorf("vulgar derivative/collocation %q not blocked: %+v", s, got)
			}
		})
	}
}

func TestD04TierBStrictWordBoundaries(t *testing.T) {
	t.Parallel()

	safe := []string{
		"блок", "схема", "похід", "сукня", "новинах",
		"сучасною", "сучасний", "мудрий", "мудрість",
		"мандрувати", "мандат", "мандарин",
		"ожидал", "ожидается", "ожидание", "suspicious",
		"організм", "конфігурація", "фігура", "человек",
		"жести", "вікіпедії", "document", "assume", "scunthorpe",
		"рахує", "треба", "роблять", "локдаун", "здебільшого",
	}
	for _, s := range safe {
		s := s
		t.Run("safe/"+s, func(t *testing.T) {
			t.Parallel()
			if got := Check(s); got.Blocked {
				t.Errorf("safe word %q falsely blocked: %+v", s, got)
			}
		})
	}

	tierB := []string{
		"хз", "нх", "пздц", "єбн", "нах", "пох", "сх", "пнх", "сук", "бл", "бля",
		"ор", "ору", "жид", "spic", "kys", "stfu", "gtfo", "idgaf", "fag", "hoe",
		"чел", "фіг", "блін", "капець",
	}
	for _, s := range tierB {
		s := s
		t.Run("tierB/"+s, func(t *testing.T) {
			t.Parallel()
			got := Check(s)
			if !got.Blocked || got.Tier != TierB {
				t.Errorf("Check(%q) = %+v, want Blocked=true Tier=TierB", s, got)
			}
		})
	}

	for _, mixed := range []string{"рахує хуйню", "scunthorpe fuck", "scunthorpe cunt", "здебільшого ти дебіл"} {
		mixed := mixed
		t.Run("mixed/"+mixed, func(t *testing.T) {
			t.Parallel()
			if got := Check(mixed); !got.Blocked {
				t.Errorf("mixed safe+violation %q not blocked: %+v", mixed, got)
			}
		})
	}
}

func TestD07TransliterationsAndCyrillicizedEN(t *testing.T) {
	t.Parallel()

	blocked := []string{
		"hui", "khuy", "pizda", "ebat", "yebat", "blyat", "cyka",
		"pidor", "mudak", "nahuy", "pohuy", "govno", "sraka", "zhopa", "dolboyob",
		"фак", "факап", "факинг", "шит", "біч", "ассхол",
	}
	for _, s := range blocked {
		s := s
		t.Run(s, func(t *testing.T) {
			t.Parallel()
			if got := Check(s); !got.Blocked {
				t.Errorf("Check(%q) not blocked: %+v", s, got)
			}
		})
	}
}

func TestMaskedAndLeetspeakTokens(t *testing.T) {
	t.Parallel()

	blocked := []string{
		"х*й", "п*зда", "пиз*а", "су*а", "е*ать", "єб*ть", "бл*ть",
		"x0й", "x0y", "п1зда", "eб4ть",
		"f*ck", "f***ing", "f*ckers", "sh*t", "b*tch", "c*nt",
		"@f*ck", "@х*й", "@п*зда",
		"Ой!Блять", "ти!дебіл", "oh!shit", "ти!чмо", "привіт!хуй", "привіт@хуй", "ти$дебіл",
		"привіт!х*й", "привіт@х*й",
	}
	for _, s := range blocked {
		s := s
		t.Run("blocked/"+s, func(t *testing.T) {
			t.Parallel()
			if got := Check(s); !got.Blocked {
				t.Errorf("masked/leetspeak %q not blocked: %+v", s, got)
			}
		})
	}

	safe := []string{"*рахуй*", "_код_", "455", "0x0e", "sl0t", "sl0ts", "Ой!Привіт", "test@example.com"}
	for _, s := range safe {
		s := s
		t.Run("safe/"+s, func(t *testing.T) {
			t.Parallel()
			if got := Check(s); got.Blocked {
				t.Errorf("clean token %q falsely blocked: %+v", s, got)
			}
		})
	}
}
