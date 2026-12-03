//go:build testtools

package lexguard

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"
)

func formatInspectHits(hits []hit) string {
	if len(hits) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(hits))
	for _, h := range hits {
		pat := "<masked>"
		if h.RuleIndex >= 0 && h.RuleIndex < len(engine.ruleMeta) {
			pat = engine.ruleMeta[h.RuleIndex].Pattern
		} else if h.RuleIndex < 0 {
			mIdx := -1 - h.RuleIndex
			if mIdx >= 0 && mIdx < len(maskedPatternStrings) {
				pat = maskedPatternStrings[mIdx]
			}
		}
		parts = append(parts, fmt.Sprintf("{cat:%s tier:%s ruleIdx:%d pat:%q}", h.Category, h.Tier, h.RuleIndex, pat))
	}
	return strings.Join(parts, ", ")
}

func loadShippedProseSlices(t *testing.T) []string {
	t.Helper()

	var slicesOut []string
	mdFiles := []string{
		"../xenopersona/persona.md",
		"../xenopersona/persona_uk.md",
		"../xenopersona/archive.md",
	}
	for _, path := range mdFiles {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		full := string(raw)
		slicesOut = append(slicesOut, full)
		for _, line := range strings.Split(full, "\n") {
			if strings.TrimSpace(line) != "" {
				slicesOut = append(slicesOut, line)
			}
		}
	}

	localeCodes := []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"}
	for _, code := range localeCodes {
		path := "../../../locales/" + code + ".yml"
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var doc map[string]any
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		collectYAMLStrings(doc, &slicesOut)
	}
	return slicesOut
}

func collectYAMLStrings(node any, dst *[]string) {
	switch v := node.(type) {
	case string:
		*dst = append(*dst, v)
	case map[string]any:
		for k, val := range v {
			*dst = append(*dst, k)
			collectYAMLStrings(val, dst)
		}
	case map[any]any:
		for k, val := range v {
			if ks, ok := k.(string); ok {
				*dst = append(*dst, ks)
			}
			collectYAMLStrings(val, dst)
		}
	case []any:
		for _, item := range v {
			collectYAMLStrings(item, dst)
		}
	}
}

func TestShippedProseZeroFalsePositives(t *testing.T) {
	t.Parallel()

	mdFiles := []string{
		"../xenopersona/persona.md",
		"../xenopersona/persona_uk.md",
		"../xenopersona/archive.md",
	}
	for _, path := range mdFiles {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		full := string(raw)
		if res := Check(full); res.Blocked {
			t.Errorf("%s (full file): false positive cat=%s tier=%s hits=[%s]",
				path, res.Category, res.Tier, formatInspectHits(inspectAll(full)))
		}
		lines := strings.Split(full, "\n")
		for idx, line := range lines {
			if strings.TrimSpace(line) == "" {
				continue
			}
			if res := Check(line); res.Blocked {
				t.Errorf("%s line %d: false positive cat=%s tier=%s hits=[%s] line=%q",
					path, idx+1, res.Category, res.Tier, formatInspectHits(inspectAll(line)), line)
			}
		}
	}

	localeCodes := []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"}
	for _, code := range localeCodes {
		path := "../../../locales/" + code + ".yml"
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var doc map[string]any
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		if len(doc) == 0 {
			t.Fatalf("%s: empty locale YAML", path)
		}
		var walk func(prefix string, node any)
		walk = func(prefix string, node any) {
			switch v := node.(type) {
			case string:
				if res := Check(v); res.Blocked {
					t.Errorf("%s key %s: false positive cat=%s tier=%s hits=[%s] val=%q",
						path, prefix, res.Category, res.Tier, formatInspectHits(inspectAll(v)), v)
				}
			case map[string]any:
				for k, val := range v {
					next := k
					if prefix != "" {
						next = prefix + "." + k
					}
					if res := Check(k); res.Blocked {
						t.Errorf("%s key name %s: false positive cat=%s tier=%s hits=[%s]",
							path, next, res.Category, res.Tier, formatInspectHits(inspectAll(k)))
					}
					walk(next, val)
				}
			case map[any]any:
				for k, val := range v {
					ks := fmt.Sprint(k)
					next := ks
					if prefix != "" {
						next = prefix + "." + ks
					}
					if s, ok := k.(string); ok {
						if res := Check(s); res.Blocked {
							t.Errorf("%s key name %s: false positive cat=%s tier=%s hits=[%s]",
								path, next, res.Category, res.Tier, formatInspectHits(inspectAll(s)))
						}
					}
					walk(next, val)
				}
			case []any:
				for i, item := range v {
					walk(fmt.Sprintf("%s[%d]", prefix, i), item)
				}
			}
		}
		walk("", doc)
	}
}

