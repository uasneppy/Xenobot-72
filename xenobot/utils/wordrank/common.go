package wordrank

// common holds very common words, matched whole, so that a content word sharing their stem is not
// swallowed: function words, fillers, small talk, everyday verbs in the forms people type, and the
// tags of media lines. Words under 3 runes are never tokens, so they need no entry.
var common = func() map[string]struct{} {
	set := map[string]struct{}{}
	for _, words := range []string{
		ukCommon, ruCommon, enCommon, esCommon, frCommon, ptCommon, idCommon, hiCommon,
		// Media tags of logged lines.
		`photo video sticker voice audio document animation gif фото відео видео стікер стикер`,
	} {
		eachToken(words, make([]byte, 0, 64), func(word, _ []byte) { set[string(word)] = struct{}{} })
	}
	return set
}()

const ukCommon = `
	серйозно серьйозно даєш капець капєць жесть короч коротше красава красавчик молодець молодці чекайте прикинь прикиньте реально реал блін офігіти офігенно треш жах ого ух нічосе
	або аби авжеж адже але ані ось аж без біля був була було були буду будеш буде будемо будете будуть бути
	вам вами вас ваш ваша ваше ваші вашого вашу вже весь взагалі вона вони воно від він вас все всю всього
	всіх всім всіма всюди вся всі втім вчора где геть гаразд годі давай давайте дали далі два дві де декілька
	деякі для дуже доки досі ех його йому її їй їм їх їхній їхня із інколи інший інша інше інші кожен кожна
	кожне кожний кожного коли котрий котра крім куди лише майже мало мене мені ми мій міг мною мог може можемо
	можеш можете можна можуть мою моя моє мої мого моїй над навколо навіть нам нами нас наш наша наше наші не
	нема немає нехай ніби ніде ніж ніколи ніхто ніщо нічого них ним ними нього ній новий ось отже отут перед
	під після поки потім потрібно потрібен потрібна потрібні почему при про просто проте проти раз разом разі
	саме сам сама само самі свій своя своє свої свого свою своїх своїм себе собі собою скільки скрізь стало
	стільки так така таке такий такі також там тебе тепер теж тим тими тих тобі тобою того тоді той тому тобто
	тої тою треба трохи тут тільки уже усе усі усіх усім хай хоч хоча хто хтось хтозна хтось чий чия чим чого
	чому часто через чи щоб щодо щоразу щось щойно ще цей ця це ці цього цьому цим цими цих цій ось ота оце
	звісно звичайно мабуть може можливо напевно певно справді насправді дійсно зовсім цілком досить трішки
	трохи багато мало більше менше більш менш краще гірше швидко повільно завжди інколи іноді часом рідко
	ніколи зараз потім згодом нарешті спочатку спершу знову знов ще вже скоро незабаром сьогодні завтра
	післязавтра вчора позавчора вранці вдень ввечері увечері вночі годині година хвилина хвилинку секунду
	ранок ранку вечір вечора день дня дні днів ніч ночі
	дякую дякуємо дяки спасибі добре добрий доброго добра доброї доброму добраніч привіт привітик вітаю вітання
	бувай бувайте па-па будь ласка прошу вибач вибачте перепрошую ладно окей норм нормально супер клас класно
	чудово круто гарно гарний гарна гарне гарних гарного погано поганий смачно смачного страшно страшного
	страшне жарт жартую жарти смішно весело сумно шкода жаль цікаво дивно правда неправда точно згоден згодна
	люди людей людям людина хлопці дівчата друзі всім народ пане пані
	справи справа справ як який яка яке які якщо якось якийсь якась якесь якісь
	щось якраз десь колись кудись звідки звідси звідти сюди туди тудою навіщо нащо чому отож еге угу ага нє ні
	йти йду йдеш йде йдемо йдете йдуть іти іду ідеш іде ідемо ідуть пішов пішла пішли піду підеш піде підемо
	підуть ходити ходжу ходиш ходить ходимо ходять ходив ходила ходили їхати їду їдеш їде їдемо їдуть поїхав
	поїхала поїхали приходь прийду прийдеш прийде прийдемо прийшов прийшла прийшли
	писати пишу пишеш пише пишемо пишуть писав писала писали напиши напишу напишеш напише напишемо напишіть
	написав написала написали
	казати кажу кажеш каже кажемо кажуть казав казала казали скажи скажу скажеш скаже скажіть сказав сказала
	сказали говорити говорю говориш говорить говоримо говорять говорив говорила говорили поговорити
	поговоримо поговорю
	знати знаю знаєш знає знаємо знаєте знають знав знала знали дізнатися
	хотіти хочу хочеш хоче хочемо хочете хочуть хотів хотіла хотіли хотілося
	думати думаю думаєш думає думаємо думають думав думала думали подумаю подумай здається здалося видається
	бачити бачу бачиш бачить бачимо бачать бачив бачила бачили побачимо побачу побачення дивитися дивлюся
	дивись дивіться подивимось подивимося подивлюсь глянь гляну
	робити роблю робиш робить робимо роблять робив робила робили зробити зроблю зробиш зробить зробимо
	зробив зробила зробили
	могти можу міг могла могли зможу зможеш зможе зможемо вмію вмієш
	мати маю маєш має маємо маєте мають мав мала мали
	дати дам даси дасть дамо дав дала дали дай дайте брати беру береш бере візьму візьми взяв взяла взяли
	стати стану стане почати почав почала почали давайте чекати чекаю чекаємо чекай зачекай
	буває було бувало вийти вийшло вийде виходить гуляти гуляю гуляємо гуляли погуляти погуляємо
	їсти їм їси поїв поїла пити пю жити живу
	питати питаю питання питанням запитати відповісти відповідь допомогти допоможіть допоможе
	переживай переживайте хвилюйся розумію розумієш зрозуміло зрозумів зрозуміла памятаю памятаєш нагадай
	люблю любиш подобається скоро тут
	обговорювали обговорював обговорювала обговорили обговорив обговорила обговорюємо обговорюєте обговорити
	вирішили вирішив вирішила вирішуємо вирішувати вирішувала вирішували вирішимо рішили домовились домовилися
	домовився домовилась домовлялися домовлялись розмовляли розмовляв розмовляла розмовляємо розмовляти
	балакали згадували згадував згадувала згадали
`

