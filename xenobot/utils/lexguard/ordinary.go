package lexguard

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The guard matches roots, so an everyday word or a name can carry one by accident (гімназія, Нігерія,
// сукенка, Москаленко) and a word can be an insult in one sentence and an animal in the next (козел). This
// file holds the exceptions. An exception never adds to what is blocked and never removes a rule: it says
// where a hit is no insult. TestOrdinaryWordsPass and TestOrdinaryExceptionsKeepInsults hold both sides.

// ordinaryWords are whole words that are never an insult by themselves.
var ordinaryWords = []string{
	// The anthem (гімн) in the cases that share letters with гімно; its instrumental is a homonym below.
	"гімнів",
	// Merged, poured out, got angry; the slang phrase keeps its own rule.
	"злився", "злитий", "слит", "слитый",
	// Flew away, tore, bombs, squeeze or grind, cheekbones, cry it out.
	"відлетів", "відлітай", "відлетай", "порвався", "порвися", "порвало", "бомбить",
	"віджати", "віджимати", "перетерти", "скули", "поплач",
	"накат", "наїзд", "челядь", "челяді", "малишня", "малишні", "малишню",
	// She, it, they endured; the prison noun is the Russian терпила, which stays.
	"терпіла", "терпіли", "терпіло",
	// Names and surnames.
	"кант", "мутко", "наїб", "ебнер", "ебнера", "ебнеру", "ебнером",
	"сучків", "сучков", "сучкова", "сучкову", "сучковым", "сучковой", "сучковим", "ебург", "ебурга",
}

// ordinaryStems are the starts of words that are ordinary whatever follows.
var ordinaryStems = []string{
	"гімназ", "гімнаст", "гімнограф",
	"сукенк", "сукенок", "сукенц", "сукеноч", "сукенн",
	"нігерія", "нігерії", "нігерію", "нігеріє", "нігерій",
	"нигерия", "нигерии", "нигерию", "нигерие", "нигерий",
	"москаленк", "москальков", "москальчук", "москальц", "москалець", "москалюк", "москалев", "москальов", "москалівк", "москалівц",
	"предявл", "предявля", "предявит", "предявив", "предявил", "предявіт", "предявник", "предявиш", "предявим", "предявлят",
	"предъявл", "предъявля", "предъявит", "предъявив", "предъявил", "предъявиш", "предъявим", "предъявят",
	"педикюр", "педикул",
	"шпаніел", "шпанієл", "шпангоут", "шпанськ", "шпанск",
	"недоумен", "недоумев", "недорозвиненн", "недорозвиненіст", "терпілос",
	// Medicine and biology.
	"дегенеративн", "олігофренія", "олігофренії", "олігофренопед", "олигофрени", "олигофренопед", "підорлик",
	// The superlative най- before об-.
	"найобдар", "найобер", "найобєкт", "найобраз", "найобшир", "найобговор", "найобізнан", "найобовяз",
	// Names, places, things.
	"подєбрад", "подебрад", "еберт", "еберхард", "ебергард", "еббот", "ебенов", "уеббер", "йоббік", "йоббик", "насралл",
	"васянович", "малявин", "малявін", "малявк", "малявоч", "тупицьк", "тупицын", "телицын", "братухин", "фраерман", "гниденко",
	"шпандау", "шпанберг", "братвурст", "ригатон", "курвуазье", "ссангйонг",
	"сучкуват", "сучковат", "братанн", "братани", "понятійн", "телком", "рогульк", "курвіметр", "курвиметр",
}

// homonym is a word (or a phrase of the phrase rules) that is an insult in one sentence and ordinary in
// another. It is ordinary when no word pointing at a person stands right beside it and, when near is not
// empty, one of the near words stands within homonymWindow words of it. A trailing * matches any ending; #
// matches a number.
type homonym struct {
	words []string
	near  []string
}

// homonymWindow is how many words on each side show which meaning is meant.
const homonymWindow = 4

// pointedAt are the words that turn a homonym into an insult when they stand right beside it.
var pointedAt = []string{
	"ти", "ви", "тебе", "тобі", "вас", "вам", "він", "вона", "вони", "сам", "сама", "ну", "старий", "старе", "старого",
	"тупий", "тупе", "тупа", "дурний", "дурне", "дурна", "клятий", "кляте", "чортів", "повний", "повне",
	"ты", "вы", "тебя", "тебе", "он", "она", "они", "старый", "старая", "тупой", "тупое", "тупая", "полный",
	"you", "your", "youre", "hes", "shes", "idi", "idy", "poshel", "poshol", "pishov",
}

var animalWords = []string{
	"коз*", "цап*", "тварин*", "животн*", "ферм*", "рог*", "ріг", "бород*", "гірськ*", "горн*", "гор", "горах", "дик*", "домашн*", "пас*",
	"трав*", "капуст*", "сіно", "сіна", "сено", "сена", "стад*", "отар*", "молок*", "хлів*", "хлев*", "загон*", "порід*", "порода*", "пород*", "город*", "огород*",
	"самц*", "самец*", "звір*", "зоопарк*", "сіл*", "сел*", "казк*", "казц*", "сказк*", "миш*", "мыш*", "гризун*", "грызун*", "кіт", "кот*", "кіш*",
	"пастк*", "мишолов*", "декоратив*", "лаборатор*", "сірий", "сірого", "серая", "хвіст*", "хвост*", "підвал*", "подвал*", "отрут*", "нор*", "ветеринар*", "сузір*",
}

var homonyms = []homonym{
	{words: []string{"козел", "козла", "козли"}, near: append([]string{
		"відпущення", "отпущения", "гімнастичн*", "стриб*", "забити", "забивати", "доміно", "капусту",
	}, animalWords...)},
	{words: []string{"щур", "щура", "криса", "криси", "крису", "скот", "скотина", "скотини", "скотину", "скотиною"}, near: append([]string{
		"рогат*", "худоб*", "крупн*", "молочн*", "мясн*", "голів", "голов", "корм*", "вирощ*", "сир*", "зерн*",
	}, animalWords...)},
	{words: []string{"телиця", "телиці", "телицю", "телка", "телки", "телку"}, near: append([]string{
		"коров*", "теля*", "теле*", "бик", "бика", "бык*", "стельн*",
	}, animalWords...)},
	{words: []string{"баклан", "щегол", "щегла"}, near: []string{
		"птах*", "пташ*", "птиц*", "птич*", "мор*", "риб*", "рыб*", "пернат*", "чорн*", "черн*", "колон*", "зграя*", "стая*", "клітк*", "клетк*", "спів*", "поёт", "поет",
		"картин*", "роман*", "тартт*", "книг*", "фільм*", "фильм*",
	}},
	// A scarecrow or a stuffed animal, a parasite, biomass, a miscarriage, a louse, the number six, a woman clown.
	{words: []string{
		"опудало", "чучело", "паразит", "паразити", "біомаса", "біомаси", "біовідходи", "біовідходів",
		"викидень", "воша", "воші", "вошу", "шістка", "шісткою", "шестерка", "клоунеса", "клоунесса", "клоунеси", "клоунессы",
	}},
	{words: []string{"тупий", "тупа", "тупе", "тупі", "тупим", "тупого"}, near: []string{
		"біль*", "бол*", "ніж", "нож*", "ножем", "кут*", "угол*", "угл*", "предмет*", "травм*", "лез*", "олівц*", "олівець", "карандаш*", "кінц*", "кінець", "конц*",
		"сторон*", "край", "краєм", "краем", "сокир*", "топор*", "голк*", "удар*", "ножиц*", "пилк*", "зуб*",
	}},
	{words: []string{"штрих", "штриха"}, near: []string{
		"код*", "останн*", "фінальн*", "завершальн*", "кожен", "один", "остан*", "последн*", "завершающ*", "каждый", "пунктир*", "малюн*", "рисун*", "олівц*", "пензл*", "кист*", "картин*", "коректор*",
	}},
	{words: []string{"мусор", "мусора", "мусорок"}, near: []string{
		"выброс*", "выбрас*", "вывоз*", "вынес*", "вынос*", "вынест*", "урн*", "пакет*", "ведр*", "собир*", "собра*", "убор*", "убра*", "убир*", "куч*", "сортир*", "быт*", "контейнер*",
		"переработ*", "строительн*", "полигон*", "гор*", "бак*", "корзин*",
	}},
	{words: []string{"очко"}, near: []string{
		"#", "одн*", "набра*", "здобу*", "втрат*", "потеря*", "матч*", "команд*", "турнір*", "турнир*", "кожн*", "каждое", "залік*", "зачет*", "рахун*", "счет*", "перемог*", "побед*", "нічи*", "ничь*", "гол*", "раунд*", "гра*", "гри", "игр*", "друге", "перше", "бал*",
	}},
	{words: []string{"дупло"}, near: []string{
		"дерев*", "дуб*", "зуб*", "білк*", "белк*", "сов*", "дят*", "гніз*", "гнезд*", "карієс*", "кариес*", "стовбур*", "ствол*", "лікар*", "врач*", "стоматолог*", "птах*", "птиц*", "пломб*",
	}},
	{words: []string{"хрен"}, near: []string{
		"горчиц*", "соус*", "корен*", "терт*", "натер*", "холод*", "приправ*", "свекл*", "огород*", "овощ*", "рыб*", "мяс*",
	}},
	{words: []string{"жесть"}, near: []string{
		"лист*", "оцинк*", "покрівл*", "кровел*", "метал*", "консерв*", "бляш*", "дах*", "крыш*", "олов*",
	}},
	{words: []string{"кент"}, near: []string{"кларк*", "графств*", "англі*", "англи*", "супермен*", "університет*", "университет*"}},
	{words: []string{"сучка", "сучки", "сучку", "сучком"}, near: []string{"дерев*", "дошк*", "доск*", "гілк*", "ветк*", "стовбур*", "ствол*", "зруб*", "брев*", "задорин*"}},
	{words: []string{"разборка", "разборки", "разборке", "разборку", "разборкой"}, near: []string{"сборк*", "мебел*", "двигател*", "оруж*", "автомат*", "здан*", "завал*", "техник*", "машин*", "ноутбук*"}},
	{words: []string{"конча"}, near: []string{"заспа", "заспі", "заспу", "заспе"}},
	{words: []string{"предяви", "предъяви"}, near: []string{"документ*", "паспорт*", "квит*", "посвідч*", "удостоверен*", "билет*", "чек*"}},
	{words: []string{"нігер", "нігеру", "нігером", "нігері", "нигер", "нигера", "нигеру", "нигере", "нигером"}, near: []string{
		"республік*", "республик*", "країн*", "стран*", "річк*", "рік*", "рек*", "дельт*", "долин*", "столиц*", "ніамей*", "ниамей*", "африк*", "нігері*", "нигери*", "чад", "малі", "мали", "сахел*",
	}},
	{words: []string{"москаль", "москаля", "москалю", "москалем"}, near: []string{"геннадій", "геннадія", "геннадію", "геннадієм", "геннадий", "геннадия"}},
	{words: []string{"гімном", "гімні"}, near: []string{"держав*", "національн*", "україн*", "країн*", "гімн", "гімну", "прапор*", "герб*", "школ*", "клуб*", "команд*", "сво*", "збірн*", "слова", "сло*", "співа*", "звуч*"}},
	{words: []string{"опущений", "опущеного", "опущенного"}, near: []string{"прапор*", "флаг*", "міст*", "мост*", "голов*", "очі", "погляд*", "взгляд*", "завіс*", "занавес*", "рук*", "шлагбаум*", "якор*", "вод*", "капюшон*"}},
	{words: []string{"підстилка", "підстилки", "підстилку", "підстилкою", "подстилка", "подстилки", "подстилку", "подстилке", "подстилкой"}, near: append([]string{
		"солом*", "ліс*", "лес*", "курник*", "собак*", "курей", "торф*", "лист*",
	}, animalWords...)},
	// "бл. 5 км" is about 5 km, "5 чел." is 5 people.
	{words: []string{"бл"}, near: []string{"#"}},
	{words: []string{"чел"}, near: []string{"#", "тыс", "млн", "тис"}},
	{words: []string{"яка тварина", "як тварина"}, near: []string{"най*", "жив*", "має", "мають", "їсть", "їдять", "це", "вмі*", "спить", "сплять", "подоба*", "улюблен*", "бува*", "біга*", "символ*", "тут", "може", "дика", "зображен*", "така"}},
	{words: []string{"ти хворий"}, near: []string{"одуж*", "лікар*", "температур*", "почува*", "лежи", "відпоч*", "грип*", "застуд*", "якщо", "коли", "раз", "вдома", "чай*", "спи"}},
	{words: []string{"випий таблетки"}, near: []string{"лікар*", "температур*", "вод*", "бол*", "голов*", "відпоч*", "їж*", "їд*", "після", "призначе*", "приписа*", "вчасно", "лягай", "одуж*"}},
	// English, French, Spanish and Indonesian words that read as a transliterated or English insult.
	{words: []string{"nah"}},
	{words: []string{"dick"}, near: []string{"moby", "philip", "cheney", "van", "tracy", "grayson", "clark", "whale", "melville", "novel", "bogarde"}},
	{words: []string{"cock", "cocks"}, near: []string{"doodle", "bull", "rooster", "hen", "hens", "farm*", "crow*", "weather", "feather*"}},
	{words: []string{"hoe", "hoes"}, near: []string{"garden*", "soil", "rake*", "weed*", "shovel*", "dig*", "plant*", "farm*", "tool*"}},
	{words: []string{"tramp", "tramps"}, near: []string{"lady", "disney", "film", "chaplin", "chaplins", "steamer", "movie"}},
	{words: []string{"prick", "pricks"}, near: []string{"finger*", "needle*", "ear", "ears", "pin*", "skin", "test*", "thorn*"}},
	{words: []string{"chink", "chinks"}, near: []string{"armor", "armour", "light", "wall", "curtain*"}},
	{words: []string{"douche", "douches"}, near: []string{"la", "une", "sous", "prendre", "prends", "prend", "prenez", "ma", "ta", "les", "des", "salle", "froide", "chaude", "apres", "bain"}},
	{words: []string{"daun"}, near: []string{"pohon", "teh", "hijau", "kering", "warna", "ada", "yang", "di", "ini", "itu", "dan", "pisang", "salam", "jatuh", "selembar", "kemangi", "bawang", "jeruk"}},
	{words: []string{"loh"}, near: []string{"iya", "ya", "itu", "ini", "kan", "yang", "bisa", "ada", "kok", "sih", "juga", "kamu", "aku", "saya", "banget", "enak", "bagus", "nih", "tidak", "ga", "gak", "udah", "sudah", "kenapa", "mana"}},
}

// ordinarySpellings are words whose ordinary meaning shows only in accents that the matcher strips: the
// Spanish and Portuguese débil (weak) would read as an insult written in Latin letters.
var ordinarySpellings = []string{"débil", "Débil", "DÉBIL"}

// dropOrdinarySpellings replaces ordinarySpellings with a space before the text is normalised. A combining
// accent is not looked for: such a text is judged as written.
func dropOrdinarySpellings(s string) string {
	for _, w := range ordinarySpellings {
		if strings.Contains(s, w) {
			s = strings.ReplaceAll(s, w, " ")
		}
	}
	return s
}

// ordinaryEngine is the compiled form of the exceptions.
type ordinaryEngine struct {
	words    map[string]struct{}
	stems    [][]byte
	homonyms map[string]*homonym
	pointed  map[string]struct{}
}

func buildOrdinary() ordinaryEngine {
	eng := ordinaryEngine{
		words:    make(map[string]struct{}, len(ordinaryWords)),
		homonyms: map[string]*homonym{},
		pointed:  make(map[string]struct{}, len(pointedAt)),
	}
	for _, w := range ordinaryWords {
		eng.words[canonicalizeText(w)] = struct{}{}
	}
	for _, w := range ordinaryStems {
		eng.stems = append(eng.stems, []byte(canonicalizeText(w)))
	}
	for _, w := range pointedAt {
		eng.pointed[canonicalizeText(w)] = struct{}{}
	}
	for i := range homonyms {
		h := &homonym{}
		for _, w := range homonyms[i].near {
			h.near = append(h.near, canonicalizeText(w))
		}
		for _, w := range homonyms[i].words {
			eng.homonyms[canonicalizeText(w)] = h
		}
	}
	return eng
}

// excuses reports whether the matched word or phrase buf[start:end] of a space-padded view is ordinary there.
func (e *ordinaryEngine) excuses(buf []byte, start, end int) bool {
	tok := buf[start:end]
	if _, ok := e.words[string(tok)]; ok {
		return true
	}
	if bytes.IndexByte(tok, ' ') < 0 {
		for _, stem := range e.stems {
			if bytes.HasPrefix(tok, stem) {
				return true
			}
		}
	}
	h, ok := e.homonyms[string(tok)]
	if !ok {
		return false
	}
	before, after := neighbours(buf, start, end)
	if len(before) > 0 && e.isPointed(before[0]) || len(after) > 0 && e.isPointed(after[0]) {
		return false
	}
	return len(h.near) == 0 || h.nearAny(before) || h.nearAny(after)
}

func (e *ordinaryEngine) isPointed(word []byte) bool {
	_, ok := e.pointed[string(word)]
	return ok
}

func (h *homonym) nearAny(words [][]byte) bool {
	for _, word := range words {
		for _, want := range h.near {
			if want == "#" {
				if word[0] >= '0' && word[0] <= '9' {
					return true
				}
				continue
			}
			if stem, open := strings.CutSuffix(want, "*"); open {
				if bytes.HasPrefix(word, []byte(stem)) {
					return true
				}
			} else if string(word) == want {
				return true
			}
		}
	}
	return false
}

// neighbours returns up to homonymWindow words on each side of buf[start:end], nearest first.
func neighbours(buf []byte, start, end int) (before, after [][]byte) {
	for i := start; len(before) < homonymWindow; {
		for i > 0 && buf[i-1] == ' ' {
			i--
		}
		if i == 0 {
			break
		}
		wordEnd := i
		for i > 0 && buf[i-1] != ' ' {
			i--
		}
		before = append(before, buf[i:wordEnd])
	}
	for pos := end; len(after) < homonymWindow; {
		word, next := nextSpaceField(buf, pos)
		if len(word) == 0 {
			break
		}
		after, pos = append(after, word), next
	}
	return before, after
}

// isGluedPlace reports whether a masked-looking token is the abbreviation of a village written without a space
// before its name (с.Кульчицький, с.Калинівка).
func isGluedPlace(tok string) bool {
	name, ok := strings.CutPrefix(tok, "с.")
	return ok && utf8.RuneCountInString(name) >= 5 && strings.IndexFunc(name, func(r rune) bool { return !unicode.IsLetter(r) }) < 0
}

// isAmountBytes reports whether a token is a number with a short unit written without a space (000р, 20кг),
// whose zeros must not be read as letters.
func isAmountBytes(tok []byte) bool {
	digits := 0
	for digits < len(tok) && tok[digits] >= '0' && tok[digits] <= '9' {
		digits++
	}
	unit := tok[digits:]
	if digits < 2 || len(unit) == 0 || utf8.RuneCount(unit) > 2 {
		return false
	}
	for len(unit) > 0 {
		r, size := utf8.DecodeRune(unit)
		if !unicode.IsLetter(r) {
			return false
		}
		unit = unit[size:]
	}
	return true
}