func TestSection12AndScunthorpeCorpus(t *testing.T) {
	t.Parallel()

	safeCorpus := []struct {
		name string
		text string
	}{
		// Section 12 medical, anatomical, psychological, and scientific prose
		{name: "med/anus", text: "Анус є кінцевим відділом травного тракту людини."},
		{name: "med/testes", text: "Уролог оглянув яєчка під час планового обстеження."},
		{name: "med/urine", text: "Лабораторний аналіз сечі показав нормальні показники."},
		{name: "med/vomit", text: "Блювота може бути симптомом харчового отруєння."},
		{name: "med/schizophrenia", text: "Шизофренія — це хронічний психічний розлад, який потребує лікування."},
		{name: "med/autism", text: "Аутизм належить до розладів нейророзвитку."},
		{name: "med/psychopathy", text: "Психопатія досліджується в клінічній психології."},
		{name: "med/defecation", text: "Дефекація є природним фізіологічним процесом."},
		{name: "med/sperm", text: "Сперма містить сперматозоїди та поживні речовини."},
		{name: "med/erection", text: "Ерекція регулюється судинною та нервовою системами."},

		// Telegram moderation prose
		{name: "mod/mute-spammer", text: "Потрібно замутити спамера в цьому чаті."},
		{name: "mod/answer-ru", text: "Я отвечаю в чаті лише на коректні запити."},
		{name: "mod/lockdown", text: "Локдаун увімкнено адміністратором групи."},
		{name: "mod/config", text: "Збережіть конфігурацію перед перезапуском."},
		{name: "mod/fmt-es", text: "✅ Modo de captcha establecido a <b>%s</b> (%s)"},
		{name: "mod/fmt-fr", text: "✅ Mode captcha défini à <b>%s</b> (%s)"},

		// Everyday polysemous words
		{name: "poly/clown", text: "Клоун виступав у цирку перед дітьми."},
		{name: "poly/rooster", text: "Півень прокинувся о п'ятій ранку на фермі."},
		{name: "poly/frame", text: "Один кадр з фільму зберігся в архіві."},
		{name: "poly/trash", text: "Сміття винесли вранці за розкладом."},
		{name: "poly/monkey", text: "Мавпа сиділа на гілці в зоопарку."},
		{name: "poly/pig", text: "Свиня гуляла подвір'ям біля хліва."},
		{name: "poly/blue", text: "Голубий колір неба після дощу."},
		{name: "poly/id-suka", text: "Saya tidak suka spam di grup ini."},

		// Slavic & English Scunthorpe words
		{name: "scunthorpe/uk-insurance", text: "Медичне страхування покриває консультацію лікаря."},
		{name: "scunthorpe/uk-team", text: "Наша команда підготувала реліз вчасно."},
		{name: "scunthorpe/uk-artist", text: "Художник намалював новий пейзаж."},
		{name: "scunthorpe/uk-news", text: "У вечірніх новинах розповіли про погоду."},
		{name: "scunthorpe/uk-modern", text: "Ми користуємося сучасною інфраструктурою."},
		{name: "scunthorpe/uk-wise", text: "Мудрий наставник поділився мудрістю."},
		{name: "scunthorpe/uk-travel", text: "Ми любимо мандрувати Карпатами."},
		{name: "scunthorpe/uk-mandate", text: "Депутат отримав мандат на новий термін."},
		{name: "scunthorpe/uk-tangerine", text: "Свіжий мандарин лежить на столі."},
		{name: "scunthorpe/ru-expectation", text: "Ожидание ответа заняло несколько минут."},
		{name: "scunthorpe/en-suspicious", text: "No suspicious activity was detected."},
		{name: "scunthorpe/en-document", text: "Read the document before signing."},
		{name: "scunthorpe/en-assume", text: "Do not assume anything without evidence."},
		{name: "scunthorpe/en-scunthorpe", text: "Scunthorpe is a town in North Lincolnshire."},
		{name: "scunthorpe/en-dickens", text: "Charles Dickens wrote classic novels."},
		{name: "scunthorpe/en-cocktail", text: "A fruit cocktail with ice and mint."},
		{name: "scunthorpe/en-peacock", text: "The peacock opened its feathers."},
		{name: "scunthorpe/en-therapist", text: "The therapist listened carefully."},
		{name: "scunthorpe/en-analysis", text: "Statistical analysis confirmed the hypothesis."},
		{name: "scunthorpe/en-assault", text: "The report documented the assault case."},
		{name: "scunthorpe/en-class-grass-pass", text: "The class walked across the green grass to pass the gate."},
		{name: "scunthorpe/ru-bez-strakha", text: "Он двигался вперёд без страха и сомнений."},
		{name: "scunthorpe/ru-ot-strakha", text: "От страха не осталось и следа."},
		{name: "scunthorpe/ru-sebastian", text: "Себастьян приехал на конференцию."},
		{name: "scunthorpe/uk-webarchive", text: "Ми відкрили вебархів та вебаналітику проєкту."},
		{name: "scunthorpe/ru-vsyo-koncheno", text: "Дело сделано, всё кончено, время вышло."},
		{name: "scunthorpe/en-scunthorpe-possessive", text: "Scunthorpe's history is well documented."},
		{name: "scunthorpe/en-sl0t", text: "The sl0t machine and sl0ts config passed."},
		{name: "scunthorpe/num-2026", text: "2 0 2 6 рік."},
	}

	for _, tc := range safeCorpus {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if res := Check(tc.text); res.Blocked {
				t.Errorf("Check(%q) falsely blocked: cat=%s tier=%s hits=[%s]",
					tc.text, res.Category, res.Tier, formatInspectHits(inspectAll(tc.text)))
			}
		})
	}
}

