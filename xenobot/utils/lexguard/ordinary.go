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
	"кант", "мутко", "ебнер", "ебнера", "ебнеру", "ебнером",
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
// another. It is ordinary when no word pointing at a person stands beside it (pointedAt) and, when near is not
// empty, one of the near words stands within homonymWindow words of it. In near a trailing * matches any
// ending, # a number, and a leading < or > asks for the word right before or right after. Write whole forms
// where a short stem starts other everyday words (кот* is also который, міст* is also місто).
type homonym struct {
	words []string
	near  []string
}

// homonymWindow is how many words on each side show which meaning is meant.
const homonymWindow = 4

// pointedAt are the words that turn a homonym into an insult when they stand right beside it, or when only
// fillers stand between.
var pointedAt = []string{
	"ти", "ви", "тебе", "тобі", "вас", "вам", "він", "вона", "вони", "сам", "сама", "ну", "старий", "старе", "старого",
	"тупий", "тупе", "тупа", "дурний", "дурне", "дурна", "клятий", "кляте", "чортів", "повний", "повне",
	"ты", "вы", "тебя", "тебе", "он", "она", "они", "старый", "старая", "тупой", "тупое", "тупая", "полный",
	"you", "your", "youre", "hes", "shes", "idi", "idy", "poshel", "poshol", "pishov",
}

// fillers are the words people put between the one they insult and the insult: "ти просто паразит".
var fillers = []string{
	"просто", "справжній", "справжня", "справжнє", "справжні", "звичайний", "звичайна", "звичайне", "звичайні", "якийсь", "якась", "якесь",
	"ще", "та", "той", "те", "ті", "тут", "такий", "така", "таке", "такі", "взагалі", "всього", "лише", "лиш", "як", "же", "ж", "всі", "усі",
	"жалюгідний", "жалюгідна", "жалюгідне", "нікчемний", "нікчемна", "нікчемне", "настільки", "дуже", "надто", "аж", "реально",
	"настоящий", "настоящая", "настоящее", "обычный", "обычная", "обычное", "какой", "какая", "какое", "то", "еще", "тот", "всего", "лишь",
	"такой", "такая", "такое", "очень", "настолько", "как", "все",
	"are", "is", "a", "an", "such", "just", "the", "real", "total",
}

var animalWords = []string{
	"коза", "кози", "козу", "козою", "козы", "козен*", "козлят*", "цап*", "тварин*", "животн*", "ферм*", "роги", "рогів", "рогами", "рога", "рогов",
	"борода", "бороду", "бородою", "бородой", "гірськ*", "горн*", "гор", "горах", "дикий", "дика", "дикі", "дикого", "дикая", "дикие", "домашн*",
	"пасе*", "пасу*", "пасов*", "пастбищ*", "пастух*", "трава", "траву", "трави", "травою", "травы", "травой", "капуст*", "сіно", "сіна", "сено", "сена",
	"стадо", "стада", "стаді", "стаде", "отара", "отари", "отару", "отарі", "молок*", "хлів", "хліву", "хліві", "хлев*", "загон*", "порід*", "порода", "породи", "породу", "породы",
	"городі", "огород*", "самець", "самц*", "самец", "звір", "звірі", "звірів", "зоопарк*", "селі", "селе", "казк*", "казц*", "сказк*",
	"миша", "миші", "мишу", "мишей", "мишами", "мышь", "мыши", "мышей", "гризун*", "грызун*", "кіт", "кота", "коти", "котів", "кот", "коты", "котов", "кішк*", "кошк*",
	"пастка", "пастку", "пастки", "мишолов*", "декоратив*", "лаборатор*", "сірий", "сірого", "серая", "хвіст*", "хвост*", "підвалі", "подвале",
	"нора", "норі", "нору", "нори", "норе", "норы", "ветеринар*", "сузір*",
}

