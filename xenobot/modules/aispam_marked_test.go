//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

const markedText = "limited offer, write me for the investment"

// markBad stores the group's mark on a text, as /spam does.
func (e *correctEnv) markBad(t *testing.T, text string) {
	t.Helper()
	fp := spamFingerprint(moderationViewOf(&gotgbot.Message{Text: text}))
	if err := spammarks.Set(context.Background(), e.chat.Id, fp, spammarks.VerdictBad, e.admin.Id); err != nil {
		t.Fatalf("spammarks.Set: %v", err)
	}
}

func (e *correctEnv) mode(t *testing.T, mode aispam.Mode) {
	t.Helper()
	if err := aispam.SetMode(context.Background(), e.chat.Id, mode); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
}

func (e *correctEnv) wasDeleted(id int64) bool {
	for _, call := range e.callsTo("deleteMessage", e.chat.Id) {
		if fmt.Sprint(call.Params["message_id"]) == fmt.Sprint(id) {
			return true
		}
	}
	return false
}

// TestMarkedTextNeedsNoAI: a text an admin marked with /spam goes at its next appearance whether the
// AI filter is off in the group, not set up or switched off on the server, with the whole trail of a
// deletion (record, log post, Not spam and Ban), no provider call, nothing kept of the sender and no
// verdict for the raid counter.
func TestMarkedTextNeedsNoAI(t *testing.T) {
	for name, without := range map[string]func(t *testing.T, e *correctEnv){
		"off in the group":           func(t *testing.T, e *correctEnv) { e.mode(t, aispam.ModeOff) },
		"no provider key":            func(t *testing.T, _ *correctEnv) { withAISpamTestConfig(t, "", true, 0) },
		"switched off on the server": func(t *testing.T, _ *correctEnv) { withAISpamTestConfig(t, "typesafe-test-key", false, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newCorrectEnv(t)
			mreqSwap(t, &raidSettingsLookup, func(context.Context, int64) (*models.ChatRaidDetection, error) {
				return &models.ChatRaidDetection{AIEnabled: true, AIThreshold: 500}, nil
			})
			without(t, e)
			if id := e.post(t, gotgbot.Message{Text: markedText}, false); e.wasDeleted(id) {
				t.Fatal("a text nobody marked was deleted")
			}

			// The admin replies /spam to it.
			e.nextID++
			spam := aispamMessageUpdate(e.chat, e.admin, e.nextID, "/spam")
			spam.Message.Date = time.Now().Unix()
			spam.Message.ReplyToMessage = &gotgbot.Message{
				MessageId: 5, Date: time.Now().Unix(), Chat: e.chat, From: &e.member, Text: markedText,
			}
			aispamProcessRawUpdate(t, e.dispatcher, e.bot, spam)

			posts := len(e.callsTo("sendMessage", e.channel))
			id := e.post(t, gotgbot.Message{Text: "  Limited OFFER, write me for the investment"}, false)
			if !e.wasDeleted(id) {
				t.Fatal("a marked text stayed")
			}
			rows := e.records(t)
			if len(rows) != 2 || rows[0].MessageID != id || rows[0].ActorKind != modrecords.ActorRule ||
				rows[0].Source != modrecords.SourceSpamMark || rows[0].Action != modrecords.ActionDelete {
				t.Fatalf("records = %+v, want the deletion recorded as a marked text", rows)
			}
			logged := e.callsTo("sendMessage", e.channel)[posts:]
			if len(logged) != 1 {
				t.Fatalf("log posts = %d, want 1", len(logged))
			}
			text := fmt.Sprint(logged[0].Params["text"])
			if !strings.Contains(text, "<b>• Rule:</b> text an admin marked as spam") || !strings.Contains(text, "Limited OFFER") {
				t.Errorf("log post = %q, want it to name the mark and show the text", text)
			}
			want := []string{"Not spam|" + spamData(spamNotSpam, rows[0].ID), "Ban|" + spamData(spamBan, rows[0].ID)}
			if got := buttonsOf(logged[0].Params["reply_markup"]); !slices.Equal(got, want) {
				t.Errorf("buttons = %q, want %q", got, want)
			}
			if e.asked.Load() != 0 {
				t.Errorf("the provider was asked %d times", e.asked.Load())
			}
			for _, key := range e.redis.Keys() {
				if strings.HasPrefix(key, raidKey(e.chat.Id, raidPartAIVerdicts)) || key == aispamTextsKey(e.chat.Id, e.member.Id) {
					t.Errorf("left %s behind", key)
				}
			}

			// Not spam ends it.
			if said := e.press(t, e.admin, e.logChat(), logged[0].Params["reply_markup"], spamData(spamNotSpam, rows[0].ID)); said == "" {
				t.Error("Not spam was refused")
			}
			if id := e.post(t, gotgbot.Message{Text: markedText}, false); e.wasDeleted(id) {
				t.Error("a text cleared with Not spam was deleted")
			}
		})
	}
}

