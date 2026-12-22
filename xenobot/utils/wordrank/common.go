package wordrank

// common holds the tokens of very common words: small talk, pronouns, question and filler words and
// the tags of media lines. Words under 3 runes are never tokens, so they need no entry. A word is
// listed in the forms people type, because the stem of one form is not always another's.
var common = func() map[string]struct{} {
	set := map[string]struct{}{}
	for _, words := range []string{
		// uk
		`дякую дякуємо дяки спасибі добре добрий доброго добра доброї добраніч привіт вітаю бувай ранок ранку
		вечір вечора день дня ночі так тут там тоді зараз вже уже ще дуже все всі всім всіх усі усім хто що щось
		чого чому коли куди звідки який яка яке які якщо але або тому для про при без над під від його її їх
		мене мені мною тебе тобі нас нам вас вам вони вона воно цей ця це ці той той його мій моя моє мої твій
		твоя наш наша ваш ваша свій своя був була було були буде будуть бути есть можна можеш можу треба хочу
		хочеш знаю знаєш знає думаю думаєш кажу каже казав казала сказав сказала скажи нагадай пам'ятаєш
		привітик ладно гаразд звісно звичайно прошу будь ласка справи сьогодні завтра вчора чудово класно
		супер норм нормально окей теж також навіть просто може мабуть трохи багато`,
		// ru
		`спасибо хорошо хороший доброе доброй здравствуйте здравствуй пока утро утра вечер вечера ночи что чего
		чтото кто где когда куда почему как какой какая какое какие если или потому для про без над под его
		она они оно меня мне тебя тебе нас нам вас вам этот эта это эти тот мой моя мое мои твой наш ваш свой
		был была было были будет будут быть есть можно можешь могу надо нужно хочу хочешь знаю знаешь знает
		думаю думаешь говорю говорит сказал сказала скажи напомни помнишь ладно конечно пожалуйста дела сегодня
		завтра вчера отлично классно супер нормально окей тоже также даже просто может наверное немного много
		большое очень уже еще ещё все всем всех тут там тогда сейчас`,
		// en
		`thanks thank you yes not the and are was were have has had will would could should can did does done
		what when where who why how which that this these those there here then than them they their our your
		his her its him she from with about into over just also very much many some any all one out get got
		good great nice cool fine okay yeah nope hello hey bye morning evening night today tomorrow yesterday
		please sorry welcome know think tell said say says remember remind want need like really maybe now
		again still too well right sure lol`,
		// es, fr, pt
		`gracias hola bien muy bueno buenos buenas días noches que como cuando donde por para con sin pero
		porque este esta esto ese esa eso los las una unos unas del sus mis tus hay está están ser fue son
		merci bonjour bonsoir salut bien très bon bonne que qui quoi quand comment pour avec sans mais parce
		les des une est sont cette ces mon ton son mes tes ses pas plus oui non
		obrigado obrigada olá bom boa dias noite muito bem que como quando onde por para com sem mas porque
		este esta isso esse essa uma uns umas dos das seu sua meu minha não sim está estão foi são`,
		// id, hi
		`terima kasih halo selamat pagi siang sore malam baik bagus yang dan itu ini apa kapan mana siapa
		kenapa bagaimana dengan untuk dari tapi karena sudah belum akan bisa tidak iya juga saja lagi ada
		धन्यवाद नमस्ते अच्छा ठीक है हैं था थी थे क्या कब कहाँ कौन क्यों कैसे और लेकिन यह वह मैं हम आप तुम
		मुझे हमें नहीं हाँ भी तो ही कुछ बहुत आज कल`,
		// media tags of logged lines
		`photo video sticker voice audio document animation фото відео видео стікер стикер`,
	} {
		eachToken(words, make([]byte, 0, 64), func(tok []byte) { set[string(tok)] = struct{}{} })
	}
	return set
}()
