//go:build testtools

package modules

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/greetings"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// settingsEditPageFor opens the editor page pageKey of the env's chat, in the group menu or in the
// owner's private chat, and returns the message ID plus a press function that sends the given fields
// of the page in the same place.
func settingsEditPageFor(env *settingsEnv, owner gotgbot.User, pageKey string, private bool) (int64, func(msgID int64, kv ...string)) {
	env.t.Helper()
	if private {
		msgID := openEditPagePrivate(env, owner, pageKey)
		return msgID, func(id int64, kv ...string) {
			env.pressPrivate(owner, id, env.privateFields(env.chat.Id, kv...))
		}
	}
	msgID := openEditPage(env, owner, pageKey)
	return msgID, func(id int64, kv ...string) {
		env.press(owner, id, env.groupFields(owner, kv...))
	}
}

// settingsOncePage opens the Welcome page of the env's chat for the Greet once tests.
func settingsOncePage(env *settingsEnv, owner gotgbot.User, private bool) (int64, func(msgID int64, kv ...string)) {
	env.t.Helper()
	return settingsEditPageFor(env, owner, settingsPageWelcome, private)
}

// settingsOnceChat is the supergroup the env's chat stands for, as the join handlers see it.
func settingsOnceChat(env *settingsEnv) gotgbot.Chat {
	return gotgbot.Chat{Id: env.chat.Id, Type: "supergroup", Title: env.chat.Title}
}

// settingsOnceStored reads welcome_once of the chat straight from the database.
func settingsOnceStored(t *testing.T, chatID int64) bool {
	t.Helper()
	row, ok := settingsEditStored(t, chatID)
	return ok && row.WelcomeSettings != nil && row.WelcomeSettings.Once
}

func TestSettingsEditOnceSwitch(t *testing.T) {
	for _, private := range []bool{true, false} {
		name := "group menu"
		if private {
			name = "private menu"
		}
		t.Run(name, func(t *testing.T) {
			env := newSettingsEditEnv(t)
			owner := env.newOwner(env.chat)
			chat := settingsOnceChat(env)
			greetOnceCleanup(t, chat.Id)
			// The member is welcomed by this text; the page itself never reads it.
			if err := greetings.SetWelcomeText(chat.Id, "Welcome {first}", "", nil, db.TEXT); err != nil {
				t.Fatalf("SetWelcomeText: %v", err)
			}
			msgID, press := settingsOncePage(env, owner, private)

			text, keyboard := env.lastEdit(chatForPage(env, owner, private), msgID)
			if want := staffMarker("settings_edit_line_once") + " ❌ " + staffMarker("common_status_off"); !strings.Contains(text, want) {
				t.Errorf("the Welcome page %q lacks the off line %q", text, want)
			}
			once, fields := settingsEditControl(t, keyboard, "settings_btn_edit_switch_once", settingsEditControlOnce)
			if !strings.Contains(once.Text, "❌") || fields["a"] != settingsActToggle || fields["p"] != settingsPageWelcome || fields["v"] != "1" {
				t.Fatalf("the Greet once cell is %q with %v, want the off icon and tg on page w with v=1", once.Text, fields)
			}

			// Pressing it stores welcome_once and redraws the line and the cell.
			answers := env.answerCount()
			press(msgID, "a", "tg", "p", "w", "t", "o", "v", "1")
			if got := env.answerCount() - answers; got != 1 {
				t.Errorf("the press was answered %d times, want once", got)
			}
			if !settingsOnceStored(t, chat.Id) {
				t.Fatal("the press did not store welcome_once true")
			}
			text, keyboard = env.lastEdit(chatForPage(env, owner, private), msgID)
			if want := staffMarker("settings_edit_line_once") + " ✅ " + staffMarker("common_status_on"); !strings.Contains(text, want) {
				t.Errorf("after the press the page %q lacks the on line %q", text, want)
			}
			if settingsEditHasNoticeLine(text, settingsNoticeWarnIcon) || settingsEditHasNoticeLine(text, settingsNoticeOKIcon) {
				t.Errorf("a stored write redrew with a notice: %q", text)
			}
			once, fields = settingsEditControl(t, keyboard, "settings_btn_edit_switch_once", settingsEditControlOnce)
			if !strings.Contains(once.Text, "✅") || fields["v"] != "0" {
				t.Errorf("after the press the cell is %q with %v, want the on icon and v=0", once.Text, fields)
			}

			// A double tap of the same absolute value stores the same row.
			press(msgID, "a", "tg", "p", "w", "t", "o", "v", "1")
			if !settingsOnceStored(t, chat.Id) {
				t.Error("a repeated v=1 press turned Greet once off")
			}

			// The switch is the runtime's: a member who joins, leaves and joins again is welcomed once.
			client := newModuleBotClient()
			bot := newModuleTestBot(client)
			member := gotgbot.User{Id: 5151, FirstName: "Alice"}
			greetOnceJoin(t, bot, chat, member)
			greetOnceLeave(t, bot, chat, member)
			greetOnceJoin(t, bot, chat, member)
			if got := greetOnceWelcomes(client); got != 1 {
				t.Errorf("a member who joined, left and joined again was welcomed %d times, want once", got)
			}

			// /resetwelcome leaves the switch as it is (UI-SPEC assumption A3).
			env.sendIn(env.chat, owner, "/resetwelcome")
			if !settingsOnceStored(t, chat.Id) {
				t.Error("/resetwelcome turned Greet once off")
			}

			// A failed write redraws the freshly loaded page with the old state.
			previous := greetingWrites.WelcomeOnce
			greetingWrites.WelcomeOnce = func(int64, bool) error { return errors.New("write failed") }
			t.Cleanup(func() { greetingWrites.WelcomeOnce = previous })
			press(msgID, "a", "tg", "p", "w", "t", "o", "v", "0")
			text, keyboard = env.lastEdit(chatForPage(env, owner, private), msgID)
			if !strings.Contains(text, settingsNoticeWarnIcon+staffMarker("common_settings_save_failed")) {
				t.Errorf("a failed write drew %q, want the save-failed notice", text)
			}
			once, fields = settingsEditControl(t, keyboard, "settings_btn_edit_switch_once", settingsEditControlOnce)
			if !strings.Contains(once.Text, "✅") || fields["v"] != "0" || !settingsOnceStored(t, chat.Id) {
				t.Errorf("after a failed write the cell is %q with %v, want the old state on", once.Text, fields)
			}
		})
	}
}

