package wordrank

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestTokens(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"Я і ти, ок!", nil},
		{"Hello, WORLD meetings", []string{"hello", "world", "meeti"}},
		{"Зоряною ЇЖАК", []string{"зорян", "їжак"}},
		{"configurations", []string{"configurati"}},
		{"+380671234567", []string{"380671234567"}},
		{"call 067-123-45-67 v2025beta", []string{"call", "067", "123", "v2025beta"}},
		{"नमस्ते", []string{"नमस्त"}},
	}
	for _, tc := range cases {
		if got := Tokens(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("Tokens(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func indexes(hits []Hit) []int {
	out := make([]int, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.Index)
	}
	return out
}

func TestRankEndings(t *testing.T) {
	docs := []string{
		"ми гуляли з Зоряною в парку", "купили піцу на вечерю", "we scheduled the meetings for friday",
		"бачили Квітославою біля вокзалу",
	}
	for query, want := range map[string][]int{
		"а де була Зоряна?": {0},
		// Long words leave stems of different lengths, which still name the same word.
		"де Квітослави?":             {3},
		"з Квітославами":             {3},
		"that meeting, remember?":    {2},
		"нічого спільного з текстом": {},
	} {
		if got := indexes(Rank(query, docs)); !slices.Equal(got, want) {
			t.Errorf("Rank(%q) = %v, want %v", query, got, want)
		}
	}
}

// Small talk shares words with old messages in every group, a tiny one included: it must find nothing.
// Every phrase is also a document, so any word of it that is missing from the common list matches.
func TestRankSmallTalkFindsNothing(t *testing.T) {
	phrases := []string{
		"Дякую, добре, так і зробимо", "thanks, good, ok then", "привіт всім, як справи?",
		"спасибо, хорошо", "добрий ранок, дякуємо", "what is that, please tell me",
		"Дякую, добре", "thanks, that is good!", "Привіт! Як справи?", "спасибо большое", "Доброго ранку всім",
		"what do you think about this?", "gracias, muy bien", "добре, дуже дякую",
		"нічого страшного", "мені здається це жарт", "потім напишу", "пішли гуляти", "смачно!",
		"тільки після того, тобто завжди", "вообще ничего, только потом", "кажется, это шутка",
		"because only after something, never before", "I don't know, we're going now", "it's always like that",
		// Ten more.
		"ну не знаю, подивимось", "я вже тут, скоро буду", "та ладно, не переживай", "всім гарного дня!",
		"давайте завтра поговоримо", "ребята, кто сегодня идет?", "сейчас гляну и напишу", "see you later, take care",
		"can anyone help me with this?", "that's so funny, I can't even", "no sé, creo que sí", "je ne sais pas du tout",
		// Fillers.
		"серйозно? ну ти даєш", "капець, жесть", "короч, красава, молодець", "чекайте, прикинь", "реально, капець якийсь",
		"серьезно? ну ты даёшь", "капец, жесть, офигеть", "короче, молодец, красавчик", "подождите, прикинь", "блин, ваще треш",
		"omg dude, that's crazy", "damn bro, awesome",
	}
	for _, query := range phrases {
		if got := Rank(query, phrases); len(got) != 0 {
			t.Errorf("Rank(%q) = %+v, want no hit", query, got)
		}
	}
}

// Short Ukrainian and Russian names must match across cases, and look-alike words must not.
func TestRankNameForms(t *testing.T) {
	for _, tc := range []struct {
		query, doc string
		want       bool
	}{
		{"Олена", "бачив Олену", true},
		{"Олену", "гуляли з Оленою", true},
		{"Оленою", "Олена прийшла", true},
		{"Іван", "подзвони Івана", true},
		{"Івана", "поїхали з Іваном", true},
		{"Марк", "кіт у Марка", true},
		{"Иван", "встретил Ивана", true},
		// An instrumental ending of two letters is dropped as a pair.
		{"Анна", "пішов з Анною", true},
		{"Катя", "гуляв з Катею", true},
		{"Катя", "у Катей нет", true},
		{"Таня", "з Танею", true},
		{"Саша", "з Сашею", true},
		{"Саша", "с Сашей", true},
		{"Дима", "с Димой", true},
		{"Юлія", "з Юлією", true},
		{"Юлия", "с Юлией", true},
		{"Юрій", "з Юрієм", true},
		{"Юрий", "с Юрием", true},
		{"Артем", "бачив Артема", true},
		// 3 runes are too short to lose the vowel: these stay apart.
		{"Оля", "привітай Олю", false},
		{"кіт", "ходили в кіно", false},
		{"Іван", "прийшла Іванка", false},
		// Apostrophes are part of the word, however they are typed.
		{"пам'ять", "пам’ять підводить", true},
		{"пам’ять", "памʼять", true},
		{"м'яч", "мʼяч у дворі", true},
		{"Alice", "Alice's bike", true},
		{"John", "John's bike", true},
		// Long words leave stems of different lengths.
		{"Квітослави", "бачили Квітославою", true},
		{"Квітославами", "бачили Квітославою", true},
		{"перевірка", "перед перевіркою", true},
		{"перевірка", "прийшов перевізник", false},
		{"station", "old statistics", false},
		{"computer", "compulsory reading", false},
		// A common word is one only as typed: a word that merely shares its stem is not.
		{"вечірка", "буде вечірка", true},
		{"добрива", "купив добрива", true},
		// Days, meals, work, home and sleep are what a recall question turns on.
		{"а що в суботу?", "субота: їдемо на озеро", true},
		{"що з обідом?", "обід о другій", true},
		{"коли вечеря?", "вечерю перенесли", true},
		{"ну що, як робота?", "знайшов нову роботу", true},
		{"а на вихідні?", "на вихідних ремонт", true},
		{"за тиждень", "через тиждень здаємо", true},
		{"что на работе?", "на работе аврал", true},
		{"what about sleep?", "no sleep last night", true},
		{"anything about work?", "work starts at nine", true},
		{"et le travail ?", "le travail avance", true},
		{"o trabalho", "trabalho novo", true},
	} {
		if got := len(Rank(tc.query, []string{tc.doc})) > 0; got != tc.want {
			t.Errorf("Rank(%q, %q) matched = %v, want %v", tc.query, tc.doc, got, tc.want)
		}
	}
}

func TestRankRare(t *testing.T) {
	docs := make([]string, 200)
	for i := range docs {
		docs[i] = "lantern filler"
		if i < 5 {
			docs[i] += " quokka"
		}
		if i < 4 {
			docs[i] += " narwhal"
		}
	}
	// 2 percent of 200 is 4: a token in 4 documents is rare, one in 5 is not.
	for query, want := range map[string]bool{"narwhal": true, "quokka": false, "lantern": false, "lantern narwhal": true} {
		hits := Rank(query, docs)
		if len(hits) == 0 || hits[0].Rare != want {
			t.Errorf("Rank(%q): first hit %+v, want Rare %v", query, hits, want)
		}
	}
	// In a tiny set the floor is 2 documents.
	small := []string{"quokka", "quokka", "narwhal", "narwhal", "narwhal"}
	if hits := Rank("quokka", small); len(hits) != 2 || !hits[0].Rare {
		t.Errorf("tiny set quokka = %+v", hits)
	}
	if hits := Rank("narwhal", small); len(hits) != 3 || hits[0].Rare {
		t.Errorf("tiny set narwhal = %+v", hits)
	}
}

func TestRankOrder(t *testing.T) {
	docs := []string{
		"quokka and a very long tail of unrelated words about nothing much at all today",
		"quokka narwhal",
		"quokka",
		"",
	}
	hits := Rank("quokka narwhal quokka", docs)
	if got := indexes(hits); !slices.Equal(got, []int{1, 2, 0}) {
		t.Fatalf("order = %v", got)
	}
	for i := 1; i < len(hits); i++ {
		if hits[i].Score > hits[i-1].Score || hits[i].Score <= 0 {
			t.Fatalf("scores = %+v", hits)
		}
	}
	if Rank("quokka", nil) != nil || Rank("", docs) != nil {
		t.Fatal("empty input must give no hit")
	}
}

func bigDocs() []string {
	docs := make([]string, 2000)
	for i := range docs {
		line := fmt.Sprintf("Олена: ми домовилися про зустріч номер %d на площі, the meetings start at ten ", i)
		docs[i] = string([]rune(strings.Repeat(line, 20))[:1200])
	}
	return docs
}

// longWord is one of 1000 long Cyrillic words whose first 6 runes all differ.
func longWord(i int) string {
	syllables := []string{"ба", "ве", "ги", "до", "жу", "зя", "ки", "ло", "му", "не"}
	return syllables[i%10] + syllables[i/10%10] + syllables[i/100%10] + "ування"
}

// longText is n runes of long words, starting at the word first.
func longText(first, n int) string {
	var b strings.Builder
	for i := first; b.Len() < 2*n; i++ {
		b.WriteString(longWord(i%1000) + " ")
	}
	return string([]rune(b.String())[:n])
}

// A long query must not make each document word cost more: the query stems a word is compared with
// are only those that start like it. The time itself is measured by the benchmarks, because a wall
// clock limit fails on a loaded runner.
func TestRankLongQueryLookup(t *testing.T) {
	short, long := queryTerms(longWord(7)), queryTerms(longText(0, 4000))
	if len(long.full) < 300 {
		t.Fatalf("the long query has %d terms", len(long.full))
	}
	for i := range 1000 {
		stem := []byte(Tokens(longWord(i))[0])
		if got, one := len(long.candidates(stem)), len(short.candidates(stem)); got > 1 || one > 1 {
			t.Fatalf("%s is compared with %d stems of the long query and %d of the short one", longWord(i), got, one)
		}
	}
	if got := len(short.candidates([]byte(Tokens(longWord(7))[0]))); got != 1 {
		t.Fatalf("the query's own word has %d candidates, want 1", got)
	}
}

func BenchmarkRank(b *testing.B) {
	docs := bigDocs()
	b.ReportAllocs()
	for b.Loop() {
		Rank("коли зустріч на площі?", docs)
	}
}

func BenchmarkRankLongQuery(b *testing.B) {
	docs := make([]string, 2000)
	for i := range docs {
		docs[i] = longText(i, 1200)
	}
	query := longText(0, 4000)
	b.ReportAllocs()
	for b.Loop() {
		Rank(query, docs)
	}
}
