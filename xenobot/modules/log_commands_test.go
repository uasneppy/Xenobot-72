//go:build testtools

package modules

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/admin"
	"github.com/uasneppy/Xenobot-72/xenobot/db/connections"
	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// commandEnv is auditEnv with the modules whose commands change a setting.
type commandEnv struct{ *auditEnv }

func newCommandEnv(t *testing.T) *commandEnv {
	t.Helper()
	e := &commandEnv{newAuditEnv(t)}
	for _, load := range []func(){
		func() { LoadFilters(e.dispatcher) }, func() { LoadNotes(e.dispatcher) },
		func() { LoadBlacklists(e.dispatcher) }, func() { LoadLocks(e.dispatcher) },
		func() { LoadRules(e.dispatcher) }, func() { LoadGreetings(e.dispatcher) },
		func() { LoadWarns(e.dispatcher) }, func() { LoadReports(e.dispatcher) },
		func() { LoadAISpam(e.dispatcher) }, func() { LoadTimezone(e.dispatcher) },
		func() { LoadLanguage(e.dispatcher) }, func() { LoadReactions(e.dispatcher) },
		func() { LoadAdmin(e.dispatcher) }, func() { LoadDisabling(e.dispatcher) },
		func() { LoadPin(e.dispatcher) }, func() { LoadConnections(e.dispatcher) },
		func() { LoadFederations(e.dispatcher) }, func() { LoadAntiRaid(e.dispatcher) },
		func() { LoadPresence(e.dispatcher) },
	} {
		load()
	}
	t.Cleanup(func() {
		for _, model := range []any{&models.ChatFilters{}, &models.Notes{}, &models.NotesSettings{}} {
			db.DB.Where("chat_id = ?", e.chat.Id).Delete(model)
		}
	})
	return e
}

func (e *commandEnv) say(text string) func() {
	return func() { e.sendIn(e.chat, e.owner, text) }
}

// reply sends text as the owner in reply to a message of target.
func (e *commandEnv) reply(text string, target gotgbot.User) func() {
	return func() {
		id := e.updateID()
		update := &gotgbot.Update{UpdateId: id, Message: &gotgbot.Message{
			MessageId: id, Date: 1, Chat: e.chat, From: &e.owner, Text: text,
			ReplyToMessage: &gotgbot.Message{MessageId: id - 1, Date: 1, Chat: e.chat, From: &target, Text: "x"},
		}}
		if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
			e.t.Fatalf("ProcessUpdate(%d): %v", id, err)
		}
	}
}

// tap presses the button data of the newest message of the env's chat.
func (e *commandEnv) tap(marker string) func() {
	return func() {
		sent := e.fake.sentTo(e.chat.Id)
		for i := len(sent) - 1; i >= 0; i-- {
			for _, button := range settingsAllButtons(staffKeyboardOf(sent[i].Params["reply_markup"])) {
				if strings.Contains(button.CallbackData, marker) {
					e.pressRaw(e.chat, e.owner, sent[i].MessageID, button.CallbackData)
					return
				}
			}
		}
		e.t.Fatalf("no button with %q", marker)
	}
}

type commandCase struct {
	name string
	act  func()
	want []string // empty for a command that posts nothing
}

func (e *commandEnv) runCommands(t *testing.T, cases []commandCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e.t = t
			if len(c.want) == 0 {
				e.noPost(t, c.act)
				return
			}
			post := e.onePost(t, c.act)
			for _, want := range append([]string{"⚙️ #SETTINGS", "Who:</b> <a href=\"tg://user?id=" + strconv.FormatInt(e.owner.Id, 10)}, c.want...) {
				if !strings.Contains(post, want) {
					t.Errorf("post lacks %q:\n%s", want, post)
				}
			}
		})
	}
}

func TestCommandLogLists(t *testing.T) {
	e := newCommandEnv(t)
	e.runCommands(t, []commandCase{
		{"lock", e.say("/lock url"), []string{"Section:</b> 🔐", "→"}},
		{"lock again", e.say("/lock url"), nil},
		{"unlock", e.say("/unlock url"), []string{"→"}},
		{"filter", e.say("/filter hi there"), []string{"Added:</b> hi"}},
		{"stop", e.say("/stop hi"), []string{"Removed:</b> hi"}},
		{"blacklist", e.say("/addblacklist badword"), []string{"Added:</b> badword"}},
		{"blacklist action", e.say("/blacklistaction ban"), []string{"→"}},
		{"unblacklist", e.say("/rmblacklist badword"), []string{"Removed:</b> badword"}},
		{"save", e.say("/save n1 secret text"), []string{"Added:</b> n1"}},
		{"privnote", e.say("/privnote on"), []string{"Private notes:</b> Off → On"}},
		{"privnote again", e.say("/privnote on"), nil},
		{"clear", e.say("/clear n1"), []string{"Removed:</b> n1"}},
	})
	for _, post := range e.posts() {
		if strings.Contains(post, "secret text") {
			t.Errorf("a note's contents are posted:\n%s", post)
		}
	}
}