// chatForPage is the chat the page message sits in: the group for a group menu, the owner's
// private chat for a private one.
func chatForPage(env *settingsEnv, owner gotgbot.User, private bool) int64 {
	if private {
		return owner.Id
	}
	return env.chat.Id
}

func TestSettingsEditSwitchGrid(t *testing.T) {
	withStaffLocale(t)
	tr := i18n.MustNewTranslator("en")
	welcome := settingsEditDef(t, settingsPageWelcome)
	goodbye := settingsEditDef(t, settingsPageGoodbye)
	buttons := models.ButtonArray{{Name: "B", Url: "https://example.com"}}

	rowsOf := func(def settingsEditPageDef, st settingsEditState, private bool) []string {
		screen := renderSettingsEditor(settingsEditView(tr, private), def, st, settingsEditScreenOpts{BotUsername: "XenobotTestBot"})
		if screen.Omitted != 0 {
			t.Errorf("%s omitted %d buttons", def.Key, screen.Omitted)
		}
		return settingsEditRowNames(screen)
	}

	t.Run("Welcome with nothing set is seven rows", func(t *testing.T) {
		st := settingsEditState{Kind: settingsEditWelcome, TextIsDefault: true, Enabled: true}
		want := []string{
			"set_text", "set_media", "set_buttons", "preview_text | full_preview",
			"switch_welcome | switch_clean", "switch_once", "back | close",
		}
		if got := rowsOf(welcome, st, true); !slices.Equal(got, want) {
			t.Errorf("private rows = %q, want %q", got, want)
		}
	})

	t.Run("Welcome with every part set is eight rows private and nine in a group", func(t *testing.T) {
		st := settingsEditState{
			Kind: settingsEditWelcome, Text: "custom", MediaType: db.PHOTO, FileID: "f", Buttons: buttons,
			Enabled: true, Clean: true, Once: true,
		}
		private := rowsOf(welcome, st, true)
		if len(private) != 8 {
			t.Errorf("private page has %d rows %q, want 8", len(private), private)
		}
		if got, want := private[len(private)-3:len(private)-1], []string{"switch_welcome | switch_clean", "switch_below | switch_once"}; !slices.Equal(got, want) {
			t.Errorf("the switch rows are %q, want %q", got, want)
		}
		if group := rowsOf(welcome, st, false); len(group) != 9 || group[len(group)-2] != "open_private" {
			t.Errorf("group page has %d rows %q, want 9 with Open in private above the navigation row", len(group), group)
		}
	})

	t.Run("Goodbye with a photo and every part set is eight rows private and nine in a group", func(t *testing.T) {
		st := settingsEditState{
			Kind: settingsEditGoodbye, Text: "custom", MediaType: db.PHOTO, FileID: "f", Buttons: buttons,
			Enabled: true, Clean: true, MediaBelow: true,
		}
		private := rowsOf(goodbye, st, true)
		if len(private) != 8 {
			t.Errorf("private page has %d rows %q, want 8", len(private), private)
		}
		if got, want := private[len(private)-3:len(private)-1], []string{"switch_goodbye | switch_clean", "switch_below"}; !slices.Equal(got, want) {
			t.Errorf("the switch rows are %q, want %q", got, want)
		}
		if group := rowsOf(goodbye, st, false); len(group) != 9 {
			t.Errorf("group page has %d rows %q, want 9", len(group), group)
		}
	})

	t.Run("Goodbye draws its two switches as one row", func(t *testing.T) {
		st := settingsEditState{Kind: settingsEditGoodbye, TextIsDefault: true, Enabled: true}
		want := []string{
			"set_text", "set_media", "set_buttons", "preview_text | full_preview",
			"switch_goodbye | switch_clean", "back | close",
		}
		if got := rowsOf(goodbye, st, true); !slices.Equal(got, want) {
			t.Errorf("private rows = %q, want %q", got, want)
		}
	})

	t.Run("an odd last cell sits alone and an undrawn cell closes the grid up", func(t *testing.T) {
		def := welcome
		def.Switches = slices.Clone(welcome.Switches)
		hidden := def.Switches[1]
		hidden.Drawn = func(settingsEditState) bool { return false }
		def.Switches[1] = hidden
		st := settingsEditState{Kind: settingsEditWelcome, TextIsDefault: true, Enabled: true}
		rows := rowsOf(def, st, true)
		if got := rows[4 : len(rows)-1]; !slices.Equal(got, []string{"switch_welcome | switch_once"}) {
			t.Errorf("with Delete last undrawn the switch rows are %q, want one row of the two left", got)
		}
		body := settingsEditBody(settingsEditView(tr, true), def, st)
		for _, line := range body {
			if strings.Contains(line, staffMarker("settings_edit_line_clean_welcome")) || strings.Contains(line, staffMarker("settings_edit_clean_hint_welcome")) {
				t.Errorf("an undrawn switch left %q in the body", line)
			}
		}
		none := def
		none.Switches = nil
		if body := settingsEditBody(settingsEditView(tr, true), none, st); strings.Count(strings.Join(body, "\n")+"\n", "\n\n") != 1 {
			t.Errorf("a page with no switch has no blank line before the status lines, only the one before the hint: %q", body)
		}
	})

	t.Run("the body says each drawn switch in words, in grid order, between the parts and the hints", func(t *testing.T) {
		st := settingsEditState{Kind: settingsEditWelcome, TextIsDefault: true, Enabled: true, Once: true}
		text := renderSettingsEditor(settingsEditView(tr, true), welcome, st, settingsEditScreenOpts{}).Text
		last := -1
		for _, key := range []string{
			"settings_edit_line_buttons", "settings_edit_line_welcome", "settings_edit_line_clean_welcome", "settings_edit_line_once",
			"settings_edit_hint_greeting", "settings_edit_clean_hint_welcome", "settings_edit_hint_once",
		} {
			at := strings.Index(text, staffMarker(key))
			if at <= last {
				t.Errorf("%s is at %d, want after %d in %q", key, at, last, text)
			}
			last = at
		}
		for _, want := range []string{
			staffMarker("settings_edit_line_welcome") + " ✅ " + staffMarker("common_status_on"),
			staffMarker("settings_edit_line_clean_welcome") + " ❌ " + staffMarker("common_status_off"),
			staffMarker("settings_edit_line_once") + " ✅ " + staffMarker("common_status_on"),
		} {
			if !strings.Contains(text, want) {
				t.Errorf("the Welcome body lacks %q in %q", want, text)
			}
		}
		goodbyeText := renderSettingsEditor(settingsEditView(tr, true), goodbye, settingsEditState{Kind: settingsEditGoodbye, Enabled: true}, settingsEditScreenOpts{}).Text
		for _, absent := range []string{"settings_edit_line_once", "settings_edit_hint_once"} {
			if strings.Contains(goodbyeText, staffMarker(absent)) {
				t.Errorf("the Goodbye page carries %s", absent)
			}
		}
	})

	t.Run("every cell label is the icon, one space and the name in every language", func(t *testing.T) {
		withRealLocales(t)
		for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
			real := i18n.MustNewTranslator(code)
			for _, def := range []settingsEditPageDef{welcome, goodbye} {
				for _, on := range []bool{true, false} {
					// A photo is stored, so Media under text is among the cells.
					st := settingsEditState{Kind: def.Kind, Enabled: on, Clean: on, Once: on, MediaBelow: on, MediaType: db.PHOTO, FileID: "f"}
					screen := renderSettingsEditor(settingsEditView(real, true), def, st, settingsEditScreenOpts{})
					icon := settingsStateIcon(on)
					if !slices.ContainsFunc(settingsEditSwitchCells(def, st), func(cell settingsEditSwitch) bool { return cell.Control == settingsEditControlBelow }) {
						t.Errorf("%s %s: Media under text is not among the drawn cells", code, def.Key)
					}
					for _, cell := range settingsEditSwitchCells(def, st) {
						want := settingsText(real, cell.LabelKey, i18n.TranslationParams{"state": icon})
						button, found := settingsButtonByText(screen.Keyboard.InlineKeyboard, want)
						if !found {
							t.Errorf("%s %s: no button labelled %q", code, def.Key, want)
							continue
						}
						name, ok := strings.CutPrefix(button.Text, icon+" ")
						if !ok || strings.TrimSpace(name) == "" || strings.ContainsAny(name, "{}") {
							t.Errorf("%s %s: label %q is not the icon, one space and a name", code, def.Key, button.Text)
						}
						if n := utf8.RuneCountInString(button.Text); n > 20 {
							t.Errorf("%s %s: label %q has %d code points, want at most 20", code, def.Key, button.Text, n)
						}
					}
				}
			}
		}
	})
}

