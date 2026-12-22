package main

import (
	"fmt"
	"strings"
)

// text is one thing the program says, in both languages.
type text struct{ en, uk string }

func render(lang, key string, args ...any) string {
	t := texts[key].uk
	if lang == "en" {
		t = texts[key].en
	}
	if len(args) == 0 {
		return t
	}
	return fmt.Sprintf(t, args...)
}

// langOf reads -lang before the other options are checked, so that even a
// mistake in them is explained in the chosen language.
func langOf(args []string) string {
	for i, a := range args {
		name, value, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || name != "lang" {
			continue
		}
		if !hasValue && i+1 < len(args) {
			value = args[i+1]
		}
		if value == "en" {
			return "en"
		}
	}
	return "uk"
}

// userError is a failure the person has to read. Error() is English, for the
// report.
type userError struct {
	key   string
	args  []any
	cause error
}

func (e *userError) Error() string { return e.in("en") }

func (e *userError) Unwrap() error { return e.cause }

func (e *userError) in(lang string) string {
	msg := render(lang, e.key, e.args...)
	if e.cause != nil {
		msg += ": " + e.cause.Error()
	}
	return msg
}

func fail(key string, args ...any) error { return &userError{key: key, args: args} }

func failBecause(cause error, key string) error { return &userError{key: key, cause: cause} }