// TestMarkedTextWithAIPaused: a paused provider changes nothing, and the record says it was the mark.
func TestMarkedTextWithAIPaused(t *testing.T) {
	e := newCorrectEnv(t)
	e.markBad(t, markedText)
	for range aispamBreakerFailures {
		aispamBreakerRecordFailure(e.chat.Id)
	}
	id := e.post(t, gotgbot.Message{Text: markedText}, false)
	if rows := e.records(t); !e.wasDeleted(id) || len(rows) != 1 || rows[0].Source != modrecords.SourceSpamMark {
		t.Fatalf("deleted = %v, records = %+v", e.wasDeleted(id), rows)
	}
}

// TestMarkedTextFromChannel: a channel posting as itself is held to the marks with the filter on and
// off; its record has no Ban, which the bot cannot do to a channel here.
func TestMarkedTextFromChannel(t *testing.T) {
	// Telegram may name its Channel Bot as the sender, or nobody.
	for mode, from := range map[aispam.Mode]*gotgbot.User{
		aispam.ModeOff: nil, aispam.ModeOn: {Id: 136817688, IsBot: true, FirstName: "Channel", Username: "Channel_Bot"},
	} {
		e := newCorrectEnv(t)
		e.mode(t, mode)
		e.markBad(t, markedText)
		ads := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel", Title: "Ads"}
		if id := e.post(t, gotgbot.Message{From: from, SenderChat: &ads, Text: "a clean post of the channel"}, false); e.wasDeleted(id) {
			t.Errorf("mode %v: a text nobody marked was deleted", mode)
		}
		id := e.post(t, gotgbot.Message{From: from, SenderChat: &ads, Text: markedText}, false)
		if !e.wasDeleted(id) || e.asked.Load() != 0 {
			t.Fatalf("mode %v: deleted = %v, provider calls %d", mode, e.wasDeleted(id), e.asked.Load())
		}
		rows, err := modrecords.ListForTarget(context.Background(), e.chat.Id, ads.Id, 0, 5)
		if err != nil || len(rows) != 1 || !rows[0].TargetIsChat {
			t.Fatalf("mode %v: records = %+v, %v", mode, rows, err)
		}
		posts := e.callsTo("sendMessage", e.channel)
		if len(posts) != 1 || !strings.Contains(fmt.Sprint(posts[0].Params["text"]), "Ads [<code>") {
			t.Fatalf("mode %v: log posts = %v", mode, posts)
		}
		want := []string{"Not spam|" + spamData(spamNotSpam, rows[0].ID)}
		if got := buttonsOf(posts[0].Params["reply_markup"]); !slices.Equal(got, want) {
			t.Errorf("mode %v: buttons = %q, want %q", mode, got, want)
		}

		// The group's own voices are spared.
		linked := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel", Title: "Linked"}
		for who, msg := range map[string]gotgbot.Message{
			"an anonymous admin": {From: &gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group"}, SenderChat: &e.chat},
			"the linked channel": {From: &gotgbot.User{Id: 777000, FirstName: "Telegram"}, SenderChat: &linked, IsAutomaticForward: true},
		} {
			msg.Text = markedText
			if id := e.post(t, msg, false); e.wasDeleted(id) {
				t.Errorf("mode %v: %s was held to the marks", mode, who)
			}
		}
	}
}

// TestMarkedTextSpares: with the filter off the marks spare whom the filter spares, and whoever cannot
// be told.
func TestMarkedTextSpares(t *testing.T) {
	e := newCorrectEnv(t)
	e.mode(t, aispam.ModeOff)
	e.markBad(t, markedText)
	approved := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Pat"}
	if err := approvals.AddApprovedUser(e.chat.Id, approved.Id, 1, "test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.ApprovedUsers{}) })
	e.botSite.client.responses["getChatAdministrators"] = []byte(`[` + lockdownAdminJSON(e.other.Id, true, false) + `]`)
	cache.InvalidateAdminCache(e.chat.Id)
	for who, from := range map[string]gotgbot.User{
		"an admin": e.other, "an approved member": approved, "a bot": {Id: 4242, IsBot: true, FirstName: "Helper"},
		"the bot itself": e.bot.User, "a service account": {Id: 777000, FirstName: "Telegram"},
	} {
		if id := e.post(t, gotgbot.Message{From: &from, Text: markedText}, false); e.wasDeleted(id) {
			t.Errorf("%s was held to the marks", who)
		}
	}
	if id := e.post(t, gotgbot.Message{Text: markedText}, false); !e.wasDeleted(id) {
		t.Fatal("control: a member's marked text stayed")
	}

	// What cannot be read deletes nothing.
	down := errors.New("database down")
	for what, breaks := range map[string]func(t *testing.T){
		"the marks": func(t *testing.T) {
			mreqSwap(t, &spamBadPrints, func(context.Context, int64) ([]string, error) { return nil, down })
		},
		"the mark itself": func(t *testing.T) {
			mreqSwap(t, &spamMarkGet, func(context.Context, int64, string) (string, error) { return "", down })
		},
		"the group's mode": func(t *testing.T) {
			mreqSwap(t, &aispamSettingsRead, func(context.Context, int64) (aispam.Settings, error) { return aispam.Settings{}, down })
		},
		"the approvals": func(t *testing.T) {
			mreqSwap(t, &memberDeletionApprovedLookup, func(context.Context, int64, int64) (bool, error) { return false, down })
		},
		"the admins": func(t *testing.T) {
			e.client.mu.Lock()
			e.client.fail["getChatAdministrators"], e.client.fail["getChatMember"] = down, down
			e.client.mu.Unlock()
			cache.InvalidateAdminCache(e.chat.Id)
			t.Cleanup(func() {
				e.client.mu.Lock()
				clear(e.client.fail)
				e.client.mu.Unlock()
			})
		},
	} {
		t.Run(what, func(t *testing.T) {
			breaks(t)
			if id := e.post(t, gotgbot.Message{Text: markedText}, false); e.wasDeleted(id) {
				t.Error("deleted on an unknown answer")
			}
		})
	}
}

// TestMarkedTextEdited: an edit into a marked text goes like a new message, unless it is too old to
// delete.
func TestMarkedTextEdited(t *testing.T) {
	e := newCorrectEnv(t)
	e.mode(t, aispam.ModeOff)
	e.markBad(t, markedText)
	id := e.post(t, gotgbot.Message{Text: "hello everyone, nice to meet you"}, false)
	if e.post(t, gotgbot.Message{MessageId: id, Text: markedText}, true); !e.wasDeleted(id) {
		t.Error("an edit into a marked text stayed")
	}
	e.nextID++
	old := gotgbot.Message{
		MessageId: e.nextID, Date: time.Now().Add(-deletionDropAge - time.Hour).Unix(), Chat: e.chat, From: &e.member, Text: markedText,
	}
	aispamProcessRawUpdate(t, e.dispatcher, e.bot, &gotgbot.Update{UpdateId: uniqueLinkOwnerID(), EditedMessage: &old})
	waitAISpamChecks()
	if e.wasDeleted(old.MessageId) {
		t.Error("an edit of a message two days old was acted on")
	}
}

// TestMarkedTextPracticeWithoutAI: a group in practice only gets the report, also when the provider is
// not set up, and nothing at all with nowhere to report.
func TestMarkedTextPracticeWithoutAI(t *testing.T) {
	e := newCorrectEnv(t)
	practiceMode(t, e.chat.Id)
	withAISpamTestConfig(t, "", true, 0)
	e.markBad(t, markedText)
	e.post(t, gotgbot.Message{Text: markedText}, false)
	e.wantNothingDone(t)
	rows, posts := practiceRows(t, e.chat.Id), e.callsTo("sendMessage", e.channel)
	if len(rows) != 1 || !rows[0].Practice || rows[0].Source != modrecords.SourceSpamMark || len(posts) != 1 {
		t.Fatalf("records = %+v, posts = %d, want one practice report", rows, len(posts))
	}
	if err := logchannels.SetCategory(e.chat.Id, logchannels.CategoryAutomated, false); err != nil {
		t.Fatal(err)
	}
	e.post(t, gotgbot.Message{Text: markedText}, false)
	e.wantNothingDone(t)
	if rows := practiceRows(t, e.chat.Id); len(rows) != 1 {
		t.Fatalf("records = %d with nowhere to report, want no new one", len(rows))
	}
}

// TestMarkedLongText: Not spam on a marked text too long to be shown whole takes the group's mark away, so
// it is not deleted for ever, and does not call the text good, so the filter still judges it.
func TestMarkedLongText(t *testing.T) {
	long := strings.Repeat("the agenda of the meeting, point by point; ", 30)
	for _, mode := range []aispam.Mode{aispam.ModeOff, aispam.ModeOn} {
		e := newCorrectEnv(t)
		e.mode(t, mode)
		e.markBad(t, long)
		if id := e.post(t, gotgbot.Message{Text: long}, false); !e.wasDeleted(id) || e.asked.Load() != 0 {
			t.Fatalf("mode %v: deleted = %v, provider calls %d", mode, e.wasDeleted(id), e.asked.Load())
		}
		rows, posts := e.records(t), e.callsTo("sendMessage", e.channel)
		keyboard, data := posts[0].Params["reply_markup"], spamData(spamNotSpam, rows[0].ID)

		mreqSwap(t, &spamMarkClear, func(context.Context, int64, string) error { return errors.New("database down") })
		if said := e.press(t, e.admin, e.logChat(), keyboard, data); !strings.Contains(said, "nothing was changed") {
			t.Errorf("mode %v: a failed correction said %q", mode, said)
		}
		spamMarkClear = spammarks.ClearBad
		if said := e.press(t, e.admin, e.logChat(), keyboard, data); !strings.Contains(said, "I cannot remember this text") {
			t.Errorf("mode %v: Not spam said %q", mode, said)
		}
		if mark := verdictOf(t, e.chat.Id, long); mark != "" {
			t.Errorf("mode %v: the mark is %q, want none", mode, mark)
		}
		id := e.post(t, gotgbot.Message{Text: long}, false)
		if judged := e.asked.Load() == 1; judged != (mode == aispam.ModeOn) || e.wasDeleted(id) != judged {
			t.Errorf("mode %v: afterwards deleted = %v, provider calls %d", mode, e.wasDeleted(id), e.asked.Load())
		}
	}
}

// TestMarkedContact: a shared contact has no text of its own, so its card is shown line by line and there is
// nothing to repost.
func TestMarkedContact(t *testing.T) {
	e := newCorrectEnv(t)
	e.mode(t, aispam.ModeOff)
	card := gotgbot.Contact{FirstName: "Cheap", LastName: "Coins", PhoneNumber: "+380501112233"}
	e.nextID++
	spam := aispamMessageUpdate(e.chat, e.admin, e.nextID, "/spam")
	spam.Message.Date = time.Now().Unix()
	spam.Message.ReplyToMessage = &gotgbot.Message{MessageId: 5, Date: time.Now().Unix(), Chat: e.chat, From: &e.member, Contact: &card}
	aispamProcessRawUpdate(t, e.dispatcher, e.bot, spam)
	posts := len(e.callsTo("sendMessage", e.channel))
	if id := e.post(t, gotgbot.Message{Contact: &card}, false); !e.wasDeleted(id) {
		t.Fatal("a marked contact stayed")
	}
	logged := e.callsTo("sendMessage", e.channel)[posts:]
	if len(logged) != 1 || !strings.Contains(fmt.Sprint(logged[0].Params["text"]), "\n\n→ Cheap Coins\n→ +380501112233") ||
		strings.Contains(fmt.Sprint(logged[0].Params["text"]), "\n\n\n") {
		t.Errorf("log posts = %v", logged)
	}
	e.press(t, e.admin, e.logChat(), logged[0].Params["reply_markup"], spamData(spamNotSpam, e.records(t)[0].ID))
	if buttons := e.lastEdit(t); len(buttons) != 1 || !strings.HasPrefix(buttons[0], "Trust this member|") {
		t.Errorf("buttons after Not spam = %q, want Trust alone: there is no text to repost", buttons)
	}
	if id := e.post(t, gotgbot.Message{Contact: &card}, false); e.wasDeleted(id) {
		t.Error("a cleared contact was deleted")
	}
}

// TestMarkedTextCost: with the filter off a message costs one read of the cached marks and nothing
// else, and a text too short to be marked not even that.
func TestMarkedTextCost(t *testing.T) {
	defer raidPosts.wait()
	e := newCorrectEnv(t)
	e.mode(t, aispam.ModeOff)
	var sets, marks, approvalsRead int
	mreqSwap(t, &spamBadPrints, func(ctx context.Context, chatID int64) ([]string, error) {
		sets++
		return spammarks.BadFingerprints(ctx, chatID)
	})
	mreqSwap(t, &spamMarkGet, func(ctx context.Context, chatID int64, fp string) (string, error) {
		marks++
		return spammarks.Get(ctx, chatID, fp)
	})
	mreqSwap(t, &memberDeletionApprovedLookup, func(context.Context, int64, int64) (bool, error) {
		approvalsRead++
		return false, nil
	})
	for i := range 5 {
		e.post(t, gotgbot.Message{Text: fmt.Sprintf("an ordinary message number %d of the day", i)}, false)
	}
	e.post(t, gotgbot.Message{Text: "ok"}, false)
	if sets != 5 || marks != 0 || approvalsRead != 0 {
		t.Errorf("cached reads = %d, fresh reads = %d, approvals = %d, want 5, 0 and 0", sets, marks, approvalsRead)
	}
}