const ruCommon = `
	серьезно серьёзно даешь даёшь капец жесть короч красава красавчик молодец молодцы подождите прикинь прикиньте реально блин офигеть офигенно треш ваще ничосе прям ого чекайте
	без более будет будем будешь будете будут буду бывает был была были было быть вам вами вас ваш ваша ваше
	ваши вдруг ведь весь вместе вместо вне во вокруг вообще вот впрочем все всегда всего всем всеми всех всю
	вся где говорил говорят даже два две для его ее ей ему если есть еще ещё же зачем здесь знаю из-за или им
	ими иногда их как какая какие какой какое когда конечно кого кому которая которые который кроме кто кто-то
	куда ладно лишь лучше между меня мне много может можно мой моя мое мои мною мочь мы над надо наконец нам
	нами нас наш наша наше наши него нее ней нельзя нем нет нибудь никогда никто ним ними них ничего ничто но
	ну нужно нужен нужна нужны об однако около он она они оно опять от очень перед по под после потом потому
	почему почти при про просто раз разве сам сама само сами свой своя свое свои своего своей своим себе себя
	сегодня сейчас сколько скоро слишком сначала снова со совсем так также такая такие такой там тебе тебя тем
	теперь то тобой тогда того тоже только том тот тут ты уже хоть чего чей чем через что чтобы чтоб чуть эти
	этим этих это этого этой этом этот эту
	спасибо пожалуйста хорошо хороший хорошая хорошее хороших плохо доброе доброго доброй здравствуйте
	здравствуй привет приветик пока утро утра вечер вечера ночи день дня дни вчера
	завтра послезавтра утром вечером днем ночью отлично классно круто супер нормально окей ладно конечно
	смешно весело грустно жаль интересно странно правда точно согласен согласна вкусно страшно страшного шутка
	шучу шутки люди людей людям ребята друзья народ дела дело кажется казалось
	наверное возможно действительно вроде типа короче значит кстати например вообще-то немного большое большой
	очень-то быстро медленно часто редко давно недавно всё кое
	идти иду идешь идет идем идете идут пошел пошла пошли пойду пойдешь пойдет пойдем ходить хожу ходит ходим
	ехать еду едешь едет едем поехал поехали приходи приду придешь придет придем пришел пришла пришли
	писать пишу пишешь пишет пишем пишут писал писала писали напиши напишу напишет напишем написал написала
	написали
	говорить говорю говоришь говорит говорим поговорим поговорить сказать скажу скажешь скажет скажи скажите
	сказал сказала сказали
	знать знаешь знает знаем знаете знают знал знала знали
	хотеть хочу хочешь хочет хотим хотите хотят хотел хотела хотели
	думать думаю думаешь думает думаем думают думал думала думали подумаю подумай
	видеть вижу видишь видит видим видел видела видели увидим увидимся посмотрим посмотрю смотри смотрите
	гляну глянь делать делаю делаешь делает делаем делают делал делала делали сделать сделаю сделает сделаем
	сделал сделала сделали могу можешь можем можете могут мог могла могли смогу сможешь сможет
	иметь имею дать дам дашь даст дадим дал дала дали дай дайте давай давайте брать беру берешь возьму возьми
	взял взяла взяли стать стану станет начать начал начала ждать жду ждем жди подожди
	гулять гуляю гуляем гуляли погулять есть ешь пить пью жить живу
	спросить вопрос вопросы ответить ответ помочь помогите поможет переживай волнуйся понимаю понимаешь
	понятно понял поняла помню помнишь напомни люблю любишь нравится
	обсуждали обсуждал обсуждала обсудили обсудить обсуждаем решили решил решила решаем решать
	договорились договорился договорилась договаривались разговаривали разговаривал разговаривала болтали
	упоминали вспоминали
`

