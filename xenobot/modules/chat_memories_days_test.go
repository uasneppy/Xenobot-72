//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// memoriesDaySeed stores one day of the chat with a point about the member.
func memoriesDaySeed(t *testing.T, chatID, userID int64) {
	t.Helper()
	t.Cleanup(func() {
		_ = daymem.DeleteChat(context.Background(), chatID)
		_ = db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatMemoryOptOut{}).Error
	})
	day := models.ChatDay{ChatID: chatID, Kind: models.ChatDayDay, Day: "2026-12-27", Days: 1}
	if err := db.DB.Create(&day).Error; err != nil {
		t.Fatal(err)
	}
	point := models.ChatDayPoint{ChatID: chatID, DayID: day.ID, Text: "about them"}
	if err := db.DB.Create(&point).Error; err != nil {
		t.Fatal(err)
	}
	link := models.ChatDayLink{ChatID: chatID, PointID: point.ID, Kind: models.ChatDayLinkAbout, Ref: userID}
	if err := db.DB.Create(&link).Error; err != nil {
		t.Fatal(err)
	}
}

func TestMemoriesOptOut(t *testing.T) {
	env := newMemoriesEnv(t)
	chatSwap(t, &memListCooldown, 0)
	alice := env.member("Alice")
	memoriesDaySeed(t, env.chatID, alice.Id)
	chat := strconv.FormatInt(env.chatID, 10)
	chats, err := daymem.ChatsAbout(context.Background(), alice.Id)
	if err != nil || len(chats) != 1 {
		t.Fatalf("ChatsAbout = %v, %v", chats, err)
	}

	count := func(n int) string {
		return chatCannedTextWith(0, "memories_days_count", i18n.TranslationParams{"count": n})
	}
	// A group with days and no notes is listed, and its screen counts the points.
	tg := newMemoriesPM(env, alice)
	tg.command()
	tg.wants(count(1), chatCanned(t, "memories_btn_optout"))

	tg.press(map[string]string{"a": memActOptOut, "c": chat, "v": "1"})
	out, err := daymem.OptedOut(context.Background(), env.chatID)
	if err != nil || !out[alice.Id] || len(dayPointsOf(t, env.chatID)) != 0 {
		t.Fatalf("opted out %v, %v, points %v", out, err, dayPointsOf(t, env.chatID))
	}
	tg.wants(count(0), chatCanned(t, "memories_days_opted_out"), chatCanned(t, "memories_btn_optin"))
	tg.answered(chatCanned(t, "memories_optout_done"))

	// The points are gone, and /memories still shows the group and the way back.
	tg.command()
	tg.wants(count(0), chatCanned(t, "memories_days_opted_out"), chatCanned(t, "memories_btn_optin"))

	tg.press(map[string]string{"a": memActOptOut, "c": chat, "v": "0"})
	if out, _ := daymem.OptedOut(context.Background(), env.chatID); out[alice.Id] {
		t.Fatal("the wish was not taken back")
	}
	tg.answered(chatCanned(t, "memories_optin_done"))

	// A delete that fails keeps the wish and says what finishes it.
	chatSwap(t, &memoriesDaysForget, func(context.Context, int64, int64) (int64, error) { return 0, errors.New("down") })
	tg.press(map[string]string{"a": memActOptOut, "c": chat, "v": "1"})
	if out, _ := daymem.OptedOut(context.Background(), env.chatID); !out[alice.Id] {
		t.Error("a failed delete lost the wish")
	}
	tg.answered(chatCanned(t, "memories_optout_partial"))

	// A forged value and a member who left change nothing.
	tg.press(map[string]string{"a": memActOptOut, "c": chat, "v": "2"})
	tg.answered(chatCanned(t, "memories_unavailable"))
	env.tg.set(env.chatID, alice.Id, "left")
	tg.press(map[string]string{"a": memActOptOut, "c": chat, "v": "0"})
	tg.answered(chatCanned(t, "memories_unavailable"))
	if out, _ := daymem.OptedOut(context.Background(), env.chatID); !out[alice.Id] {
		t.Error("a member who left changed the wish")
	}
}

// A read that fails is said and never shown as no points.
func TestMemoriesDaysUnread(t *testing.T) {
	env := newMemoriesEnv(t)
	alice := env.member("Alice")
	memoriesSeed(t, env.chatID, alice.Id, "Has two cats")
	chatSwap(t, &memoriesDaysCount, func(context.Context, int64, int64) (int, error) { return 0, errors.New("down") })
	tg := newMemoriesPM(env, alice)
	tg.command()
	tg.wants(chatCanned(t, "memories_days_unread"))
	if strings.Contains(tg.last(), chatCannedTextWith(0, "memories_days_count", i18n.TranslationParams{"count": 0})) {
		t.Error("an unread count was shown as 0")
	}
}

// memoriesPM is one member's private inspector: what it last showed and answered.
type memoriesPM struct {
	env    *memoriesEnv
	member *gotgbot.User
	shown  moduleBotCall
}

func newMemoriesPM(env *memoriesEnv, member *gotgbot.User) *memoriesPM {
	return &memoriesPM{env: env, member: member}
}

func (p *memoriesPM) command() {
	p.env.t.Helper()
	p.env.command(p.member, true)
	sends := p.env.pmSends(p.member.Id)
	p.shown = sends[len(sends)-1]
}

func (p *memoriesPM) press(fields map[string]string) {
	p.env.t.Helper()
	edits := len(p.env.client.callsFor("editMessageText"))
	p.env.press(p.member, p.env.pm(p.member), encodeCallbackData(memCallbackNamespace, fields))
	if len(p.env.client.callsFor("editMessageText")) > edits {
		p.shown = p.env.lastEdit()
	}
}

func (p *memoriesPM) last() string { return fmt.Sprint(p.shown.Params["text"]) }

// wants checks the last screen holds each text, as a line or as a button.
func (p *memoriesPM) wants(texts ...string) {
	p.env.t.Helper()
	all := p.last()
	for _, b := range memoriesButtonsOf(p.shown) {
		all += "\n" + b.Text
	}
	for _, text := range texts {
		if !strings.Contains(all, text) {
			p.env.t.Errorf("the screen lacks %q:\n%s", text, all)
		}
	}
}

func (p *memoriesPM) answered(text string) {
	p.env.t.Helper()
	if got, _ := p.env.lastAnswer(); got != text {
		p.env.t.Errorf("answered %q, want %q", got, text)
	}
}