var texts = map[string]text{
	// before the test
	"usage": {
		`usage: livetest <join|tag|ephemeral> -group <ID of the test group, like -1001234567890> [-lang uk|en] [-url <https page for join>]
The throwaway bot's token is read from the LIVETEST_TOKEN environment variable.`,
		`як запускати: livetest <join|tag|ephemeral> -group <ID тестової групи, наприклад -1001234567890> [-lang uk|en] [-url <https-сторінка для join>]
Токен тестового бота програма бере зі змінної LIVETEST_TOKEN.`,
	},
	"no_command":  {"say which test: join, tag or ephemeral", "напишіть, який тест запустити: join, tag або ephemeral"},
	"bad_command": {"the first word must be join, tag or ephemeral", "перше слово має бути join, tag або ephemeral"},
	"bad_options": {"could not understand the options", "не вдалося зрозуміти параметри"},
	"bad_lang":    {"-lang must be uk or en", "-lang може бути uk або en"},
	"no_group": {
		"-group is needed: the ID of the test group, a number that starts with -100",
		"потрібен -group: ID тестової групи, число, що починається з -100",
	},
	"bad_url":   {"-url must be an https address", "-url має бути адресою https"},
	"no_folder": {"cannot find the current folder", "не вдається визначити поточну папку"},
	"no_token": {
		"set LIVETEST_TOKEN to the token of your THROWAWAY bot first (see README.md)",
		"спершу запишіть у LIVETEST_TOKEN токен ТЕСТОВОГО бота (див. README.md)",
	},
	"bad_token": {
		"LIVETEST_TOKEN does not look like a bot token. Copy it again from @BotFather",
		"LIVETEST_TOKEN не схожий на токен бота. Скопіюйте його з @BotFather ще раз",
	},
	"same_bot_env": {
		"refusing to start: LIVETEST_TOKEN is the bot in BOT_TOKEN from the environment. This test changes group members and answers join requests, so it must never run on your real bot. Make a new throwaway bot with @BotFather",
		"не запускаюся: LIVETEST_TOKEN — це токен того самого бота, що й у змінній середовища BOT_TOKEN. Тест змінює учасників і відповідає на заявки, тому його не можна запускати на справжньому боті. Створіть нового тестового бота в @BotFather",
	},
	"same_bot_file": {
		"refusing to start: LIVETEST_TOKEN is the bot in BOT_TOKEN in %s. This test changes group members and answers join requests, so it must never run on your real bot. Make a new throwaway bot with @BotFather",
		"не запускаюся: LIVETEST_TOKEN — це токен того самого бота, що й у BOT_TOKEN у файлі %s. Тест змінює учасників і відповідає на заявки, тому його не можна запускати на справжньому боті. Створіть нового тестового бота в @BotFather",
	},
	"env_unreadable": {
		"refusing to start: cannot read %s to check it does not hold this bot",
		"не запускаюся: не вдається прочитати %s, щоб перевірити, чи там не цей бот",
	},
	"env_broken": {
		"refusing to start: cannot understand %s, so I cannot check that BOT_TOKEN there is another bot",
		"не запускаюся: не вдається розібрати %s, тому я не можу перевірити, що BOT_TOKEN там належить іншому боту",
	},

	// starting
	"no_bot":      {"could not reach the bot", "не вдалося зв'язатися з ботом"},
	"confirm_bot": {"Is @%s your throwaway bot?", "Це ваш тестовий бот — @%s?"},
	"not_my_bot": {
		"stopped: that is not the throwaway bot. Nothing was changed",
		"зупинено: це не тестовий бот. Нічого не змінено",
	},
	"webhook": {
		"this bot has a web hook set, so something else is using it. It does not look like a throwaway bot. Nothing was changed",
		"у цього бота є вебхук, отже ним користується щось інше. Це не схоже на тестового бота. Нічого не змінено",
	},
	"no_chat": {
		"the bot cannot see the test group (is it added there, is the -group number right?)",
		"бот не бачить тестової групи (чи додали ви його туди, чи правильний номер -group?)",
	},
	"not_supergroup": {
		"the test group must be a supergroup (see README.md)",
		"тестова група має бути супергрупою (див. README.md)",
	},
	"not_admin": {
		"The bot is not an admin of the group. Make it an admin (see README.md), or most answers will be errors.",
		"Бот не є адміном групи. Зробіть його адміном (див. README.md), інакше майже всі відповіді будуть помилками.",
	},

	// talking
	"yn":          {"%s (y/n)", "%s (напишіть так або ні)"},
	"yn_again":    {"Please type y or n and press Enter.", "Напишіть так або ні (чи y або n) і натисніть Enter."},
	"free":        {"%s (a few words, no names; Enter to skip)", "%s (кілька слів, без імен; Enter — пропустити)"},
	"enter":       {"Press Enter when you are ready.", "Натисніть Enter, коли будете готові."},
	"step":        {"Step %d. %s", "Крок %d. %s"},
	"waiting":     {"Waiting... (s and Enter skips this step, Ctrl+C stops the test)", "Чекаю... (s і Enter — пропустити крок, Ctrl+C — зупинити тест)"},
	"retrying":    {"Telegram did not answer, trying again", "Telegram не відповідає, пробую ще раз"},
	"back":        {"The connection is back.", "Зв'язок відновився."},
	"lost":        {"the connection to Telegram was lost. Check the internet and run the test again", "зв'язок із Telegram пропав. Перевірте інтернет і запустіть тест ще раз"},
	"in_use":      {"another program is using this bot, or the token is wrong", "цим ботом користується інша програма, або токен неправильний"},
	"skipped":     {"Skipped.", "Пропущено."},
	"error_line":  {"  Telegram: %s error: %s (%d ms)", "  Telegram: %s — помилка: %s (%d мс)"},
	"ok_line":     {"  Telegram: %s ok (%d ms)", "  Telegram: %s — успішно (%d мс)"},
	"not_sent":    {"%s was not sent: the program only acts in the test group", "%s не надіслано: програма діє лише в тестовій групі"},
	"failed":      {"The test could not go on: %v", "Тест не вдалося продовжити: %v"},
	"no_report":   {"Could not write the report: %v", "Не вдалося записати звіт: %v"},
	"report_path": {"The report is in this file. Send it back:\n%s", "Звіт у цьому файлі. Надішліть його:\n%s"},

	// the second account
	"send_again": {"Then send the command again.", "Потім надішліть команду ще раз."},
	"go_without": {"(s and Enter to go on without it)", "(s і Enter — продовжити без нього)"},
	"check_failed": {
		"Could not check whether the second account is in the group.",
		"Не вдалося перевірити, чи є другий акаунт у групі.",
	},
	"timed_out": {
		"The test stopped: nothing arrived from Telegram in time.",
		"Тест зупинено: від Telegram вчасно нічого не надійшло.",
	},
	"not_in_group": {
		"The second account is not in the group. From the second account, open the invite link and ask to join, then accept it by hand. If the account is in \"Removed users\" (group settings), take it off that list first.",
		"Другого акаунта немає в групі. З другого акаунта відкрийте посилання-запрошення й подайте заявку, а потім прийміть її вручну. Якщо акаунт є у списку «Видалені користувачі» (налаштування групи), спершу приберіть його звідти.",
	},
	"is_admin": {
		"That account is an admin. Use an account that is not an admin.",
		"Цей акаунт — адмін. Візьміть акаунт, який не є адміном.",
	},
	"no_command_seen": {
		"Nothing came. Is the second account in the group? If not, open the invite link, ask to join and accept it by hand, then run the test again.",
		"Нічого не надійшло. Чи є другий акаунт у групі? Якщо ні, відкрийте посилання-запрошення, подайте заявку, прийміть її вручну й запустіть тест ще раз.",
	},
	"in_group": {"The second account is in the group.", "Другий акаунт є в групі."},

	// join
	"join_need": {
		"You need: the second account is NOT in the group, and an invite link with \"Request admin approval\" on. No join request from it may be waiting: if one is, accept or decline it by hand.",
		"Потрібно: другого акаунта НЕМАЄ в групі, а в посиланні-запрошенні увімкнено схвалення адміністратором. Від нього не має бути заявки, що чекає: якщо є, прийміть або відхиліть її вручну.",
	},
	"join_step": {
		"Test: %s. If the second account is in the group, it must leave the group itself (do NOT remove it: removing bans it; if you did, take it off \"Removed users\" in the group settings). Then, from the second account, open the invite link and ask to join.",
		"Перевірка: %s. Якщо другий акаунт уже в групі, нехай він сам вийде з неї (НЕ видаляйте його: видалення банить; якщо вже видалили, приберіть його зі списку «Видалені користувачі» в налаштуваннях групи). Потім з другого акаунта відкрийте посилання-запрошення й подайте заявку.",
	},
	"case_page":    {"a page is shown to the person first, then they are let in", "людині спершу показують сторінку, а потім впускають"},
	"case_approve": {"let the person in", "впустити людину"},
	"case_decline": {"refuse the person", "відмовити людині"},
	"case_queue":   {"leave the decision to the admins", "залишити рішення адмінам"},
	"case_late":    {"let the person in, but answer too late", "впустити, але відповісти запізно"},
	"no_request":   {"No join request arrived. Going on to the next case.", "Заявка не надійшла. Переходжу до наступної перевірки."},
	"no_query": {
		"The request arrived, but with no query_id, so the bot cannot screen it. The bot must be chosen to process join requests: look in the group settings (join requests or invite links) and in the bot's settings in @BotFather. Then run this test again.",
		"Заявка надійшла, але без query_id, тому бот не може її перевіряти. Боту треба доручити обробляти заявки на вступ: пошукайте це в налаштуваннях групи (заявки або посилання-запрошення) та в налаштуваннях бота в @BotFather. Потім запустіть тест ще раз.",
	},
	"by_hand": {
		"Accept or decline the waiting request by hand, so the account can ask again.",
		"Прийміть або відхиліть заявку вручну, щоб акаунт міг подати нову.",
	},
	"late_wait":  {"Waiting %d s before answering, on purpose. Telegram's limit is 10 seconds.", "Навмисно чекаю %d с перед відповіддю. Ліміт Telegram — 10 секунд."},
	"q_opened":   {"Did a page open on the second account?", "Чи відкрилася сторінка в другому акаунті?"},
	"q_how":      {"How did the page appear (by itself, after a button, not at all)?", "Як з'явилася сторінка (сама, після кнопки, ніяк)?"},
	"close_page": {"Close the page. The program then lets the person in.", "Закрийте сторінку. Після цього програма впустить людину."},
	"q_member":   {"Is the second account in the group now?", "Чи другий акаунт тепер у групі?"},
	"q_saw":      {"What did the second account see?", "Що побачив другий акаунт?"},
	"q_waiting":  {"Do you, as an admin, see the request waiting for a decision?", "Чи бачите ви як адмін, що заявка чекає на рішення?"},

	// tag
	"tag_step": {
		"The second account (an ordinary member, NOT an admin) must be in the group. From it, send /tagme in the test group.",
		"Другий акаунт (звичайний учасник, НЕ адмін) має бути в групі. Надішліть з нього /tagme в тестову групу.",
	},
	"tag_set":    {"The bot sets the tag %q on the second account.", "Бот ставить другому акаунту тег %q."},
	"q_tag_seen": {"Do you see the tag next to the second account's name? (Send a message from it to check.)", "Чи видно тег біля імені другого акаунта? (Щоб перевірити, надішліть з нього повідомлення.)"},
	"tag_remove": {"The bot removes the tag.", "Бот прибирає тег."},
	"q_tag_gone": {"Is the tag gone?", "Чи зник тег?"},
	"tag_byhand": {
		"The bot sets its tag again. Then you, as an admin, change that member's tag BY HAND to a different word (not a name).",
		"Бот знову ставить свій тег. Потім як адмін змініть тег цього учасника ВРУЧНУ на інше слово (не ім'я).",
	},
	"q_could":   {"Did the app let you change the tag by hand?", "Чи дозволив застосунок змінити тег вручну?"},
	"tag_over":  {"The bot now tries to replace the tag you set by hand.", "Тепер бот пробує замінити тег, який ви поставили вручну."},
	"q_tag_now": {"What tag does the member have now: yours, the bot's (lt-again), or none?", "Який тег тепер в учасника: ваш, поставлений ботом (lt-again), чи тега немає?"},
	"read_back": {"  Read back: the tag is %s.", "  Перевірка: тег %s."},

	// ephemeral
	"eph_need": {
		"You need: the first account (you) and the second account, both looking at the test group. The second account must be logged in on ONE phone only: no computer, tablet or second phone. In airplane mode, Wi-Fi must be off too.",
		"Потрібно: перший акаунт (ваш) і другий, на обох відкрита тестова група. У другий акаунт треба увійти ЛИШЕ на одному телефоні: без комп'ютера, планшета чи другого телефона. У режимі польоту Wi-Fi теж має бути вимкнений.",
	},
	"here_step": {
		"From the second account (an ordinary member of the group), send /here in the test group.",
		"З другого акаунта (звичайного учасника групи) надішліть /here в тестову групу.",
	},
	"mode_online":  {"Keep the second account online.", "Другий акаунт має бути в мережі."},
	"mode_offline": {"This is the offline test: be ready to switch on airplane mode on the second phone right after you do it.", "Це перевірка без мережі: після надсилання будьте готові увімкнути режим польоту на другому телефоні."},
	"send_step":    {"From the second account, send /%s in the test group. %s", "З другого акаунта надішліть /%s у тестову групу. %s"},
	"press_step":   {"From the second account, press the button \"%s\" under the bot's message. %s", "З другого акаунта натисніть кнопку «%s» під повідомленням бота. %s"},
	"press_msg":    {"Live test: press the button.", "Тест: натисніть кнопку."},
	"press_btn":    {"Show me", "Показати"},
	"no_button":    {"The button message could not be sent, so the button cases are skipped.", "Повідомлення з кнопкою не вдалося надіслати, тому перевірки з кнопкою пропущено."},
	"private_msg":  {"Only you can see this. Live test.", "Це бачите тільки ви. Тест."},
	"changed_msg":  {"Changed. Live test.", "Змінено. Тест."},
	"go_offline":   {"Switch on airplane mode on the second phone NOW. The message is sent in %d s.", "Увімкніть режим польоту на другому телефоні ЗАРАЗ. Повідомлення піде через %d с."},
	"offline_on":   {"Switch airplane mode ON again on the second phone.", "Знову УВІМКНІТЬ режим польоту на другому телефоні."},
	"offline_off":  {"Switch airplane mode off on the second phone and wait a few seconds.", "Вимкніть режим польоту на другому телефоні й зачекайте кілька секунд."},
	"nothing":      {"Nothing arrived. Going on to the next case.", "Нічого не надійшло. Переходжу до наступної перевірки."},
	"q_refused":    {"Telegram refused. What did the second account see?", "Telegram відмовив. Що побачив другий акаунт?"},
	"q_who":        {"Who can see the message, and what does it look like?", "Хто бачить повідомлення і як воно виглядає?"},
	"q_sees":       {"Does the second account see the message \"%s\"?", "Чи бачить другий акаунт повідомлення «%s»?"},
	"q_first_sees": {"Does the FIRST account (you) see that message?", "Чи бачить це повідомлення ПЕРШИЙ акаунт (ви)?"},
	"q_changed":    {"Does the message now say \"%s\"?", "Чи тепер у повідомленні написано «%s»?"},
	"q_gone":       {"Is the message gone from the second account?", "Чи зникло повідомлення в другому акаунті?"},
	"q_odd":        {"Anything odd here (a second copy, a notification, a late arrival)?", "Чи було щось дивне (друга копія, сповіщення, запізнення)?"},
}