// settingsButtonByText finds the button whose label is exactly text.
func settingsButtonByText(keyboard [][]gotgbot.InlineKeyboardButton, text string) (gotgbot.InlineKeyboardButton, bool) {
	for _, button := range settingsAllButtons(keyboard) {
		if button.Text == text {
			return button, true
		}
	}
	return gotgbot.InlineKeyboardButton{}, false
}

func TestSettingsDriftOnce(t *testing.T) {
	withStaffLocale(t)
	env := newSettingsEditEnv(t)
	owner := env.newOwner(env.chat)
	chat := settingsOnceChat(env)
	greetOnceCleanup(t, chat.Id)
	if err := greetings.SetWelcomeText(chat.Id, "Welcome {first}", "", nil, db.TEXT); err != nil {
		t.Fatalf("SetWelcomeText: %v", err)
	}
	// The switch is written straight through the repository, not through the menu.
	if err := greetings.SetWelcomeOnce(chat.Id, true); err != nil {
		t.Fatalf("SetWelcomeOnce: %v", err)
	}

	msgID := openEditPage(env, owner, settingsPageWelcome)
	text, keyboard := env.lastEdit(env.chat.Id, msgID)
	if want := staffMarker("settings_edit_line_once") + " ✅ " + staffMarker("common_status_on"); !strings.Contains(text, want) {
		t.Errorf("the page %q lacks %q for a stored welcome_once", text, want)
	}
	once, fields := settingsEditControl(t, keyboard, "settings_btn_edit_switch_once", settingsEditControlOnce)
	if !strings.Contains(once.Text, "✅") || fields["v"] != "0" {
		t.Errorf("the cell is %q with %v, want the on icon and v=0", once.Text, fields)
	}

	// The join reads the same switch.
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	member := gotgbot.User{Id: 6262, FirstName: "Bea"}
	greetOnceJoin(t, bot, chat, member)
	greetOnceLeave(t, bot, chat, member)
	greetOnceJoin(t, bot, chat, member)
	if got := greetOnceWelcomes(client); got != 1 {
		t.Errorf("the join welcomed %d times, want once", got)
	}
	if greetedRows(t, chat.Id) == 0 {
		t.Fatal("the join left no greeted_members row to test against")
	}

	// Rows of the record change nothing on the page, which never reads them.
	for _, id := range []int64{7001, 7002, 7003} {
		if err := db.DB.Create(&models.GreetedMember{ChatID: chat.Id, UserID: id}).Error; err != nil {
			t.Fatalf("seed greeted_members: %v", err)
		}
	}
	reopened := openEditPage(env, owner, settingsPageWelcome)
	again, _ := env.lastEdit(env.chat.Id, reopened)
	if again != text {
		t.Errorf("the page changed with the record's rows:\n%q\nwant\n%q", again, text)
	}
}