const enCommon = `
	damn omg wtf dude bro crazy insane awesome amazing literally bruh
	about above across after again against ago all almost along already also although always among and another
	any anybody anyone anything anyway anywhere are aren't around ask asked away back bad basically because
	been before being below best better between big bit both but came can can't cannot care come comes coming
	cool could couldn't day days did didn't does doesn't doing done don't down during each either else enough
	even evening ever every everybody everyone everything exactly far feel few find fine first for found from
	fun funny gave get gets getting give given gives going gone gonna good got gotta great guess guy guys had
	hadn't happen happened has hasn't have haven't having hear heard hello help her here hers herself hey him
	himself his hope how however i'll i'm i've idea into isn't it'll its itself just keep kind knew know
	knows last late later least leave less let like liked little live lol long look looked looking looks lot
	lots love made make makes making many may maybe mean means meet might mine more morning most mostly much
	must mustn't myself nah near need needs neither never new next nice night nobody none nope nor not nothing
	now nowhere off often okay old once one ones only onto other others ought our ours ourselves out over own
	people perhaps please pretty probably put quite rather really right said same saw say saying says see
	seem seemed seems seen send sent shall she should shouldn't since some somebody someone something sometimes
	somewhere soon sorry sort still stop stuff such sure take taken takes taking talk talked talking tell
	than thank thanks that the their theirs them themselves then there there's therefore these they they're
	thing things think thinking this those though thought through thus time today together told tomorrow
	tonight too took totally tried try trying two under until upon use used very wait want wanted wants was
	wasn't way well went were weren't what whatever when whenever where whether which while who
	whoever whole whom whose why will with within without won't wonder would wouldn't wow
	wrong yeah year yes yesterday yet you you're your yours yourself yourselves yep later see welcome bye
	remember remind write wrote written walk eat drink joke joking seriously actually anymore
	discuss discussed discussing decide decided deciding agree agreed chatted chatting mention mentioned
`

const esCommon = `
	algo alguien algún alguna algunos allí ahí ahora además antes apenas aquí así aún aunque bien bueno buena
	buenos buenas cada casi claro como cómo con contigo conmigo creo cual cuál cuando cuándo cuanto cuánto
	cuenta del desde después días donde dónde durante ella ellas ellos entonces entre era eran eres esa esas
	ese eso esos esta está estaba estamos están estar estas estás este esto estos estoy fue fueron gente
	gracias gusta hace hacen hacer haces hacia hago han has hasta hay hemos hola hoy las les los luego mañana
	más mejor menos mía mientras mío mis mismo mucho muchos muy nada nadie ningún ninguna noche noches nos
	nosotros nuestra nuestro nunca otra otro para pero poco podemos poder podría por porque pues puede pueden
	puedes puedo que qué querer quien quién quiero quieres sabe saber sabes salud saludos según ser siempre
	sin sino sobre solo sólo somos son soy sus también tampoco tan tanto tarde tengo tiene tienen tienes toda
	todavía todo todos tus tuyo una unas uno unos usted ustedes vale vamos van vas vaya veces ver
	verdad vez voy vosotros ayer jaja genial vale perdón favor adiós chao decir digo dice dices sé creer
	hablamos hablábamos hablar hablaron habló hablé hablaban decidimos decidieron decidió decidido dijimos
	dijeron dijo discutimos discutido comentamos acordamos charlamos conversamos
`