var homonyms = []homonym{
	{words: []string{"козел", "козла", "козли"}, near: append([]string{
		"відпущення", "отпущения", "гімнастичн*", "стриб*", "забити", "забивати", "доміно",
	}, animalWords...)},
	{words: []string{"щур", "щура", "криса", "криси", "крису", "скот", "скотина", "скотини", "скотину", "скотиною"}, near: append([]string{
		"худоб*", "крупн*", "молочн*", "мясн*", "голів", "голов", "корм", "корму", "кормити", "кормить", "вирощ*", "сир", "сиру", "сыр", "сыра", "зерно", "зерна",
	}, animalWords...)},
	{words: []string{"телиця", "телиці", "телицю", "телка", "телки", "телку"}, near: append([]string{
		"коров*", "теля", "телят*", "теленок", "теленк*", "бик", "бика", "бык", "быка", "стельн*",
	}, animalWords...)},
	{words: []string{"баклан", "щегол", "щегла"}, near: []string{
		"птах*", "пташ*", "птиц*", "птич*", "море", "моря", "морі", "морем", "морськ*", "морск*", "риба", "рибу", "риби", "рибою", "рыба", "рыбу", "рыбы", "рыбой",
		"пернат*", "чорний", "черный", "колонія", "колонії", "колонии", "зграя", "зграї", "стая", "стаи", "клітк*", "клетк*", "співа*", "співоч*",
		"картин*", "тартт*", "книг*", "фільм*", "фильм*",
	}},
	// A scarecrow or a stuffed animal, a parasite, biomass, a miscarriage, a louse, the number six, a woman clown.
	{words: []string{
		"опудало", "чучело", "паразит", "паразити", "біомаса", "біомаси", "біовідходи", "біовідходів",
		"викидень", "воша", "воші", "вошу", "шістка", "шісткою", "шестерка", "клоунеса", "клоунесса", "клоунеси", "клоунессы",
	}},
	{words: []string{"тупий", "тупа", "тупе", "тупі", "тупим", "тупого"}, near: []string{
		"біль", "болі", "болю", "болем", "боль", "боли", "болью", "ніж", "нож", "ножа", "ножі", "ножи", "ножем", "ножом", "кут", "кути", "кута", "кутів", "угол", "угла", "углы",
		"предмет*", "травм*", "лезо", "леза", "лезвие", "лезвия", "<олівець", ">олівець", "<карандаш", ">карандаш", "<сокир*", ">сокир*", "<топор*", ">топор*",
		"<голк*", ">голк*", "<ножиц*", ">ножиц*", "<пилк*", ">пилк*",
	}},
	{words: []string{"штрих", "штриха"}, near: []string{
		"код*", "останн*", "фінальн*", "завершальн*", "кожен", "один", "остан*", "последн*", "завершающ*", "каждый", "пунктир*", "малюн*", "рисун*", "олівц*", "пензл*", "кист*", "картин*", "коректор*",
	}},
	// The Russian word is rubbish, and also a policeman or a man nobody respects.
	{words: []string{"мусор", "мусора", "мусорок"}, near: []string{
		"<выброс*", "<выбрас*", "<вывоз*", "<вывез*", "<вынес*", "<вынос*", "<собир*", "<собра*", "<собер*", "<убор*", "<убра*", "<убир*", "<убер*", "<сортир*",
		"урн*", "пакет*", "ведр*", "контейнер*", "переработ*", "строительн*", "бытов*", "полигон*", "корзин*", "куча", "куче", "кучу", "гора", "горы", "бак", "баки", "баке",
	}},
	{words: []string{"очко"}, near: []string{
		"<#", "одне", "одно", "набра*", "здобу*", "втрат*", "потеря*", "матч", "матчі", "матчу", "матче", "команд*", "турнір*", "турнир*", "кожне", "каждое", "залік*", "зачет*",
		"рахунок", "рахунку", "счет", "счете", "перемог*", "побед*", "нічия", "нічию", "ничья", "ничью", "раунд*", "гра", "гри", "грі", "гру", "игра", "игры", "игре", "игру", "друге", "перше", "бал", "бали", "балів",
	}},
	{words: []string{"дупло"}, near: []string{
		"дерев*", "дуб", "дуба", "дубі", "дубе", "зуб", "зуба", "зубі", "зубе", "білка", "білки", "белка", "белки", "сова", "сови", "сову", "совы", "дятел", "дятл*",
		"гнізд*", "гнезд*", "карієс*", "кариес*", "стовбур*", "ствол*", "стоматолог*", "птах*", "птиц*", "пломб*",
	}},
	{words: []string{"хрен"}, near: []string{
		"горчиц*", "соус*", "корень", "корня", "терт*", "натер*", "холодец", "холодц*", "приправ*", "свекл*", "огород*", "овощ*", "рыба", "рыбе", "рыбы", "мясо", "мяса", "мясу",
	}},
	{words: []string{"жесть"}, near: []string{
		"лист", "листа", "листы", "листова*", "оцинк*", "покрівл*", "кровел*", "метал*", "консерв*", "бляш*", "дах", "даху", "крыш*", "олов*",
	}},
	{words: []string{"кент"}, near: []string{"кларк*", "графств*", "англі*", "англи*", "супермен*", "університет*", "университет*"}},
	{words: []string{"сучка", "сучки", "сучку", "сучком"}, near: []string{"дерев*", "дошка", "дошки", "дошці", "доска", "доски", "доске", "гілк*", "ветк*", "стовбур*", "ствол*", "зруб*", "брев*", "задорин*"}},
	{words: []string{"разборка", "разборки", "разборке", "разборку", "разборкой"}, near: []string{"сборк*", "мебел*", "двигател*", "оруж*", "автомата", "автоматов", "здан*", "завал*", "техник*", "машин*", "ноутбук*"}},
	{words: []string{"конча"}, near: []string{"заспа", "заспі", "заспу", "заспе"}},
	{words: []string{"предяви", "предъяви"}, near: []string{"документ*", "паспорт*", "квиток", "квитк*", "посвідч*", "удостоверен*", "билет*", "чек", "чеки"}},
	// The country and the river. The slur is most often said of Africans, so Африка proves nothing.
	{words: []string{"нігер", "нігеру", "нігером", "нігері", "нигер", "нигера", "нигеру", "нигере", "нигером"}, near: []string{
		"<республік*", "<республик*", "<країна", "<країни", "<країну", "<країні", "<країною", "<страна", "<страны", "<страну", "<стране", "<держава", "<державі",
		"<річка", "<річки", "<річку", "<річці", "<річкою", "<ріка", "<ріки", "<ріку", "<ріці", "<река", "<реки", "<реку", "<реке", "<дельт*", "<долин*", "<столиц*",
		">країна", ">страна", ">держава", ">государство", ">республіка", ">республика", ">річка", ">ріка", ">река",
		"ніамей*", "ниамей*", "нігері*", "нигери*", "<чад", ">чад", "сахел*",
	}},
	{words: []string{"москаль", "москаля", "москалю", "москалем"}, near: []string{
		"<геннадій", "<геннадія", "<геннадію", "<геннадієм", "<геннадий", "<геннадия", ">геннадій", ">геннадія", ">геннадію", ">геннадієм", ">геннадий", ">геннадия",
	}},
	{words: []string{"гімном", "гімні"}, near: []string{"держав*", "національн*", "україн*", "країн*", "гімн", "гімну", "прапор*", "герб", "гербом", "герба", "школи", "клуб*", "команди", "збірн*", "слова", "мелоді*", "співа*", "заспів*", "звуч*"}},
	{words: []string{"опущений", "опущеного", "опущенного"}, near: []string{
		"прапор*", "флаг*", "міст", "мосту", "мост", "моста", "голова", "голови", "голову", "головою", "головой", "очі", "погляд*", "взгляд*", "завіса", "завіси", "занавес*",
		"руки", "руками", "шлагбаум*", "якор*", "вода", "води", "воду", "воді", "воды", "воде", "капюшон*",
	}},
	{words: []string{"підстилка", "підстилки", "підстилку", "підстилкою", "подстилка", "подстилки", "подстилку", "подстилке", "подстилкой"}, near: append([]string{
		"солом*", "лісова", "лісової", "лісову", "лісі", "лесная", "лесной", "лесу", "курник*", "курей", "торф*", "листя", "листьев", "<собача", ">собаки", ">собаці",
	}, animalWords...)},
	// "бл. 5 км" is about 5 km, "5 чел." is 5 people.
	{words: []string{"бл"}, near: []string{">#"}},
	{words: []string{"чел"}, near: []string{"<#", "<тыс", "<млн", "<тис"}},
	{words: []string{"яка тварина", "як тварина"}, near: []string{
		"най*", "живе", "живуть", "жити", "жила", "має", "мають", "їсть", "їдять", "вміє", "вміють", "спить", "сплять", "подоба*", "улюблен*", "буває", "бувають", "біга*", "бігти", "символ*", "дика", "зображен*", "фото", "малюнк*",
	}},
	{words: []string{"ти хворий"}, near: []string{"<якщо", "<коли", "<раз", "<поки", "одуж*", "лікар*", "температур*", "почува*", "лежи", "відпоч*", "грип", "грипом", "застуд*", "вдома", "чай", "чаю", "спи"}},
	{words: []string{"випий таблетки"}, near: []string{"лікар*", "температур*", "вода", "води", "водою", "біль", "болю", "голова", "голови", "відпоч*", "їжі", "їжею", "їди", "їдою", "після", "призначе*", "приписа*", "вчасно", "лягай", "одуж*"}},
	// English, French, Spanish and Indonesian words that read as a transliterated or English insult.
	{words: []string{"nah"}},
	{words: []string{"dick"}, near: []string{"<moby", "<philip", "<k", ">cheney", ">van", ">tracy", ">grayson", ">bogarde", "melville"}},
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
	fillers  map[string]struct{}
}

