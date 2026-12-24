//go:build testtools

package modules

import (
	"strconv"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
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