const frCommon = `
	ainsi alors après assez aujourd aujourd'hui aussi autre autres aux avant avec avez avoir avons bah bien
	bon bonne bonjour bonsoir beaucoup car cela celle celui ces cet cette ceux chaque chez comme comment
	contre dans des depuis deux devant dire dis dit donc dont elle elles encore enfin ensuite entre est était
	êtes être eux fais faire fait faites faut fois font gens hier ici ils jamais jour journée juste leur leurs
	lui mais malgré mec merci mes mieux moi moins mon même nos notre nous nouveau oui par parce pas pendant
	peu peut peux plus plutôt pour pourquoi pouvez pouvoir presque puis quand que quel quelle quelque
	quelqu'un quelques qui quoi rien sais sait salut sans savoir sera serait ses soir sois sommes son sont
	sous suis sur tant tard tellement tes toi ton toujours tous tout toute toutes très trop tu une
	vais vas venir vers veut veux vie viens voici voilà voir vois vos votre vouloir vous vraiment vrai
	c'est j'ai j'en n'est d'accord désolé plaît demain salut coucou super génial crois pense
	discuté discutions discutait discute discuter décidé décider décidions décidés parlé parlions parlait parler
	parlez convenu évoqué
`

const ptCommon = `
	agora ainda além algo alguém algum alguma ali antes aos apenas aqui assim até bem boa boas bom bons cada
	certo coisa coisas com como contra dar das dela dele delas deles depois desde deu dia dias dizer digo
	disse dos duas dois ela elas ele eles então entre era eram essa essas esse esses esta está estamos estão
	estar estas estás este estes estou fazer faz faço fez fica ficar foi foram gente hoje isso isto lhe lhes
	mais mas mesmo meu meus minha minhas muito muita muitos não nada nas nem nenhum ninguém noite nos nós
	nossa nosso num numa nunca obrigado obrigada olá onde ontem outra outro outros para pela pelo pode podem
	poder pois por porque pouco preciso qual quais quando quanto quase que quem quer quero sabe saber sei
	sem sempre sendo ser será seu seus sim sobre sua suas também tão tarde tem temos tenho ter teu teve tinha
	toda todas todo todos tua tudo uma umas uns vai vamos vão vem vendo ver vez vezes você vocês vou
	amanhã valeu beleza tchau desculpa favor acho achar pensar penso falar falo falou
	falamos falávamos falaram falei discutimos decidimos decidiram decidiu conversamos conversávamos
	combinamos dissemos disseram
`

const idCommon = `
	ada adalah agak agar akan aku amat anda antara apa apakah apalagi atas atau bagaimana bagi bagus bahkan
	bahwa baik banyak baru bawah beberapa begini begitu belum benar berapa besok biar bila bisa boleh bukan
	buat cuma dalam dan dapat dari dengan depan dia dong dulu enak gak gimana halo hanya harus hari ingin
	ini itu jadi jangan jika juga kalau kalian kami kamu kan kapan karena kasih kayak kemarin kembali kenapa
	kepada ketika kita lagi lain lalu lebih lewat maaf maka malam mana masih mau memang mereka mungkin
	nah nanti nggak orang pada pagi paling para pasti perlu pernah saja saat sama sambil sampai sana sangat
	saya sebab sebelum sebuah sedang sedikit sejak sekali sekarang selalu selamat seluruh semua sendiri
	seperti sering setelah setiap siang siapa sih sini sore suatu sudah supaya tadi tahu tak tanpa tapi
	telah tentang tentu terima terlalu termasuk tersebut tetapi tidak tolong tuh untuk waktu yang yuk
	bilang pikir tau udah aja banget
	membahas dibahas bahas bicarakan dibicarakan bicara berbicara membicarakan putuskan diputuskan memutuskan
	sepakat ngobrol mengobrol
`

const hiCommon = `
	अगर अच्छा अच्छी अपना अपनी अपने अब अभी आज आया आप आपका आपकी आपके इन इस इसका इसके इसमें इसलिए उन उस उसका उसकी उसके
	ऐसा ऐसे एक ओर और कई कब कभी कम कर करके करता करती करते करना करने करें करो कल कहा कहाँ कहता कहते का कि किया
	किस किसी की कुछ के को कोई कौन क्या क्यों गई गए गया चाहिए जब जहाँ जा जाता जाते जाने जैसा जैसे जो ज्यादा
	तक तब तरह तुम तुम्हारा तुम्हें तो था थी थे दिन दिया दो दोनों धन्यवाद नमस्ते नहीं ने पर पहले पास
	फिर बस बहुत बाद बार बात भी मगर मुझे मुझको में मेरा मेरी मेरे मैं यदि यह यहाँ या यही ये रहा रही रहे
	लिए लेकिन लोग वह वहाँ वाला वाली वाले वे शायद सब सभी साथ सिर्फ से हम हमारा हमें हर हाँ ही हुआ हुई
	हुए हूँ है हैं हो होगा होता होती होते होना ठीक कैसे कैसा सकता सकते सकती
	चर्चा फैसला निर्णय बातचीत बताया बोला बोले हमने आपने तुमने मैंने उन्होंने
`
