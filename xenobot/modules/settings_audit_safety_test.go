//go:build testtools

package modules

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	db_filters "github.com/uasneppy/Xenobot-72/xenobot/db/filters"
	"github.com/uasneppy/Xenobot-72/xenobot/db/greetings"
	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberreq"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modtuning"
	db_notes "github.com/uasneppy/Xenobot-72/xenobot/db/notes"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/rules"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
)

// Every settings page either has an audit function or is listed as one that never posts.
func TestSettingsAuditCoversEveryPage(t *testing.T) {
	for key := range settingsPages {
		_, never := settingsAuditNever[key]
		if _, has := settingsAudits[key]; has == never {
			t.Errorf("page %q: audited = %v, never = %v; want exactly one", key, has, never)
		}
	}
	for _, list := range []map[string]bool{settingsAuditKeys(settingsAudits), settingsAuditKeys(settingsAuditNever)} {
		for key := range list {
			if _, ok := settingsPages[key]; !ok {
				t.Errorf("%q is no settings page", key)
			}
		}
	}
}

func settingsAuditKeys[V any](m map[string]V) map[string]bool {
	keys := make(map[string]bool, len(m))
	for key := range m {
		keys[key] = true
	}
	return keys
}

func TestSettingsAuditRefusedAndFailedPressesPostNothing(t *testing.T) {
	e := newAuditEnv(t)
	zone := []string{"a", "st", "p", "z", "t", "z", "v", "tb"}
	stranger := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Passerby"}
	pressBy := func(user gotgbot.User) func() {
		return func() { e.pressPrivate(user, e.msgID, e.privateFields(e.chat.Id, zone...)) }
	}

	e.noPost(t, pressBy(stranger))
	e.setAdminsAllowed(e.chat.Id, false)
	e.noPost(t, pressBy(e.admin))
	// Let in by the owner, but without can_change_info.
	e.setAdminsAllowed(e.chat.Id, true)
	e.noPost(t, pressBy(e.admin))

	failed := errors.New("save failed")
	for _, c := range []struct {
		name  string
		press []string
		fail  func(t *testing.T)
	}{
		{"timezone", zone, func(t *testing.T) {
			mreqSwap(t, &timezoneWrites.Set, func(context.Context, int64, string, int64) error { return failed })
		}},
		{"presence", []string{"a", "tg", "p", "pr", "t", "c", "v", "1"}, func(t *testing.T) {
			mreqSwap(t, &presenceWrites.ConsensusEnabled, func(context.Context, int64, bool, int64) error { return failed })
		}},
		{"requirement", []string{"a", "st", "p", "m", "t", "ln", "v", "1"}, func(t *testing.T) {
			mreqSwap(t, &memberReqWrites.Action, func(context.Context, int64, memberreq.Rule, int) error { return failed })
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e.t = t
			t.Run("fails", func(t *testing.T) {
				e.t = t
				c.fail(t)
				e.noPost(t, func() { e.press(c.press...) })
			})
			e.t = t
			// The same press posts once the write works, so the silence above meant something.
			e.onePost(t, func() { e.press(c.press...) })
		})
	}
}

func TestSettingsAuditAnonymousPresserIsNotNamed(t *testing.T) {
	e := newAuditEnv(t)
	e.fake.setMemberRaw(e.chat.Id, e.owner.Id, `{"status":"creator","is_anonymous":true,"user":{"id":`+
		strconv.FormatInt(e.owner.Id, 10)+`,"is_bot":false,"first_name":"Owner"}}`)

	post := e.onePost(t, func() { e.press("a", "st", "p", "c", "t", "f", "v", "ban") })

	wantIn(t, post, "an admin", auditLine("If not solved", "Kick", "Ban"))
	for _, leak := range []string{"Owner", strconv.FormatInt(e.owner.Id, 10)} {
		if strings.Contains(post, leak) {
			t.Errorf("post names the anonymous admin (%q):\n%s", leak, post)
		}
	}
}

func TestSettingsAuditTypedZone(t *testing.T) {
	e := newAuditEnv(t)

	post := e.typed(t, []string{"a", "zo"}, "+3")

	wantIn(t, post, "🕒 Timezone\n", auditLine("Zone", "Europe/Kyiv", "UTC+03:00"))
}