// settingsOnceDoor is the press door of TestSettingsGateAllDoors with the Greet once press in
// place of the Back press: the same opener, the same world change, one answer.
func settingsOnceDoor(t *testing.T, c settingsGateCase) string {
	t.Helper()
	var msgID int64
	if !c.ownerPerson {
		msgID = c.env.openMenu(c.env.admin)
	}
	c.apply()
	person := c.person()
	if c.ownerPerson {
		msgID = c.env.openMenu(person)
	}
	answers := c.env.answerCount()

	c.env.press(person, msgID, c.env.groupFields(person, "a", settingsActToggle, "p", settingsPageWelcome, "t", settingsEditControlOnce, "v", "1"))

	if got := c.env.answerCount() - answers; got != 1 {
		t.Fatalf("the Greet once press was answered %d times, want once", got)
	}
	if answer, alert := c.env.lastAnswer(); alert {
		return settingsGateClassify([]string{answer})
	}
	if settingsOnceStored(t, c.env.chat.Id) {
		return "in"
	}
	return "none"
}

func TestSettingsAuthorityOnce(t *testing.T) {
	const menuMsgID = 7272
	nextAdmin := int64(8_000_000)
	newAdmin := func(env *settingsEnv, chat gotgbot.Chat, canChangeInfo bool) gotgbot.User {
		nextAdmin++
		admin := gotgbot.User{Id: uniqueLinkOwnerID() + nextAdmin, FirstName: "Plain"}
		listEditAdmin(env, chat, admin, canChangeInfo)
		return admin
	}

	t.Run("an administrator the owner let in needs can_change_info to press it", func(t *testing.T) {
		for _, canChangeInfo := range []bool{false, true} {
			env := newSettingsEditEnv(t)
			chat := env.addChat()
			editCleanup(t, chat.Id)
			admin := newAdmin(env, chat, canChangeInfo)
			settingsEditPressAs(env, chat, admin, menuMsgID, "w", "o", "1")
			answer, alert := env.lastAnswer()
			if refused := alert && strings.Contains(answer, staffMarker("settings_no_change_info")); refused == canChangeInfo {
				t.Errorf("can_change_info %v: answer = %q (alert %v)", canChangeInfo, answer, alert)
			}
			if settingsOnceStored(t, chat.Id) != canChangeInfo {
				t.Errorf("can_change_info %v: welcome_once stored = %v", canChangeInfo, !canChangeInfo)
			}
		}
	})

	t.Run("a plain member is refused and nothing is written", func(t *testing.T) {
		env := newSettingsEditEnv(t)
		member := gotgbot.User{Id: uniqueLinkOwnerID() + 9_000_000, FirstName: "Member"}
		env.fake.setMember(env.chat.Id, member.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		settingsEditPressAs(env, env.chat, member, menuMsgID, "w", "o", "1")
		answer, alert := env.lastAnswer()
		if !alert || !strings.Contains(answer, staffMarker("settings_not_admin")) {
			t.Errorf("answer = %q (alert %v), want the alert settings_not_admin", answer, alert)
		}
		if _, ok := settingsEditStored(t, env.chat.Id); ok {
			t.Error("a plain member's press wrote a row")
		}
	})

	t.Run("over the four owner worlds it decides as the press door does", func(t *testing.T) {
		worlds := []struct {
			name, want string
			owner      bool
			setup      func(env *settingsEnv)
		}{
			{"owner exists, switch off: the administrator", "owner_only", false, func(env *settingsEnv) {
				env.newOwner(env.chat)
				env.setAdminsAllowed(env.chat.Id, false)
			}},
			{"owner exists, switch off: the owner", "in", true, func(env *settingsEnv) {
				env.setAdminsAllowed(env.chat.Id, false)
			}},
			{"switch on", "in", false, func(env *settingsEnv) {
				env.newOwner(env.chat)
				env.setAdminsAllowed(env.chat.Id, true)
			}},
			{"no owner", "in", false, func(env *settingsEnv) {
				env.fake.clearCreator(env.chat.Id)
				env.listAdmin(env.chat.Id, env.admin.Id)
				env.setAdminsAllowed(env.chat.Id, false)
			}},
			{"owner state unknown", "check_failed", false, func(env *settingsEnv) {
				env.newOwner(env.chat)
				env.setAdminsAllowed(env.chat.Id, false)
				env.fake.setFailure("getChatAdministrators", env.chat.Id, staffFakeError(500, "Internal Server Error"))
			}},
		}
		for _, world := range worlds {
			t.Run(world.name, func(t *testing.T) {
				decide := func(door func(*testing.T, settingsGateCase) string) string {
					resetSettingsOwnerMemo(t)
					env := newSettingsEditEnv(t)
					var owner gotgbot.User
					return door(t, settingsGateCase{
						env:         env,
						ownerPerson: world.owner,
						apply: func() {
							if world.owner {
								owner = env.newOwner(env.chat)
							}
							world.setup(env)
						},
						person: func() gotgbot.User {
							if world.owner {
								return owner
							}
							return env.admin
						},
					})
				}
				once, press := decide(settingsOnceDoor), decide(settingsGateDoorPress)
				if once != world.want || press != world.want {
					t.Errorf("Greet once decided %q and the press door %q, want both %q", once, press, world.want)
				}
			})
		}
	})
}

// settingsBelowStored reads welcome_media_below (goodbye false) or goodbye_media_below of the chat
// straight from the database.
func settingsBelowStored(t *testing.T, chatID int64, welcome bool) bool {
	t.Helper()
	row, ok := settingsEditStored(t, chatID)
	if !ok {
		return false
	}
	if welcome {
		return row.WelcomeSettings != nil && row.WelcomeSettings.MediaBelow
	}
	return row.GoodbyeSettings != nil && row.GoodbyeSettings.MediaBelow
}

// settingsBelowSeed stores the chat's welcome or goodbye with a text and one media of the given kind.
func settingsBelowSeed(t *testing.T, chatID int64, welcome bool, fileID string, mediaType int) {
	t.Helper()
	if welcome {
		if err := greetings.SetWelcomeText(chatID, "Hi {first}", fileID, nil, mediaType); err != nil {
			t.Fatalf("SetWelcomeText: %v", err)
		}
		return
	}
	if err := greetings.SetGoodbyeText(chatID, "Bye {first}", fileID, nil, mediaType); err != nil {
		t.Fatalf("SetGoodbyeText: %v", err)
	}
	if err := greetings.SetGoodbyeToggle(chatID, true); err != nil {
		t.Fatalf("SetGoodbyeToggle: %v", err)
	}
}

func TestSettingsEditMediaBelowSwitch(t *testing.T) {
	cases := []struct {
		name      string
		page      string
		welcome   bool
		mediaType int
		method    string
	}{
		{"Welcome photo", settingsPageWelcome, true, db.PHOTO, "sendPhoto"},
		{"Goodbye video", settingsPageGoodbye, false, db.VIDEO, "sendVideo"},
	}
	for _, tc := range cases {
		for _, private := range []bool{true, false} {
			name := tc.name + " in the group menu"
			if private {
				name = tc.name + " in the private menu"
			}
			t.Run(name, func(t *testing.T) {
				env := newSettingsEditEnv(t)
				owner := env.newOwner(env.chat)
				chat := settingsOnceChat(env)
				settingsBelowSeed(t, chat.Id, tc.welcome, "stored-media", tc.mediaType)
				msgID, press := settingsEditPageFor(env, owner, tc.page, private)

				text, keyboard := env.lastEdit(chatForPage(env, owner, private), msgID)
				if want := staffMarker("settings_edit_line_below") + " ❌ " + staffMarker("common_status_off"); !strings.Contains(text, want) {
					t.Errorf("the page %q lacks the off line %q", text, want)
				}
				below, fields := settingsEditControl(t, keyboard, "settings_btn_edit_switch_below", settingsEditControlBelow)
				if !strings.Contains(below.Text, "❌") || fields["a"] != settingsActToggle || fields["p"] != tc.page || fields["v"] != "1" {
					t.Fatalf("the Media under text cell is %q with %v, want the off icon and tg on page %s with v=1", below.Text, fields, tc.page)
				}

				answers := env.answerCount()
				press(msgID, "a", "tg", "p", tc.page, "t", "u", "v", "1")
				if got := env.answerCount() - answers; got != 1 {
					t.Errorf("the press was answered %d times, want once", got)
				}
				if !settingsBelowStored(t, chat.Id, tc.welcome) {
					t.Fatal("the press did not store the switch")
				}
				text, keyboard = env.lastEdit(chatForPage(env, owner, private), msgID)
				if want := staffMarker("settings_edit_line_below") + " ✅ " + staffMarker("common_status_on"); !strings.Contains(text, want) {
					t.Errorf("after the press the page %q lacks the on line %q", text, want)
				}
				if settingsEditHasNoticeLine(text, settingsNoticeWarnIcon) || settingsEditHasNoticeLine(text, settingsNoticeOKIcon) {
					t.Errorf("a stored write redrew with a notice: %q", text)
				}
				below, fields = settingsEditControl(t, keyboard, "settings_btn_edit_switch_below", settingsEditControlBelow)
				if !strings.Contains(below.Text, "✅") || fields["v"] != "0" {
					t.Errorf("after the press the cell is %q with %v, want the on icon and v=0", below.Text, fields)
				}

				// The switch is the runtime's: the next join or leave sends the media with the caption above it.
				client := mediaBelowClient()
				bot := newModuleTestBot(client)
				if tc.welcome {
					greetOnceJoin(t, bot, chat, gotgbot.User{Id: 4242, FirstName: "Newbie"})
				} else {
					greetOnceLeave(t, bot, chat, gotgbot.User{Id: 4242, FirstName: "Newbie"})
				}
				if call := mediaBelowOnlyCall(t, client, tc.method); call.Params["show_caption_above_media"] != true {
					t.Errorf("%s show_caption_above_media = %v, want true", tc.method, call.Params["show_caption_above_media"])
				}

				// Pressing v=0 writes false.
				press(msgID, "a", "tg", "p", tc.page, "t", "u", "v", "0")
				if settingsBelowStored(t, chat.Id, tc.welcome) {
					t.Error("a v=0 press left the switch on")
				}
			})
		}
	}
}

func TestSettingsEditMediaBelowEligibility(t *testing.T) {
	withStaffLocale(t)
	tr := i18n.MustNewTranslator("en")
	welcome := settingsEditDef(t, settingsPageWelcome)
	goodbye := settingsEditDef(t, settingsPageGoodbye)

	render := func(def settingsEditPageDef, mediaType int, fileID string) settingsScreen {
		st := settingsEditState{Kind: def.Kind, TextIsDefault: true, Enabled: true, MediaType: mediaType, FileID: fileID}
		return renderSettingsEditor(settingsEditView(tr, true), def, st, settingsEditScreenOpts{})
	}
	hasBelow := func(screen settingsScreen) (line, cell bool) {
		_, cell = settingsButtonByMarker(screen.Keyboard.InlineKeyboard, "settings_btn_edit_switch_below")
		return strings.Contains(screen.Text, staffMarker("settings_edit_line_below")), cell
	}

	kinds := []struct {
		name      string
		mediaType int
		fileID    string
		eligible  bool
	}{
		{"photo", db.PHOTO, "f", true},
		{"video", db.VIDEO, "f", true},
		{"animation", db.ANIMATION, "f", true},
		{"document", db.DOCUMENT, "f", false},
		{"audio", db.AUDIO, "f", false},
		{"voice", db.VOICE, "f", false},
		{"sticker", db.STICKER, "f", false},
		{"video note", db.VIDEO_NOTE, "f", false},
		{"no media", db.TEXT, "", false},
		{"a photo type with no file", db.PHOTO, "", false},
	}
	for _, def := range []settingsEditPageDef{welcome, goodbye} {
		for _, tc := range kinds {
			t.Run(def.Key+" "+tc.name, func(t *testing.T) {
				screen := render(def, tc.mediaType, tc.fileID)
				line, cell := hasBelow(screen)
				if line != tc.eligible || cell != tc.eligible {
					t.Errorf("line drawn %v and cell drawn %v, want both %v", line, cell, tc.eligible)
				}
				if tc.eligible {
					return
				}
				// Without the cell the grid closes up.
				want := []string{"switch_welcome | switch_clean", "switch_once"}
				if def.Key == settingsPageGoodbye {
					want = []string{"switch_goodbye | switch_clean"}
				}
				rows := settingsEditRowNames(screen)
				if got := rows[len(rows)-1-len(want) : len(rows)-1]; !slices.Equal(got, want) {
					t.Errorf("the switch rows are %q, want %q", got, want)
				}
			})
		}
	}

	t.Run("the file hint shows for a document and for no other kind, after the other hints", func(t *testing.T) {
		for _, def := range []settingsEditPageDef{welcome, goodbye} {
			for _, tc := range kinds {
				text := render(def, tc.mediaType, tc.fileID).Text
				has := strings.Contains(text, staffMarker("settings_edit_hint_below_file"))
				if has != (tc.mediaType == db.DOCUMENT && tc.fileID != "") {
					t.Errorf("%s %s: file hint drawn %v in %q", def.Key, tc.name, has, text)
				}
			}
			text := render(def, db.DOCUMENT, "f").Text
			if strings.Contains(text, staffMarker("settings_edit_line_below")) {
				t.Errorf("%s: a document page draws the Media under text line: %q", def.Key, text)
			}
			last := -1
			for _, key := range []string{"settings_edit_hint_greeting", "settings_edit_clean_hint_" + map[string]string{"w": "welcome", "g": "goodbye"}[def.Key], "settings_edit_hint_below_file"} {
				at := strings.Index(text, staffMarker(key))
				if at <= last {
					t.Errorf("%s: %s is at %d, want after %d in %q", def.Key, key, at, last, text)
				}
				last = at
			}
		}
	})

	t.Run("a document reads File or GIF and an animation reads GIF", func(t *testing.T) {
		if text := render(welcome, db.DOCUMENT, "f").Text; !strings.Contains(text, staffMarker("settings_edit_media_file")) {
			t.Errorf("a document page %q does not read File or GIF", text)
		}
		if text := render(welcome, db.ANIMATION, "f").Text; !strings.Contains(text, staffMarker("settings_edit_media_animation")) {
			t.Errorf("an animation page %q does not read GIF", text)
		}
	})
}

func TestSettingsEditMediaBelowStalePress(t *testing.T) {
	for _, private := range []bool{true, false} {
		name := "group menu"
		if private {
			name = "private menu"
		}
		t.Run(name, func(t *testing.T) {
			env := newSettingsEditEnv(t)
			owner := env.newOwner(env.chat)
			chat := settingsOnceChat(env)
			settingsBelowSeed(t, chat.Id, true, "stored-photo", db.PHOTO)
			msgID, press := settingsEditPageFor(env, owner, settingsPageWelcome, private)
			_, drawn := env.lastEdit(chatForPage(env, owner, private), msgID)
			if _, ok := settingsButtonByMarker(drawn, "settings_btn_edit_switch_below"); !ok {
				t.Fatal("the page drawn for a photo has no Media under text cell")
			}

			// The media is replaced by a sticker after the page was drawn; the old button is pressed.
			if res := applyGreetingMedia(t.Context(), chat.Id, true, "stored-sticker", db.STICKER); res.Outcome != greetingApplied {
				t.Fatalf("applyGreetingMedia outcome = %v, err = %v", res.Outcome, res.Err)
			}
			answers := env.answerCount()
			press(msgID, "a", "tg", "p", settingsPageWelcome, "t", "u", "v", "1")
			if got := env.answerCount() - answers; got != 1 {
				t.Errorf("the stale press was answered %d times, want once", got)
			}
			if settingsBelowStored(t, chat.Id, true) {
				t.Error("a stale press wrote welcome_media_below")
			}
			text, keyboard := env.lastEdit(chatForPage(env, owner, private), msgID)
			if !strings.Contains(text, settingsNoticeWarnIcon+staffMarker("settings_edit_below_unavailable")) {
				t.Errorf("the stale press drew %q, want the warning settings_edit_below_unavailable", text)
			}
			if _, ok := settingsButtonByMarker(keyboard, "settings_btn_edit_switch_below"); ok {
				t.Error("the page redrawn for a sticker still has the Media under text cell")
			}
			if strings.Contains(text, staffMarker("settings_edit_line_below")) {
				t.Error("the page redrawn for a sticker still has the Media under text line")
			}
		})
	}
}

func TestSettingsEditMediaBelowStoredOnIgnored(t *testing.T) {
	env := newSettingsEditEnv(t)
	owner := env.newOwner(env.chat)
	chat := settingsOnceChat(env)
	settingsBelowSeed(t, chat.Id, true, "stored-photo", db.PHOTO)
	msgID, press := settingsEditPageFor(env, owner, settingsPageWelcome, true)
	press(msgID, "a", "tg", "p", settingsPageWelcome, "t", "u", "v", "1")
	if !settingsBelowStored(t, chat.Id, true) {
		t.Fatal("the press did not turn Media under text on")
	}
	page := func() (string, [][]gotgbot.InlineKeyboardButton) {
		press(msgID, "a", "op", "p", settingsPageWelcome)
		return env.lastEdit(owner.Id, msgID)
	}
	join := func(method string) moduleBotCall {
		client := mediaBelowClient()
		greetOnceJoin(t, newModuleTestBot(client), chat, gotgbot.User{Id: 4242, FirstName: "Newbie"})
		return mediaBelowOnlyCall(t, client, method)
	}

	// A sticker cannot carry a caption above it: the stored on is kept, neither drawn nor sent.
	if res := applyGreetingMedia(t.Context(), chat.Id, true, "stored-sticker", db.STICKER); res.Outcome != greetingApplied {
		t.Fatalf("applyGreetingMedia(sticker) outcome = %v", res.Outcome)
	}
	text, keyboard := page()
	if _, ok := settingsButtonByMarker(keyboard, "settings_btn_edit_switch_below"); ok || strings.Contains(text, staffMarker("settings_edit_line_below")) {
		t.Errorf("a sticker page still draws Media under text: %q", text)
	}
	if !settingsBelowStored(t, chat.Id, true) {
		t.Error("replacing the media with a sticker turned the stored switch off")
	}
	if call := join("sendSticker"); call.Params["show_caption_above_media"] != nil {
		t.Errorf("sendSticker carries show_caption_above_media = %v", call.Params["show_caption_above_media"])
	}

	// A video can: the line is on again and the join honours the stored on.
	if res := applyGreetingMedia(t.Context(), chat.Id, true, "stored-video", db.VIDEO); res.Outcome != greetingApplied {
		t.Fatalf("applyGreetingMedia(video) outcome = %v", res.Outcome)
	}
	text, _ = page()
	if want := staffMarker("settings_edit_line_below") + " ✅ " + staffMarker("common_status_on"); !strings.Contains(text, want) {
		t.Errorf("the video page %q lacks the on line %q", text, want)
	}
	if call := join("sendVideo"); call.Params["show_caption_above_media"] != true {
		t.Errorf("sendVideo show_caption_above_media = %v, want true", call.Params["show_caption_above_media"])
	}

	// Remove media, Remove text and /resetwelcome leave the switch as it is (UI-SPEC assumption A3).
	press(msgID, "a", "wr", "t", "m")
	if !settingsBelowStored(t, chat.Id, true) {
		t.Error("Remove media turned the switch off")
	}
	press(msgID, "a", "wr", "t", "x")
	if !settingsBelowStored(t, chat.Id, true) {
		t.Error("Remove text turned the switch off")
	}
	env.sendIn(env.chat, owner, "/resetwelcome")
	if !settingsBelowStored(t, chat.Id, true) {
		t.Error("/resetwelcome turned the switch off")
	}
}

func TestSettingsParityMediaBelow(t *testing.T) {
	const menuMsgID = 6363
	cases := []struct {
		name, page string
		welcome    bool
		mediaType  int
	}{
		{"Welcome photo", settingsPageWelcome, true, db.PHOTO},
		{"Goodbye video", settingsPageGoodbye, false, db.VIDEO},
	}
	env := newSettingsEditEnv(t)
	for _, tc := range cases {
		for _, value := range []string{"1", "0"} {
			t.Run(tc.name+" v="+value, func(t *testing.T) {
				menuChat, applyChat := env.addChat(), env.addChat()
				editCleanup(t, menuChat.Id, applyChat.Id)
				menuOwner := env.newOwner(menuChat)
				on := value == "1"
				for _, id := range []int64{menuChat.Id, applyChat.Id} {
					settingsBelowSeed(t, id, tc.welcome, "stored-media", tc.mediaType)
					// With the switch on already, a v=0 press has something to turn off.
					if !on {
						apply := applyGoodbyeMediaBelow
						if tc.welcome {
							apply = applyWelcomeMediaBelow
						}
						if res := apply(t.Context(), id, true); res.Outcome != greetingApplied {
							t.Fatalf("seeding the switch on: outcome %v", res.Outcome)
						}
					}
					// Warm the cached read, so a missing invalidation shows as a stale value.
					greetings.GetGreetingSettings(id)
				}
				before := loadGreetingRow(t, menuChat.Id)

				settingsEditPressAs(env, menuChat, menuOwner, menuMsgID, tc.page, settingsEditControlBelow, value)
				apply := applyGoodbyeMediaBelow
				if tc.welcome {
					apply = applyWelcomeMediaBelow
				}
				if res := apply(t.Context(), applyChat.Id, on); res.Outcome != greetingApplied {
					t.Fatalf("the apply function's outcome = %v, err = %v", res.Outcome, res.Err)
				}

				after := loadGreetingRow(t, menuChat.Id)
				requireSameGreetingRow(t, loadGreetingRow(t, applyChat.Id), after)
				if got := settingsBelowStored(t, menuChat.Id, tc.welcome); got != on {
					t.Errorf("the press stored %v, want %v", got, on)
				}
				// The press writes no other column: the row is what it was but for the one switch.
				flip := func(row *models.GreetingSettings) {
					if tc.welcome {
						row.WelcomeSettings.MediaBelow = on
					} else {
						row.GoodbyeSettings.MediaBelow = on
					}
				}
				flip(before)
				requireSameGreetingRow(t, before, after)
				// The cached read follows the write (the key was deleted).
				cached := greetings.GetGreetingSettings(menuChat.Id)
				cachedOn := cached.GoodbyeSettings.MediaBelow
				if tc.welcome {
					cachedOn = cached.WelcomeSettings.MediaBelow
				}
				if cachedOn != on {
					t.Errorf("the cached read is %v after the press, want %v", cachedOn, on)
				}
			})
		}
	}

	t.Run("a caption exactly at the limit is written with no length refusal", func(t *testing.T) {
		chat := env.addChat()
		editCleanup(t, chat.Id)
		owner := env.newOwner(chat)
		if err := greetings.SetWelcomeText(chat.Id, strings.Repeat("a", settingsEditCaptionMax), "stored-media", nil, db.PHOTO); err != nil {
			t.Fatalf("SetWelcomeText: %v", err)
		}
		settingsEditPressAs(env, chat, owner, menuMsgID, settingsPageWelcome, settingsEditControlBelow, "1")
		if answer, alert := env.lastAnswer(); alert {
			t.Errorf("the press at the caption limit was refused with %q", answer)
		}
		if !settingsBelowStored(t, chat.Id, true) {
			t.Error("the press at the caption limit wrote nothing")
		}
	})
}

func TestSettingsDriftMediaBelow(t *testing.T) {
	withRealLocales(t)
	env := newSettingsEditEnv(t)
	owner := env.newOwner(env.chat)
	chat := settingsOnceChat(env)
	settingsBelowSeed(t, chat.Id, true, "w-photo", db.PHOTO)
	settingsBelowSeed(t, chat.Id, false, "g-video", db.VIDEO)
	// Both switches are written straight through the repository, not through the menu.
	if err := greetings.SetWelcomeMediaBelow(chat.Id, true); err != nil {
		t.Fatalf("SetWelcomeMediaBelow: %v", err)
	}
	if err := greetings.SetGoodbyeMediaBelow(chat.Id, true); err != nil {
		t.Fatalf("SetGoodbyeMediaBelow: %v", err)
	}

	for _, page := range []string{settingsPageWelcome, settingsPageGoodbye} {
		msgID := openEditPage(env, owner, page)
		text, keyboard := env.lastEdit(env.chat.Id, msgID)
		if want := staffMarker("settings_edit_line_below") + " ✅ " + staffMarker("common_status_on"); !strings.Contains(text, want) {
			t.Errorf("page %s %q lacks %q for a stored switch", page, text, want)
		}
		below, fields := settingsEditControl(t, keyboard, "settings_btn_edit_switch_below", settingsEditControlBelow)
		if !strings.Contains(below.Text, "✅") || fields["v"] != "0" {
			t.Errorf("page %s: the cell is %q with %v, want the on icon and v=0", page, below.Text, fields)
		}
	}

	// The join and the leave read the same switches.
	client := mediaBelowClient()
	bot := newModuleTestBot(client)
	greetOnceJoin(t, bot, chat, gotgbot.User{Id: 4242, FirstName: "Newbie"})
	greetOnceLeave(t, bot, chat, gotgbot.User{Id: 4242, FirstName: "Newbie"})
	for _, method := range []string{"sendPhoto", "sendVideo"} {
		if call := mediaBelowOnlyCall(t, client, method); call.Params["show_caption_above_media"] != true {
			t.Errorf("%s show_caption_above_media = %v, want true", method, call.Params["show_caption_above_media"])
		}
	}
}

func TestSettingsAuthorityMediaBelow(t *testing.T) {
	const menuMsgID = 7373
	nextAdmin := int64(8_500_000)
	for _, page := range []string{settingsPageWelcome, settingsPageGoodbye} {
		welcome := page == settingsPageWelcome
		for _, canChangeInfo := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s can_change_info=%v", page, canChangeInfo), func(t *testing.T) {
				env := newSettingsEditEnv(t)
				chat := env.addChat()
				editCleanup(t, chat.Id)
				nextAdmin++
				admin := gotgbot.User{Id: uniqueLinkOwnerID() + nextAdmin, FirstName: "Plain"}
				listEditAdmin(env, chat, admin, canChangeInfo)
				mediaType := db.PHOTO
				if !welcome {
					mediaType = db.VIDEO
				}
				settingsBelowSeed(t, chat.Id, welcome, "stored-media", mediaType)

				settingsEditPressAs(env, chat, admin, menuMsgID, page, settingsEditControlBelow, "1")

				answer, alert := env.lastAnswer()
				stored := settingsBelowStored(t, chat.Id, welcome)
				if canChangeInfo {
					if alert || !stored {
						t.Errorf("an administrator with can_change_info: alert %q (%v), stored %v, want the write", answer, alert, stored)
					}
					return
				}
				if !alert || !strings.Contains(answer, staffMarker("settings_no_change_info")) {
					t.Errorf("answer = %q (alert %v), want the alert settings_no_change_info", answer, alert)
				}
				if stored {
					t.Error("an administrator without can_change_info wrote the switch")
				}
			})
		}
	}
}