func buildOrdinary() ordinaryEngine {
	eng := ordinaryEngine{
		words:    make(map[string]struct{}, len(ordinaryWords)),
		homonyms: map[string]*homonym{},
		pointed:  make(map[string]struct{}, len(pointedAt)),
		fillers:  make(map[string]struct{}, len(fillers)),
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
	for _, w := range fillers {
		eng.fillers[canonicalizeText(w)] = struct{}{}
	}
	for i := range homonyms {
		h := &homonym{}
		for _, w := range homonyms[i].near {
			word := strings.TrimLeft(w, "<>")
			h.near = append(h.near, w[:len(w)-len(word)]+canonicalizeText(word))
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
	if e.isPointed(before) || e.isPointed(after) {
		return false
	}
	return len(h.near) == 0 || h.nearAny(before, '<') || h.nearAny(after, '>')
}

// isPointed reports whether the first of the words, nearest first, that is no filler points at a person.
func (e *ordinaryEngine) isPointed(words [][]byte) bool {
	for _, word := range words {
		if _, ok := e.pointed[string(word)]; ok {
			return true
		}
		if _, ok := e.fillers[string(word)]; !ok {
			return false
		}
	}
	return false
}

// nearAny reports whether one of the words, nearest first, shows the ordinary meaning. side is the mark of a near
// word that must stand right beside on the words' side.
func (h *homonym) nearAny(words [][]byte, side byte) bool {
	for i, word := range words {
		for _, want := range h.near {
			if want[0] == '<' || want[0] == '>' {
				if i > 0 || want[0] != side {
					continue
				}
				want = want[1:]
			}
			if nearMatches(word, want) {
				return true
			}
		}
	}
	return false
}

func nearMatches(word []byte, want string) bool {
	if want == "#" {
		return word[0] >= '0' && word[0] <= '9'
	}
	if stem, open := strings.CutSuffix(want, "*"); open {
		return bytes.HasPrefix(word, []byte(stem))
	}
	return string(word) == want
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