// auditSeeded is an environment with something stored on the pages that hold texts, lists and other
// chats. Every content a post must not show carries "zqx"; secrets are the IDs it must not show.
func auditSeeded(t *testing.T) (e *auditEnv, secrets []string) {
	t.Helper()
	e = newListAuditEnv(t)
	readyKnowledge(t, e.chat.Id)
	ctx, chat, by := context.Background(), e.chat.Id, e.owner.Id
	staffChat, archive := uniqueModuleChatID(), uniqueModuleChatID()
	const thread = 987654321
	staffCleanup(t, staffChat, chat)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chat).Delete(&models.ChatPresence{})
	})

	settingsListSeedBlacklist(t, chat, "casino")
	settingsListSeedFilters(t, chat, "hello")
	settingsListSeedNotes(t, chat, "faq")
	link := []models.Button{{Name: "zqxbutton", Url: "https://example.com/zqxlink"}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := staff.CreateStaffGroup(staffChat, by, "zqxstaffroom")
	must(err)
	must(staff.CreateLink(&models.StaffGroupLink{GroupChatID: chat, StaffChatID: staffChat, OwnerUserID: by, GroupTitle: e.chat.Title}))
	_, err = db_filters.AddFilterContext(ctx, chat, "bye", "zqxfilterreply", "", nil, db.TEXT)
	must(err)
	_, err = db_notes.AddNoteContext(ctx, chat, "about", "zqxnotecontent", "", nil, db.TEXT, false, false, false, true, false, false)
	must(err)
	must(greetings.SetWelcomeText(chat, "zqxwelcome", "zqxfileid", link, db.PHOTO))
	must(greetings.SetGoodbyeText(chat, "zqxgoodbye", "", link, db.TEXT))
	must(rules.SetChatRules(chat, "zqxrules"))
	must(eventmsg.SetText(ctx, chat, "ban", eventmsg.DestGroup, "zqxevent", by))
	must(modtuning.SetAppealURL(ctx, chat, "https://t.me/+zqxappeal", by))
	_, err = modtuning.AddShortcut(ctx, chat, "ads", "zqxreason", by)
	must(err)
	_, err = lorebook.Add(ctx, chat, lorebook.Entry{Title: "Castle", Keys: []string{"zqxkey"}, Content: "zqxlore", ChancePct: 100, Enabled: true}, by)
	must(err)
	_, _, _, err = knowledgebase.Add(ctx, chat, "zqxdoctitle", []byte("zqxdocbody"), by)
	must(err)
	must(presence.SetCharacterCard(ctx, chat, "zqxcard", by))
	must(presence.SetReactTopics(ctx, chat, "zqxtopic", by))
	must(presence.SetChimeTopics(ctx, chat, "zqxchime", by))
	must(presence.SetBotNames(ctx, chat, "zqxnickname", by))
	must(presence.SetAvoidPhrases(ctx, chat, []presence.AvoidPhrase{{Action: "cut", Phrase: "zqxavoided"}}, by))
	must(presence.SetArchiveTarget(ctx, chat, archive, 0, by))
	must(presence.SetRitualThreadID(ctx, chat, thread, by))

	for _, id := range []int64{e.channel, staffChat, archive, thread} {
		s := strconv.FormatInt(id, 10)
		secrets = append(secrets, strings.TrimPrefix(s, "-100"))
	}
	return e, append(secrets, "zqx", "example.com", "t.me/+")
}

// Every line every page can put in a post, in every language: named, filled, and with nothing that
// must stay out of a log channel.
func TestSettingsAuditEveryLine(t *testing.T) {
	e, secrets := auditSeeded(t)
	ctx := context.Background()
	for _, code := range []string{"en", "es", "fr", "hi", "id", "pt", "ru", "uk"} {
		if err := lang.ChangeGroupLanguage(e.chat.Id, code); err != nil {
			t.Fatal(err)
		}
		v := logViewOf(ctx, e.chat.Id)
		for page, read := range settingsAudits {
			lines, err := read(ctx, v, &e.chat)
			if err != nil {
				t.Errorf("%s %s: %v", code, page, err)
				continue
			}
			if section := settingsAuditSection(v, page); section.Value == "" && section.Key == "" {
				t.Errorf("%s %s: no section", code, page)
			}
			seen := map[string]bool{}
			for _, line := range lines {
				shown := line.Name + " | " + line.Value
				if line.Key == "" || seen[line.Key] {
					t.Errorf("%s %s: empty or repeated key %q (%s)", code, page, line.Key, shown)
				}
				seen[line.Key] = true
				if line.Name == "" || (!line.Entry && line.Value == "") {
					t.Errorf("%s %s %s: empty name or value: %q", code, page, line.Key, shown)
				}
				if strings.ContainsAny(shown, "<>{}\x00") || strings.Contains(shown, "%!") ||
					strings.Contains(shown, "settings_") || strings.Contains(shown, "log_w_") {
					t.Errorf("%s %s %s: unfilled or marked up: %q", code, page, line.Key, shown)
				}
				for _, secret := range secrets {
					if strings.Contains(strings.ToLower(shown), secret) {
						t.Errorf("%s %s %s: shows %q: %q", code, page, line.Key, secret, shown)
					}
				}
			}
		}
	}
}
