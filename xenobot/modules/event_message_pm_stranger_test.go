//go:build testtools

package modules

import (
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestNoPrivateCopyToStrangers: /ban, /tban and /unban take any user ID, so a private copy goes only to someone
// who was a member of the group. Otherwise any group could have the bot write its text to anyone who started it.
func TestNoPrivateCopyToStrangers(t *testing.T) {
	withModerationGoldenLocales(t)
	const (
		left   = `{"status":"left","user":{"id":42,"is_bot":false,"first_name":"Ann"}}`
		kicked = `{"status":"kicked","user":{"id":42,"is_bot":false,"first_name":"Ann"},"until_date":0}`
		inChat = `{"status":"member","user":{"id":42,"is_bot":false,"first_name":"Ann"}}`
	)
	site := func(t *testing.T) (*botSite, map[int64]string) {
		s := newEventPMSite(t)
		for _, event := range []string{eventmsg.EventBan, eventmsg.EventTimedBan, eventmsg.EventUnban} {
			storeEventPM(t, s.chat.Id, event, "verify here", true)
		}
		records := map[int64]string{eventPMMember: left}
		s.bot.BotClient = memberRecordClient{BotClient: s.bot.BotClient, records: records}
		t.Cleanup(func() { db.DB.Where("chat_id = ?", s.chat.Id).Delete(&models.Chat{}) })
		return s, records
	}
	run := func(t *testing.T, s *botSite, text string, call func(*gotgbot.Bot, *ext.Context) error) {
		t.Helper()
		if err := call(s.bot, s.commandCtx(text, false, false)); err != ext.EndGroups {
			t.Fatalf("%s error = %v, want EndGroups", text, err)
		}
		waitEventPM(t)
	}
	copies := func(t *testing.T, s *botSite) int { return eventPMSentTo(t, s, []int64{eventPMMember}) }

	t.Run("a stranger", func(t *testing.T) {
		s, records := site(t)
		run(t, s, "/unban 42", bansModule.unban)
		run(t, s, "/ban 42", bansModule.ban)
		records[eventPMMember] = kicked // as Telegram answers after that ban
		run(t, s, "/tban 42 2h", bansModule.tBan)
		run(t, s, "/unban 42", bansModule.unban)
		if n := copies(t, s); n != 0 {
			t.Fatalf("private copies to someone who was never in the group = %d, want none", n)
		}
		if n := len(s.client.callsFor("banChatMember")) + len(s.client.callsFor("unbanChatMember")); n != 4 {
			t.Fatalf("ban and unban calls = %d, want all 4: only the copy is withheld", n)
		}
	})

	t.Run("a member who never wrote", func(t *testing.T) {
		s, records := site(t)
		records[eventPMMember] = inChat
		run(t, s, "/ban 42", bansModule.ban)
		if n := copies(t, s); n != 1 {
			t.Fatalf("private copies of the ban = %d, want 1", n)
		}
		records[eventPMMember] = kicked
		// UpdateChat's append is Postgres SQL: on SQLite it fails after the row is made and before the cache is dropped.
		dbcache.DeleteCache(dbcache.CacheKey("chat_users", s.chat.Id))
		run(t, s, "/unban 42", bansModule.unban)
		if n := copies(t, s); n != 2 {
			t.Fatalf("private copies after the unban = %d, want 2: the ban met them as a member", n)
		}
	})
}
