//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// settingsMediaWorstItems is n stored stickers with 17-digit row IDs and labels of 16 ampersands (each escapes to
// five characters): the worst case for the callback bytes and the length of the media screen.
func settingsMediaWorstItems(n int) []models.ChatPresenceMedia {
	items := make([]models.ChatPresenceMedia, 0, n)
	for i := range n {
		items = append(items, models.ChatPresenceMedia{
			ID: 12345678901234567 + int64(i), ChatID: -1001234567890, Kind: presence.MediaKindSticker,
			FileID: "file", FileUniqueID: "unique-" + strconv.Itoa(i), Label: strings.Repeat("&", presence.MaxMediaLabelRunes),
		})
	}
	return items
}

// settingsMediaSticker is a private message carrying one regular sticker.
func settingsMediaSticker(unique, emoji string) gotgbot.Message {
	return gotgbot.Message{Sticker: &gotgbot.Sticker{
		FileId: "file-" + unique, FileUniqueId: unique, Type: gotgbot.StickerTypeRegular, Emoji: emoji, Width: 512, Height: 512,
	}}
}

// settingsMediaGIF is a private message carrying one GIF (Telegram sets the animation and the document).
func settingsMediaGIF(unique string) gotgbot.Message {
	return gotgbot.Message{
		Animation: &gotgbot.Animation{FileId: "file-" + unique, FileUniqueId: unique, Width: 320, Height: 240, Duration: 2},
		Document:  &gotgbot.Document{FileId: "file-" + unique, FileUniqueId: unique},
	}
}

// settingsMediaSay sends msg as a private message of the menu's user through the real dispatcher and returns the
// texts the bot sent back to that private chat.
func settingsMediaSay(env *settingsListEnv, m *settingsBlacklistMenu, msg gotgbot.Message) []string {
	env.t.Helper()
	before := len(env.fake.sentTo(m.user.Id))
	sendPrivateMessage(env.settingsEnv, m.user, msg)
	return settingsEditTextsSince(env.settingsEnv, m.user, before)
}

// settingsMediaStored is the group's stored items, read fresh.
func settingsMediaStored(t *testing.T, chatID int64) []models.ChatPresenceMedia {
	t.Helper()
	items, err := presence.ListMedia(context.Background(), chatID)
	if err != nil {
		t.Fatalf("presence.ListMedia: %v", err)
	}
	return items
}

// settingsMediaSeed stores one GIF for the group and removes the group's items at the end of the test.
func settingsMediaSeed(t *testing.T, chatID int64, unique string) {
	t.Helper()
	t.Cleanup(func() { _ = presence.DeleteMediaChat(context.Background(), chatID) })
	res, err := presence.AddMedia(context.Background(), chatID, presence.MediaItem{
		Kind: presence.MediaKindGIF, FileID: "file-" + unique, FileUniqueID: unique,
	})
	if err != nil || res != presence.MediaAdded {
		t.Fatalf("presence.AddMedia(%s) = %v, %v", unique, res, err)
	}
}

// settingsMediaWait opens the media screen of the menu's group and presses Add, so the menu's user has a wait.
func settingsMediaWait(t *testing.T, env *settingsListEnv, m *settingsBlacklistMenu) {
	t.Helper()
	m.press("a", settingsActPresenceMedia)
	add, ok := m.markedButton("settings_btn_pe_add")
	if !ok {
		t.Fatal("the media screen has no Add button")
	}
	m.tap(add)
	if !env.redis.Exists(settingsInputKey(m.user.Id)) {
		t.Fatal("Add wrote no wait")
	}
}

// settingsMediaWant fails the test unless one of the replies carries the marker of key.
func settingsMediaWant(t *testing.T, replies []string, key string) {
	t.Helper()
	if !strings.Contains(strings.Join(replies, "\n"), staffMarker(key)) {
		t.Errorf("the replies %q lack %s", replies, key)
	}
}