func TestCommandLogOverwriteAndClear(t *testing.T) {
	e := newCommandEnv(t)
	e.say("/filter hi one")()
	e.say("/save n1 one")()
	e.say("/addblacklist badword")()
	e.say("/addreaction yay 👍")()
	e.runCommands(t, []commandCase{
		{"filter card", e.say("/filter hi two"), nil},
		{"filter overwrite", e.tap("filters_overwrite"), []string{"Filter replaced:</b> hi"}},
		{"note card", e.say("/save n1 two"), nil},
		{"note overwrite", e.tap("notes.overwrite"), []string{"Note replaced:</b> n1"}},
		{"stopall card", e.say("/stopall"), nil},
		{"stopall", e.tap("rmAllFilters"), []string{"Filters:</b> 1 → 0"}},
		{"clearall card", e.say("/clearall"), nil},
		{"clearall", e.tap("rmAllNotes"), []string{"Notes:</b> 1 → 0"}},
		{"rmallbl card", e.say("/rmallbl"), nil},
		{"rmallbl", e.tap("rmAllBlacklist"), []string{"Blacklist words:</b> 1 → 0"}},
		{"reset reactions", e.say("/resetreactions"), []string{"Reactions:</b> 1 → 0"}},
	})
}

func TestCommandLogTexts(t *testing.T) {
	e := newCommandEnv(t)
	e.runCommands(t, []commandCase{
		{"setrules", e.say("/setrules be kind"), []string{"Section:</b> 📜"}},
		{"privaterules", e.say("/privaterules on"), []string{"Private rules:</b> Off → On"}},
		{"rules button", e.say("/rulesbutton Read me"), []string{"Rules button:</b> none → Read me"}},
		{"rules button reset", e.say("/resetrulesbutton"), []string{"Rules button:</b> Read me → none"}},
		{"clearrules", e.say("/clearrules"), []string{"→"}},
		{"welcome off", e.say("/welcome off"), []string{"Section:</b> 🎉", "On → Off"}},
		{"setwelcome", e.say("/setwelcome hello secretword"), []string{"→"}},
		{"resetwelcome", e.say("/resetwelcome"), []string{"→"}},
		{"goodbye off", e.say("/goodbye off"), []string{"→"}},
		{"setgoodbye", e.say("/setgoodbye bye"), []string{"→"}},
		{"cleanwelcome", e.say("/cleanwelcome on"), []string{"→"}},
		{"cleangoodbye", e.say("/cleangoodbye on"), []string{"→"}},
		{"cleanservice", e.say("/cleanservice on"), []string{"Section:</b> 🧹", "→"}},
		{"autoapprove", e.say("/autoapprove on"), []string{"→"}},
		{"autoapprove again", e.say("/autoapprove on"), nil},
	})
	for _, post := range e.posts() {
		if strings.Contains(post, "Buttons:") {
			t.Errorf("an absent button list reads as changed:\n%s", post)
		}
		if strings.Contains(post, "secretword") {
			t.Errorf("a welcome's text is posted:\n%s", post)
		}
	}
}


func TestCommandLogLimits(t *testing.T) {
	withAISpamConfigured(t)
	e := newCommandEnv(t)
	member := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Mia"}
	e.runCommands(t, []commandCase{
		{"captcha on", e.say("/captcha on"), []string{"→"}},
		{"captchamode", e.say("/captchamode text"), []string{"→"}},
		{"captchatime", e.say("/captchatime 5"), []string{"→"}},
		{"captchaaction", e.say("/captchaaction ban"), []string{"→"}},
		{"captcha attempts", e.say("/captchamaxattempts 5"), []string{"CAPTCHA attempts:</b> 3 → 5"}},
		{"setflood", e.say("/setflood 8"), []string{"→ 8"}},
		{"setflood again", e.say("/setflood 8"), nil},
		{"floodmode", e.say("/setfloodmode ban"), []string{"→"}},
		{"delflood", e.say("/delflood on"), []string{"→"}},
		{"warnlimit", e.say("/setwarnlimit 5"), []string{"3 → 5"}},
		{"warnmode", e.say("/setwarnmode ban"), []string{"→"}},
		{"reports off", e.say("/reports off"), []string{"On → Off"}},
		{"reports ping", e.say("/reports ping 3"), []string{"→ 3"}},
		{"reports block", e.reply("/reports block", member), []string{"Blocked from reporting:</b> <a href=\"tg://user?id=" + strconv.FormatInt(member.Id, 10), "#id" + strconv.FormatInt(member.Id, 10)}},
		{"reports block again", e.reply("/reports block", member), nil},
		{"reports unblock", e.reply("/reports unblock", member), []string{"Allowed to report again:</b> <a"}},
		{"aispam", e.say("/aispam on"), []string{"Section:</b> 🧠", "→"}},
		{"autolockdown", e.say("/autolockdown joins 20"), []string{"→"}},
		{"autoantiraid", e.say("/autoantiraid 25"), []string{"25"}},
		{"timezone", e.say("/timezone Europe/Warsaw"), []string{"Europe/Warsaw"}},
		{"anonadmin", e.say("/anonadmin on"), []string{"→"}},
	})
	t.Run("the language button", func(t *testing.T) {
		e.t = t
		post := e.onePost(t, func() {
			e.pressRaw(e.chat, e.owner, e.updateID(), encodeCallbackData("change_language", map[string]string{"l": "es"}))
		})
		for _, want := range []string{"Idioma", "English → Español"} {
			if !strings.Contains(post, want) {
				t.Errorf("post lacks %q:\n%s", want, post)
			}
		}
	})
}