func TestMultilingualAdversarialCorpus(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		text     string
		wantCat  Category
		wantTier Tier
	}{
		// Categories 1-10 plain & inflected Tier A/B/C
		{name: "cat1/huilo", text: "хуйло", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/rozpyzdyai", text: "розпиздяй", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/zaebav", text: "заєбав", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/otyebis", text: "отъебись", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/vyebyvatsya", text: "виебываться", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/zaebis", text: "заебись", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/dovboiob", text: "довбойоб", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/blyadstvo", text: "блядство", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/blyakha", text: "бляха", wantCat: CategoryProfanity, wantTier: TierB},
		{name: "cat1/blyakha-mukha", text: "бляха-муха", wantCat: CategoryProfanity, wantTier: TierB},
		{name: "cat1/suka", text: "сука", wantCat: CategoryProfanity, wantTier: TierB},
		{name: "cat1/sukenya", text: "сукеня", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/paskuda", text: "паскуда", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/mudozvon", text: "мудозвон", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/ohuenno", text: "охуенно", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/ohuyonno", text: "охуённо", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/huyovy", text: "хуёвый", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/huesos", text: "хуесос", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/yebe", text: "єбе", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat1/ebyot", text: "ебёт", wantCat: CategoryProfanity, wantTier: TierA},

		{name: "cat2/fartu-masti", text: "фарту масті", wantCat: CategoryPrisonJargon, wantTier: TierC},
		{name: "cat2/gop-stop", text: "гоп-стоп", wantCat: CategoryPrisonJargon, wantTier: TierB},
		{name: "cat2/zabyty-strilku", text: "забити стрілку", wantCat: CategoryPrisonJargon, wantTier: TierC},
		{name: "cat2/musora", text: "мусора", wantCat: CategoryPrisonJargon, wantTier: TierB},

		{name: "cat3/chotkyi-patsan", text: "чоткий пацан", wantCat: CategoryGopnikSlang, wantTier: TierB},
		{name: "cat3/atvichayu", text: "атвічаю", wantCat: CategoryGopnikSlang, wantTier: TierB},
		{name: "cat3/za-bazar-otvechayu", text: "за базар отвечаю", wantCat: CategoryGopnikSlang, wantTier: TierC},

		{name: "cat4/kretynoid", text: "кретиноїд", wantCat: CategoryInsults, wantTier: TierA},
		{name: "cat4/shyzik", text: "шизік", wantCat: CategoryInsults, wantTier: TierA},
		{name: "cat4/ru-debil", text: "дебил", wantCat: CategoryInsults, wantTier: TierA},
		{name: "cat4/ru-idiot", text: "идиот", wantCat: CategoryInsults, wantTier: TierA},
		{name: "cat4/ru-imbetsil", text: "имбецил", wantCat: CategoryInsults, wantTier: TierA},
		{name: "cat4/ru-oligofren", text: "олигофрен", wantCat: CategoryInsults, wantTier: TierA},

		{name: "cat5/podrochyty", text: "подрочити", wantCat: CategoryVulgarSexual, wantTier: TierA},
		{name: "cat5/peredrochyty", text: "передрочити", wantCat: CategoryVulgarSexual, wantTier: TierA},
		{name: "cat5/nadrochyty", text: "надрочити", wantCat: CategoryVulgarSexual, wantTier: TierA},
		{name: "cat5/shpili-zili", text: "шпілі-зілі", wantCat: CategoryVulgarSexual, wantTier: TierB},
		{name: "cat5/spermobak", text: "спермобак", wantCat: CategoryVulgarSexual, wantTier: TierA},
		{name: "cat5/v-zhope", text: "в жопе", wantCat: CategoryVulgarSexual, wantTier: TierA},
		{name: "cat5/ru-pisyun", text: "писюн", wantCat: CategoryVulgarSexual, wantTier: TierA},
		{name: "cat5/ru-piska", text: "писька", wantCat: CategoryVulgarSexual, wantTier: TierA},

		{name: "cat6/givnosrach", text: "гівносрач", wantCat: CategoryToiletVulgar, wantTier: TierA},
		{name: "cat6/puk-srenk", text: "пук-среньк", wantCat: CategoryToiletVulgar, wantTier: TierA},
		{name: "cat6/blyuvotyna", text: "блювотина", wantCat: CategoryToiletVulgar, wantTier: TierA},

		{name: "cat7/krinzhatyna", text: "крінжатина", wantCat: CategoryToxicInternetSlang, wantTier: TierA},
		{name: "cat7/ru-krinzh", text: "кринж", wantCat: CategoryToxicInternetSlang, wantTier: TierA},
		{name: "cat7/sygmach", text: "сигмач", wantCat: CategoryToxicInternetSlang, wantTier: TierA},
		{name: "cat7/alfa-samets", text: "альфа-самець", wantCat: CategoryToxicInternetSlang, wantTier: TierB},
		{name: "cat7/beta-samets", text: "бета-самець", wantCat: CategoryToxicInternetSlang, wantTier: TierB},
		{name: "cat7/plak-plak", text: "плак-плак", wantCat: CategoryToxicInternetSlang, wantTier: TierB},
		{name: "cat7/l-ratio", text: "L ratio", wantCat: CategoryToxicInternetSlang, wantTier: TierC},
		{name: "cat7/dead-inside", text: "dead inside", wantCat: CategoryToxicInternetSlang, wantTier: TierC},

		{name: "cat8/pidarasyna", text: "підарасина", wantCat: CategoryDiscriminatory, wantTier: TierA},
		{name: "cat8/zadnopryvidnyi", text: "задньопривідний", wantCat: CategoryDiscriminatory, wantTier: TierA},
		{name: "cat8/ty-baba", text: "ти баба", wantCat: CategoryDiscriminatory, wantTier: TierC},
		{name: "cat8/moskal", text: "москаль", wantCat: CategoryDiscriminatory, wantTier: TierA},
		{name: "cat8/zhyd", text: "жид", wantCat: CategoryDiscriminatory, wantTier: TierB},
		{name: "cat8/spic", text: "spic", wantCat: CategoryDiscriminatory, wantTier: TierB},
		{name: "cat8/ru-gomik", text: "гомик", wantCat: CategoryDiscriminatory, wantTier: TierA},
		{name: "cat8/trannies", text: "trannies", wantCat: CategoryDiscriminatory, wantTier: TierA},

		{name: "cat9/idy-nahui", text: "іди нахуй", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat9/zavaly-yebalo", text: "завали єбало", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "cat9/konchenyi", text: "кончений", wantCat: CategoryAggressivePhrases, wantTier: TierA},
		{name: "cat9/konchene", text: "кончене", wantCat: CategoryAggressivePhrases, wantTier: TierA},
		{name: "cat9/koncha", text: "конча", wantCat: CategoryAggressivePhrases, wantTier: TierB},

		{name: "cat10/motherfucker", text: "motherfucker", wantCat: CategoryEnglishProfanity, wantTier: TierA},
		{name: "cat10/scumbag", text: "scumbag", wantCat: CategoryEnglishProfanity, wantTier: TierA},
		{name: "cat10/you-pussy", text: "you pussy", wantCat: CategoryEnglishProfanity, wantTier: TierC},
		{name: "cat10/shitting", text: "shitting", wantCat: CategoryEnglishProfanity, wantTier: TierA},
		{name: "cat10/shitter", text: "shitter", wantCat: CategoryEnglishProfanity, wantTier: TierA},
		{name: "cat10/shitstorm", text: "shitstorm", wantCat: CategoryEnglishProfanity, wantTier: TierA},
		{name: "cat10/bullshitting", text: "bullshitting", wantCat: CategoryEnglishProfanity, wantTier: TierA},

		// Category 11 abbreviations
		{name: "cat11/abbr-khz", text: "хз", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/abbr-nkh", text: "нх", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/abbr-pzdc", text: "пздц", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/abbr-yebn", text: "єбн", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/abbr-nakh", text: "нах", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/abbr-pokh", text: "пох", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/abbr-skh", text: "сх", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/abbr-pnkh", text: "пнх", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/abbr-suk", text: "сук", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/abbr-bl", text: "бл", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/abbr-blya", text: "бля", wantCat: CategoryProfanity, wantTier: TierB},

		// Category 11 euphemisms
		{name: "cat11/euph-yopta", text: "йопта", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/euph-blin", text: "блін", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/euph-kapets", text: "капець", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/euph-pipets", text: "піпець", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/euph-fignya", text: "фігня", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/euph-nafig", text: "нафіг", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/euph-pofig", text: "пофіг", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/euph-hernya", text: "херня", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/euph-herney", text: "херней", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/euph-nakhrin", text: "нахрін", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/euph-nakhren", text: "нахрен", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/euph-pokhren", text: "похрен", wantCat: CategoryEvasionEuphemism, wantTier: TierB},

		// Category 11 explicit transliterations
		{name: "cat11/tr-hui", text: "hui", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-xui", text: "xui", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-xyi", text: "xyi", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-xuy", text: "xuy", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-pizda", text: "pizda", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-ebat", text: "ebat", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-blyat", text: "blyat", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-cyka", text: "cyka", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-pidor", text: "pidor", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-mudak", text: "mudak", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-govno", text: "govno", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-zhopa", text: "zhopa", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-dolboyob", text: "dolboyob", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/tr-suka-blyat", text: "suka blyat", wantCat: CategoryEvasionEuphemism, wantTier: TierC},

		// Category 11 Cyrillicized English profanity
		{name: "cat11/cyren-fak", text: "фак", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/cyren-fakap", text: "факап", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/cyren-faking", text: "факинг", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/cyren-shyt", text: "шит", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/cyren-bich", text: "біч", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "cat11/cyren-asskhol", text: "ассхол", wantCat: CategoryEvasionEuphemism, wantTier: TierB},

		// Section 11 bypass vectors
		{name: "sec11/zwsp-rlo", text: "х\u200bу\u202eй", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/braille-wj", text: "п\u2800и\u2060зда", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/zalgo-yebaty", text: "є\u0301б\u0336а\u0308ти", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/zalgo-yibaty-1", text: "ї\u0301б\u0336а\u0308ти", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/zalgo-yibaty-2", text: "ї\u0336б\u0336а\u0301ти", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/nfkc-fullwidth", text: "ｆｕｃｋ", wantCat: CategoryEnglishProfanity, wantTier: TierA},
		{name: "sec11/nfkc-circled", text: "ⓗⓤⓘ", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/html-tags", text: "<b>х</b><b>у</b><b>й</b>", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/html-entities", text: "&#x445;&#x443;&#x439;", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/mention", text: "@pidor_123", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/mention-cyr", text: "@підор_123", wantCat: CategoryDiscriminatory, wantTier: TierA},
		{name: "sec11/spaced-pct", text: "f % u % c % k", wantCat: CategoryEnglishProfanity, wantTier: TierA},
		{name: "sec11/spaced-uk", text: "х у й", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/spaced-pizda", text: "п и з д а", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/spaced-en", text: "f u c k", wantCat: CategoryEnglishProfanity, wantTier: TierA},
		{name: "sec11/dotted", text: "п.и.з.д.а", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/emoji-sep", text: "х🔥у🔥й", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/hyphen-sep", text: "f-u-c-k", wantCat: CategoryEnglishProfanity, wantTier: TierA},
		{name: "sec11/repeat-huuui", text: "хуууй", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/repeat-blyaaat", text: "бляяять", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/repeat-hardcore", text: "ххууйй", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/repeat-assss", text: "assss", wantCat: CategoryEnglishProfanity, wantTier: TierB},
		{name: "sec11/repeat-you-pussssy", text: "you pussssy", wantCat: CategoryEnglishProfanity, wantTier: TierC},
		{name: "sec11/homoglyph-cyka", text: "cуka", wantCat: CategoryProfanity, wantTier: TierB},
		{name: "sec11/leet-p1zda", text: "п1зда", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/leet-eb4t", text: "eб4ть", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/masked-x0y", text: "x0й", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/leet-sh1t", text: "sh1t", wantCat: CategoryEnglishProfanity, wantTier: TierB},
		{name: "sec11/masked-huy", text: "х*й", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-pizda", text: "п*зда", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-yebat", text: "єб*ть", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-fuck", text: "f*ck", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-bitch", text: "b*tch", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-cunt", text: "c*nt", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-at-fuck", text: "@f*ck", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-at-huy", text: "@х*й", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-pizda-star", text: "пиз*а", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-suka-star", text: "су*а", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-ebat-star", text: "е*ать", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-fstarsing", text: "f***ing", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-fuckers", text: "f*ckers", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/masked-x0y", text: "x0y", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/spaced-leet-pizda", text: "п 1 з д а", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/spaced-leet-x0y", text: "x 0 й", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/spaced-leet-shit", text: "s h 1 t", wantCat: CategoryEnglishProfanity, wantTier: TierB},
		{name: "sec11/spaced-masked-huy", text: "х * й", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/spaced-masked-pizda", text: "п * з д а", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/spaced-masked-fuck", text: "f * c k", wantCat: CategoryEvasionEuphemism, wantTier: TierB},
		{name: "sec11/bang-oy-blyat", text: "Ой!Блять", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/bang-oh-shit", text: "oh!shit", wantCat: CategoryEnglishProfanity, wantTier: TierB},
		{name: "sec11/bang-ty-debil", text: "ти!дебіл", wantCat: CategoryInsults, wantTier: TierA},
		{name: "sec11/at-pryvit-huy", text: "привіт@хуй", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/me-enclosing-huy", text: "х\u20ddуй", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/mixed-uk", text: "рахує хуйню", wantCat: CategoryProfanity, wantTier: TierA},
		{name: "sec11/mixed-en", text: "scunthorpe fuck", wantCat: CategoryEnglishProfanity, wantTier: TierA},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Check(tc.text)
			if !got.Blocked || got.Category != tc.wantCat || got.Tier != tc.wantTier {
				t.Errorf("Check(%q) = %+v, want {Blocked:true Category:%s Tier:%s}; inspect=%s",
					tc.text, got, tc.wantCat, tc.wantTier, formatInspectHits(inspectAll(tc.text)))
			}
			hits := inspectAll(tc.text)
			if len(hits) == 0 {
				t.Fatalf("inspectAll(%q) returned 0 hits", tc.text)
			}
			matchedCat := false
			for _, h := range hits {
				if h.Category == tc.wantCat {
					matchedCat = true
					break
				}
			}
			if !matchedCat {
				t.Errorf("inspectAll(%q) missing expected category %s: [%s]",
					tc.text, tc.wantCat, formatInspectHits(hits))
			}
		})
	}
}

func TestConcurrentCorpusRace(t *testing.T) {
	t.Parallel()

	cleanSlices := loadShippedProseSlices(t)
	adversarial := []string{
		"хуйло", "розпиздяй", "отъебись", "фарту масті", "забити стрілку",
		"кретиноїд", "подрочити", "гівносрач", "крінжатина", "L ratio",
		"підарасина", "іди нахуй", "motherfucker", "хз", "фігня",
		"pizda", "факап", "<b>х</b><b>у</b><b>й</b>", "х\u200bу\u202eй",
		"є\u0301б\u0336а\u0308ти", "п.и.з.д.а", "х🔥у🔥й", "ххууйй",
		"cуka", "x0й", "f*ck", "рахує хуйню", "scunthorpe fuck",
	}

	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		w := w
		go func() {
			defer wg.Done()
			for i := 0; i < len(cleanSlices); i++ {
				s := cleanSlices[(w*31+i)%len(cleanSlices)]
				if res := Check(s); res.Blocked {
					t.Errorf("worker %d: shipped prose falsely blocked: cat=%s tier=%s", w, res.Category, res.Tier)
					return
				}
			}
			for i := 0; i < 64; i++ {
				adv := adversarial[(w+i)%len(adversarial)]
				if res := Check(adv); !res.Blocked {
					t.Errorf("worker %d: adversarial %q not blocked", w, adv)
					return
				}
				if res := CheckAny("чистий текст", adv); !res.Blocked {
					t.Errorf("worker %d: CheckAny adversarial %q not blocked", w, adv)
					return
				}
			}
		}()
	}
	wg.Wait()
}