// TestSettingsGesturesMedia: the admins keep the stickers and GIFs on the private media screen of the Gestures
// sub-page. Add starts a typed wait for one regular sticker or one GIF; a wrong kind and a duplicate keep the
// wait, a list filled meanwhile ends it, and a stored item answers the screen; delete is one tap scoped to the
// group; Cancel ends the wait; a failed write stores nothing; a Staff Group, a forged press, a group menu and an
// administrator without can_change_info store nothing.
func TestSettingsGesturesMedia(t *testing.T) {
	t.Run("the Gestures page opens the media screen, which lists nothing at first", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, false, false)
		_, keyboard := m.last()
		if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{1, 1, 1, 1, 1, 1, 2}) {
			t.Errorf("the Gestures sub-page row widths = %v, want [1 1 1 1 1 1 2]", widths)
		}
		manage, ok := m.markedButton("settings_btn_pa_media_list")
		if !ok {
			t.Fatal("the Gestures sub-page has no media row")
		}
		m.tap(manage)
		text, keyboard := m.last()
		for _, key := range []string{"settings_pe_title", "settings_pe_intro", "settings_pe_drop_line", "settings_pe_empty"} {
			if !containsMarker(text, key) {
				t.Errorf("the media screen lacks %s:\n%s", key, text)
			}
		}
		if widths := settingsListRowWidths(keyboard); !slices.Equal(widths, []int{1, 1, 2}) {
			t.Errorf("the empty media screen row widths = %v, want [1 1 2]", widths)
		}
		if add, ok := settingsButtonByMarker(keyboard, "settings_btn_pe_add"); !ok || settingsButtonFields(t, add)["a"] != settingsActPresenceMediaAdd {
			t.Errorf("the media screen's Add presses %v", add)
		}
		if back, ok := settingsButtonByMarker(keyboard, "settings_btn_back"); !ok || settingsButtonFields(t, back)["a"] != settingsActPresenceGestures {
			t.Errorf("Back must return to the Gestures sub-page: %v", back)
		}
		if got := settingsPresenceRows(t, env.chat.Id); got != 0 {
			t.Errorf("opening the media screen created %d presence rows", got)
		}
	})

	t.Run("one sticker or GIF per wait; a wrong kind and a duplicate keep the wait", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, false, false)
		settingsMediaWait(t, env, m)
		text, keyboard := m.last()
		if !containsMarker(text, "settings_pe_wait") || len(keyboard) != 1 || len(keyboard[0]) != 1 {
			t.Fatalf("Add drew:\n%s\n%v", text, keyboard)
		}
		if fields := settingsButtonFields(t, keyboard[0][0]); fields["a"] != settingsActPresenceMediaCancel || fields["t"] != settingsPresencePartMedia {
			t.Errorf("the prompt's Cancel carries %v, want a=pz t=g", fields)
		}
		for name, msg := range map[string]gotgbot.Message{
			"a text":                 {Text: "hello"},
			"a photo":                {Photo: []gotgbot.PhotoSize{{FileId: "photo", FileUniqueId: "photo-unique", Width: 10, Height: 10}}},
			"a mask sticker":         {Sticker: &gotgbot.Sticker{FileId: "mask", FileUniqueId: "mask-unique", Type: gotgbot.StickerTypeMask}},
			"a custom emoji sticker": {Sticker: &gotgbot.Sticker{FileId: "emoji", FileUniqueId: "emoji-unique", Type: gotgbot.StickerTypeCustomEmoji, CustomEmojiId: "1"}},
		} {
			replies := settingsMediaSay(env, m, msg)
			if len(replies) != 1 || !strings.Contains(replies[0], staffMarker("settings_pe_refuse_kind")) {
				t.Errorf("%s answered %q, want settings_pe_refuse_kind", name, replies)
			}
			settingsEditWaitKept(t, env.settingsEnv, m.user)
		}
		if items := settingsMediaStored(t, env.chat.Id); len(items) != 0 {
			t.Fatalf("refused messages stored %d items", len(items))
		}

		replies := settingsMediaSay(env, m, settingsMediaSticker("unique-a", "😀"))
		settingsMediaWant(t, replies, "settings_pe_saved")
		settingsMediaWant(t, replies, "settings_pe_item_sticker")
		settingsEditWaitGone(t, env.settingsEnv, m.user)
		items := settingsMediaStored(t, env.chat.Id)
		if len(items) != 1 || items[0].Kind != presence.MediaKindSticker || items[0].FileID != "file-unique-a" ||
			items[0].FileUniqueID != "unique-a" || items[0].Label != "😀" || items[0].AddedBy != m.user.Id {
			t.Fatalf("stored %+v, want the one sticker", items)
		}
		// One item per Add: with the wait finished, the next sticker is an ordinary private message.
		if replies := settingsMediaSay(env, m, settingsMediaSticker("unique-b", "😎")); len(replies) != 0 {
			t.Errorf("a sticker after the wait finished answered %q", replies)
		}

		settingsMediaWait(t, env, m)
		replies = settingsMediaSay(env, m, settingsMediaSticker("unique-a", "😀"))
		if len(replies) != 1 || !strings.Contains(replies[0], staffMarker("settings_pe_refuse_exists")) {
			t.Errorf("a duplicate answered %q, want settings_pe_refuse_exists", replies)
		}
		settingsEditWaitKept(t, env.settingsEnv, m.user)
		replies = settingsMediaSay(env, m, settingsMediaGIF("unique-gif"))
		settingsMediaWant(t, replies, "settings_pe_saved")
		settingsMediaWant(t, replies, "settings_pe_item_gif")
		items = settingsMediaStored(t, env.chat.Id)
		if len(items) != 2 || items[1].Kind != presence.MediaKindGIF || items[1].FileID != "file-unique-gif" || items[1].Label != "" {
			t.Fatalf("stored %+v, want the sticker and the GIF", items)
		}
	})

	t.Run("a full list hides Add, refuses a stale Add and ends a wait the list filled meanwhile", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, false, false)
		for i := range presence.MaxMedia - 1 {
			settingsMediaSeed(t, env.chat.Id, "seed-"+strconv.Itoa(i))
		}
		settingsMediaWait(t, env, m)
		settingsMediaSeed(t, env.chat.Id, "seed-last") // another admin fills the last slot meanwhile
		replies := settingsMediaSay(env, m, settingsMediaSticker("unique-late", "🙂"))
		settingsMediaWant(t, replies, "settings_pe_refuse_full")
		settingsMediaWant(t, replies, "settings_edit_wait_stopped")
		settingsEditWaitGone(t, env.settingsEnv, m.user)
		if n := len(settingsMediaStored(t, env.chat.Id)); n != presence.MaxMedia {
			t.Fatalf("stored %d items, want %d", n, presence.MaxMedia)
		}
		m.press("a", settingsActPresenceMedia)
		if _, ok := m.markedButton("settings_btn_pe_add"); ok {
			t.Error("a full list still draws Add")
		}
		m.press("a", settingsActPresenceMediaAdd)
		if text, _ := m.last(); !containsMarker(text, "settings_pe_refuse_full") {
			t.Errorf("a stale Add on a full list drew:\n%s", text)
		}
		if env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Error("a stale Add on a full list wrote a wait")
		}
	})

	t.Run("delete removes one item of this group only, once", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, false, false)
		settingsMediaSeed(t, env.chat.Id, "keep-1")
		settingsMediaSeed(t, env.chat.Id, "drop-2")
		other := uniqueModuleChatID()
		settingsMediaSeed(t, other, "other-1")
		mine, theirs := settingsMediaStored(t, env.chat.Id), settingsMediaStored(t, other)
		m.press("a", settingsActPresenceMedia)
		m.tap(m.button(settingsListDeleteIcon + "2"))
		if text, _ := m.last(); !containsMarker(text, "settings_pe_removed") {
			t.Errorf("a delete drew no notice:\n%s", text)
		}
		if got := settingsMediaStored(t, env.chat.Id); len(got) != 1 || got[0].FileUniqueID != "keep-1" {
			t.Fatalf("after the delete stored %+v, want keep-1 alone", got)
		}
		m.press("a", settingsActPresenceMediaRemove, "r", strconv.FormatInt(mine[1].ID, 10))
		if text, _ := m.last(); containsMarker(text, "settings_pe_removed") {
			t.Errorf("a second press of a deleted item drew the removed notice:\n%s", text)
		}
		m.press("a", settingsActPresenceMediaRemove, "r", strconv.FormatInt(theirs[0].ID, 10))
		if got := settingsMediaStored(t, other); len(got) != 1 {
			t.Errorf("a press naming another group's item deleted it: %+v", got)
		}
		if got := settingsMediaStored(t, env.chat.Id); len(got) != 1 {
			t.Errorf("a press naming another group's item changed this group: %+v", got)
		}
	})

	t.Run("Cancel ends the wait and redraws the screen", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, false, false)
		settingsMediaWait(t, env, m)
		m.press("a", settingsActPresenceMediaCancel, "t", settingsPresencePartMedia)
		settingsEditWaitGone(t, env.settingsEnv, m.user)
		if text, _ := m.last(); !containsMarker(text, "settings_pe_intro") || !containsMarker(text, "settings_edit_cancelled") {
			t.Errorf("Cancel drew:\n%s", text)
		}
	})

	t.Run("a failed write stores nothing and keeps the wait", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, false, false)
		settingsMediaWait(t, env, m)
		mreqSwap(t, &settingsMediaAdd, func(context.Context, int64, presence.MediaItem) (presence.MediaAddResult, error) {
			return 0, errors.New("db down")
		})
		replies := settingsMediaSay(env, m, settingsMediaSticker("unique-f", "😀"))
		if len(replies) != 1 || !strings.Contains(replies[0], staffMarker("common_settings_save_failed")) {
			t.Errorf("a failed save answered %q", replies)
		}
		settingsEditWaitKept(t, env.settingsEnv, m.user)
		settingsMediaSeed(t, env.chat.Id, "seed-1")
		mreqSwap(t, &settingsMediaDelete, func(context.Context, int64, int64) (bool, error) { return false, errors.New("db down") })
		m.press("a", settingsActPresenceMediaRemove, "r", strconv.FormatInt(settingsMediaStored(t, env.chat.Id)[0].ID, 10))
		if text, _ := m.last(); !containsMarker(text, "common_settings_save_failed") {
			t.Errorf("a failed delete drew:\n%s", text)
		}
		if got := settingsMediaStored(t, env.chat.Id); len(got) != 1 || got[0].FileUniqueID != "seed-1" {
			t.Errorf("stored %+v, want the seeded item alone", got)
		}
	})

	t.Run("a Staff Group refuses every press and a reply it cannot tell apart from one ends the wait", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, false, false)
		settingsMediaWait(t, env, m)
		mreqSwap(t, &settingsPresenceStaffLookup, func(int64) (*models.StaffGroup, error) { return nil, errors.New("db down") })
		replies := settingsMediaSay(env, m, settingsMediaSticker("unique-s", "😀"))
		settingsMediaWant(t, replies, "common_callback_invalid_request")
		settingsMediaWant(t, replies, "settings_edit_wait_stopped")
		settingsEditWaitGone(t, env.settingsEnv, m.user)
		if items := settingsMediaStored(t, env.chat.Id); len(items) != 0 {
			t.Errorf("a reply in a group that may be a Staff Group stored %d items", len(items))
		}
		mreqSwap(t, &settingsPresenceStaffLookup, func(int64) (*models.StaffGroup, error) {
			return &models.StaffGroup{ChatID: env.chat.Id}, nil
		})
		for _, kv := range [][]string{
			{"a", settingsActPresenceMedia},
			{"a", settingsActPresenceMediaAdd},
			{"a", settingsActPresenceMediaCancel, "t", settingsPresencePartMedia},
			{"a", settingsActPresenceMediaRemove, "r", "1"},
			{"a", settingsActPresenceMediaMood, "k", "1", "v", "l"},
			{"a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlChimeMediaDrop, "v", "1"},
		} {
			settingsSpeakingAlert(t, env, m, "common_callback_invalid_request", kv...)
		}
		if env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Error("a Staff Group press wrote a wait")
		}
	})

	t.Run("forged and group-menu presses are refused in step 1", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, false, false)
		lookups := func() int { return len(env.fake.callsFor("getChatMember")) }
		wantInvalid := func(name string, press func()) {
			t.Helper()
			before := lookups()
			press()
			if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
				t.Errorf("%s answered %q (alert %v), want the invalid-request alert", name, answer, alert)
			}
			if got := lookups(); got != before {
				t.Errorf("%s made %d getChatMember calls, want 0", name, got-before)
			}
		}
		for name, kv := range map[string][]string{
			"pe with an extra key":    {"a", settingsActPresenceMedia, "x", "1"},
			"pd with an extra key":    {"a", settingsActPresenceMediaAdd, "t", settingsPresencePartMedia},
			"pz without t":            {"a", settingsActPresenceMediaCancel},
			"pz with another part":    {"a", settingsActPresenceMediaCancel, "t", settingsPresencePartTopics},
			"pn without r":            {"a", settingsActPresenceMediaRemove},
			"pn with r=0":             {"a", settingsActPresenceMediaRemove, "r", "0"},
			"pn with a leading zero":  {"a", settingsActPresenceMediaRemove, "r", "01"},
			"pn with a sign":          {"a", settingsActPresenceMediaRemove, "r", "-1"},
			"pn with eighteen digits": {"a", settingsActPresenceMediaRemove, "r", "123456789012345678"},
			"pn with a word":          {"a", settingsActPresenceMediaRemove, "r", "x"},
			"pn with an extra key":    {"a", settingsActPresenceMediaRemove, "r", "1", "v", "1"},
			"pp without k":            {"a", settingsActPresenceMediaMood, "v", "l"},
			"pp without v":            {"a", settingsActPresenceMediaMood, "k", "1"},
			"pp with k=0":             {"a", settingsActPresenceMediaMood, "k", "0", "v", "l"},
			"pp with leading zero k":  {"a", settingsActPresenceMediaMood, "k", "01", "v", "l"},
			"pp with sign k":          {"a", settingsActPresenceMediaMood, "k", "-1", "v", "l"},
			"pp with 18-digit k":      {"a", settingsActPresenceMediaMood, "k", "123456789012345678", "v", "l"},
			"pp with invalid v":       {"a", settingsActPresenceMediaMood, "k", "1", "v", "z"},
			"pp with an extra key":    {"a", settingsActPresenceMediaMood, "k", "1", "v", "l", "x", "1"},
			"pz with an extra key":    {"a", settingsActPresenceMediaCancel, "t", settingsPresencePartMedia, "r", "1"},
		} {
			wantInvalid(name, func() { m.press(kv...) })
		}
		groupMsg := env.openMenu(m.user)
		for _, kv := range [][]string{
			{"a", settingsActPresenceMedia},
			{"a", settingsActPresenceMediaAdd},
			{"a", settingsActPresenceMediaCancel, "t", settingsPresencePartMedia},
			{"a", settingsActPresenceMediaRemove, "r", "1"},
			{"a", settingsActPresenceMediaMood, "k", "1", "v", "l"},
		} {
			wantInvalid("a group menu's "+kv[1], func() { env.press(m.user, groupMsg, env.groupFields(m.user, kv...)) })
		}
		if env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Error("a forged press wrote a wait")
		}
	})

	t.Run("an administrator without can_change_info views but cannot add, tag, toggle drop, or delete", func(t *testing.T) {
		env, _ := newSettingsPersonalityEnv(t)
		settingsMediaSeed(t, env.chat.Id, "seed-1")
		listEditAdmin(env.settingsEnv, env.chat, env.admin, false)
		m := settingsListOpenMenuPage(env, env.chat, env.admin, settingsPagePresence)
		m.press("a", settingsActPresenceMedia)
		if text, _ := m.last(); !containsMarker(text, "settings_pe_intro") {
			t.Fatalf("an administrator without can_change_info could not open the media screen:\n%s", text)
		}
		id := strconv.FormatInt(settingsMediaStored(t, env.chat.Id)[0].ID, 10)
		settingsSpeakingAlert(t, env, m, "settings_no_change_info", "a", settingsActPresenceMediaAdd)
		settingsSpeakingAlert(t, env, m, "settings_no_change_info", "a", settingsActPresenceMediaMood, "k", id, "v", "l")
		settingsSpeakingAlert(t, env, m, "settings_no_change_info", "a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlChimeMediaDrop, "v", "1")
		settingsSpeakingAlert(t, env, m, "settings_no_change_info", "a", settingsActPresenceMediaRemove, "r", id)
		if env.redis.Exists(settingsInputKey(m.user.Id)) {
			t.Error("a refused Add wrote a wait")
		}
		if got := settingsMediaStored(t, env.chat.Id); len(got) != 1 || got[0].Label != "" {
			t.Errorf("a refused action changed the list: %+v", got)
		}
	})

	t.Run("md Chime media drops is gated on Conversations and saves idempotently", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, false, false)
		settingsSpeakingAlert(t, env, m, "settings_ps_need_owner", "a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlChimeMediaDrop, "v", "1")
		if got := settingsPresenceStored(t, env.chat.Id).ChimeMediaDrop; got {
			t.Fatal("refused md enable stored true")
		}
		if err := presence.SetChimeMediaDrop(context.Background(), env.chat.Id, true, 1); err != nil {
			t.Fatal(err)
		}
		m.press("a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlChimeMediaDrop, "v", "0")
		if got := settingsPresenceStored(t, env.chat.Id).ChimeMediaDrop; got {
			t.Error("Off was refused when Conversations off")
		}

		env2, m2 := settingsGesturesMenu(t, true, false)
		m2.press("a", settingsActPresenceMedia)
		m2.press("a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlChimeMediaDrop, "v", "1")
		if got := settingsPresenceStored(t, env2.chat.Id).ChimeMediaDrop; !got {
			t.Fatal("md=1 did not store true when Conversations on")
		}
		var writes atomic.Int32
		origDrop := presenceWrites.ChimeMediaDrop
		presenceWrites.ChimeMediaDrop = func(ctx context.Context, chatID int64, enabled bool, by int64) error {
			writes.Add(1)
			return origDrop(ctx, chatID, enabled, by)
		}
		t.Cleanup(func() { presenceWrites.ChimeMediaDrop = origDrop })
		m2.press("a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlChimeMediaDrop, "v", "1")
		if writes.Load() != 0 {
			t.Errorf("idempotent md press made %d writes, want 0", writes.Load())
		}
		presenceWrites.ChimeMediaDrop = func(context.Context, int64, bool, int64) error { return errors.New("db down") }
		m2.press("a", settingsActToggle, "p", settingsPagePresence, "t", settingsPresenceControlChimeMediaDrop, "v", "0")
		if text, _ := m2.last(); !containsMarker(text, "common_settings_save_failed") {
			t.Errorf("md write error drew:\n%s", text)
		}
	})

	t.Run("pp mood bar tags and clears the newest item with cross-chat isolation", func(t *testing.T) {
		env, m := settingsGesturesMenu(t, false, false)
		settingsMediaSeed(t, env.chat.Id, "gif-first")
		settingsMediaSeed(t, env.chat.Id, "gif-latest")
		items := settingsMediaStored(t, env.chat.Id)
		latestID := strconv.FormatInt(items[1].ID, 10)
		m.press("a", settingsActPresenceMedia)
		_, kb := m.last()
		laughBtn, ok := settingsChatFind(t, kb, func(f map[string]string) bool {
			return f["a"] == settingsActPresenceMediaMood && f["k"] == latestID && f["v"] == "l"
		})
		if !ok {
			t.Fatalf("mood bar missing 😂 button targeting newest row %s: %+v", latestID, kb)
		}
		m.tap(laughBtn)
		text, kb := m.last()
		if !containsMarker(text, "settings_pe_mood_saved") || !containsMarker(text, "settings_pe_item_gif_mood") || !strings.Contains(text, "😂 laugh") {
			t.Errorf("mood save screen missing markers/text:\n%s", text)
		}
		if items = settingsMediaStored(t, env.chat.Id); items[1].Label != banterMoodLaugh || items[0].Label != "" {
			t.Errorf("mood save stored %+v", items)
		}
		clearBtn, ok := settingsChatFind(t, kb, func(f map[string]string) bool {
			return f["a"] == settingsActPresenceMediaMood && f["k"] == latestID && f["v"] == "-"
		})
		if !ok {
			t.Fatalf("mood bar missing clear button: %+v", kb)
		}
		m.tap(clearBtn)
		text, _ = m.last()
		if !containsMarker(text, "settings_pe_mood_cleared") {
			t.Errorf("mood clear screen missing settings_pe_mood_cleared:\n%s", text)
		}
		if items = settingsMediaStored(t, env.chat.Id); items[1].Label != "" {
			t.Errorf("mood clear left label %q", items[1].Label)
		}

		// Cross-chat isolation: tapping pp with another chat's media ID changes nothing.
		otherChat := env.chat.Id - 123
		settingsMediaSeed(t, otherChat, "other-gif")
		otherID := strconv.FormatInt(settingsMediaStored(t, otherChat)[0].ID, 10)
		m.press("a", settingsActPresenceMediaMood, "k", otherID, "v", "f")
		if got := settingsMediaStored(t, otherChat)[0].Label; got != "" {
			t.Errorf("cross-chat pp overwrote label %q", got)
		}

		// SetMediaLabel error shows common_settings_save_failed.
		mreqSwap(t, &settingsMediaSetLabel, func(context.Context, int64, int64, string) (bool, error) {
			return false, errors.New("label write down")
		})
		m.press("a", settingsActPresenceMediaMood, "k", latestID, "v", "f")
		if text, _ := m.last(); !containsMarker(text, "common_settings_save_failed") {
			t.Errorf("SetMediaLabel error drew:\n%s", text)
		}
	})

	t.Run("GIF upload extracts canonical mood from caption and scrubs blocked captions", func(t *testing.T) {
		gifWith := func(unique, caption string) *gotgbot.Message {
			m := settingsMediaGIF(unique)
			m.Caption = caption
			return &m
		}
		for _, tc := range []struct {
			caption string
			want    string
		}{
			{"😂", banterMoodLaugh},
			{"great hype 🔥", banterMoodHype},
			{"applause", banterMoodApplause},
			{"just a random caption", ""},
			{"nigger 😂", ""},
			{"", ""},
		} {
			item, ok := settingsMediaItemOf(gifWith("cap-u", tc.caption), 42)
			if !ok || item.Label != tc.want {
				t.Errorf("settingsMediaItemOf(caption=%q) = (%+v, %v), want Label=%q", tc.caption, item, ok, tc.want)
			}
		}
	})
}