func TestCommandLogOther(t *testing.T) {
	e := newCommandEnv(t)
	fed, err := federations.CreateFederation(e.owner.Id, "Neighbours")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	e.runCommands(t, []commandCase{
		{"disable", e.say("/disable flood rules"), []string{"Commands turned off:</b> /flood, /rules"}},
		{"disable again", e.say("/disable flood"), nil},
		{"enable", e.say("/enable flood"), []string{"Commands turned on:</b> /flood"}},
		{"disabledel", e.say("/disabledel on"), []string{"Delete disabled commands:</b> Off → On"}},
		{"antichannelpin", e.say("/antichannelpin on"), []string{"Anti-channel pin:</b> Off → On"}},
		{"cleanlinked", e.say("/cleanlinked on"), []string{"Delete linked channel posts:</b> Off → On"}},
		{"allowconnect", e.say("/allowconnect off"), []string{"Member connections:</b> On → Off"}},
		{"joinfed", e.say("/joinfed " + fed.FedID), []string{"Joined federation:</b> Neighbours"}},
		{"quietfed", e.say("/quietfed on"), []string{"Quiet federation bans:</b> Off → On"}},
		{"leavefed", e.say("/leavefed"), []string{"Left federation:</b> Neighbours"}},
		{"quiet", e.say("/quiet 2h"), []string{"Quiet mode:</b> Off → "}},
		{"quiet off", e.say("/quiet off"), []string{"→ Off"}},
	})
}


func TestCommandLogWho(t *testing.T) {
	e := newCommandEnv(t)
	member := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Mia"}
	e.noPost(t, func() { e.sendIn(e.chat, member, "/setflood 8") })

	t.Run("an anonymous admin is not named", func(t *testing.T) {
		e.t = t
		if err := admin.SetAnonAdminMode(e.chat.Id, true); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = admin.SetAnonAdminMode(e.chat.Id, false) })
		post := e.onePost(t, func() {
			id := e.updateID()
			bot := gotgbot.User{Id: lockdownGroupAnonymousBot, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"}
			update := &gotgbot.Update{UpdateId: id, Message: &gotgbot.Message{
				MessageId: id, Date: 1, Chat: e.chat, From: &bot, SenderChat: &e.chat, Text: "/setflood 9",
			}}
			if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
				t.Fatal(err)
			}
		})
		if !strings.Contains(post, "Who:</b> an admin") || strings.Contains(post, "1087968824") {
			t.Errorf("post names an anonymous admin:\n%s", post)
		}
	})

	t.Run("a command in private posts in the connected group's log", func(t *testing.T) {
		e.t = t
		if err := connections.ConnectId(e.owner.Id, e.chat.Id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = connections.DisconnectId(e.owner.Id) })
		post := e.onePost(t, func() { e.sendPrivate(e.owner, "/setflood 7") })
		if !strings.Contains(post, "<code>"+strconv.FormatInt(e.chat.Id, 10)+"</code>") {
			t.Errorf("post is not about the group:\n%s", post)
		}
	})
}

// TestCommandLogQuietPhrase: an administrator who tells the bot to be quiet is logged as /quiet is.
func TestCommandLogQuietPhrase(t *testing.T) {
	e := newCommandEnv(t)
	msg := gotgbot.Message{MessageId: e.updateID(), Date: 1, Chat: e.chat, From: &e.owner, Text: "be quiet"}
	post := e.onePost(t, func() { chatQuietAsked(e.bot, &msg, e.owner.Id, chatPhrase{span: time.Hour}) })
	if !strings.Contains(post, "Quiet mode:</b> Off → ") {
		t.Errorf("post lacks the quiet time:\n%s", post)
	}
}
