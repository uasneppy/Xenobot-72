//go:build testtools

package modules

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func newChatCaptionEnv(t *testing.T) *chatEnv {
	t.Helper()
	env := newChatEnv(t)
	chatLogTurnOn(t, env)
	if err := chatconv.SetCaptionsEnabled(context.Background(), env.chatID, true, 1); err != nil {
		t.Fatalf("SetCaptionsEnabled: %v", err)
	}
	chatSwap(t, &chatCaptionChatBudget, chatCaptionChatBudget)
	chatSwap(t, &chatCaptionGlobalBudget, chatCaptionGlobalBudget)
	chatSwap(t, &chatCaptionConvFresh, chatCaptionConvFresh)
	chatSwap(t, &chatCaptionDownload, chatCaptionDownload)
	return env
}

func chatCaptionStubDownload(t *testing.T) {
	t.Helper()
	chatSwap(t, &chatCaptionDownload, func(ctx context.Context, b *gotgbot.Bot, chatID, userID int64, provider string, refs []chatMediaRef) chatDownloadedMedia {
		return chatDownloadedMedia{Attachments: []chatAttachment{{MIMEType: "image/jpeg", Data: []byte("fake-jpeg")}}}
	})
}

func chatCaptionTaskFor(env *chatEnv, messageID int64) chatCaptionTask {
	return chatCaptionTask{
		bot: env.bot, chatID: env.chatID, userID: 7, messageID: messageID,
		provider: chatconv.ProviderAnthropic,
		ref:      chatMediaRef{FileID: "f", Kind: chatMediaImage},
		kind:     "the attached photo",
	}
}

func chatCaptionSeed(t *testing.T, env *chatEnv, id int64, media string) {
	t.Helper()
	if err := chatLogRecord(env.rc, env.chatID, chatLogEntry{
		MessageID: id, UserID: 7, Name: "Alice", Media: media, At: time.Now().Unix(),
	}); err != nil {
		t.Fatalf("seed log entry: %v", err)
	}
}

func chatCaptionMedia(t *testing.T, env *chatEnv, id int64) string {
	t.Helper()
	entry, found, err := chatLogEntryAt(context.Background(), env.rc, env.chatID, id)
	if err != nil {
		t.Fatalf("chatLogEntryAt: %v", err)
	}
	if !found {
		t.Fatalf("log entry %d missing", id)
	}
	return entry.Media
}

func TestChatCaptionRef(t *testing.T) {
	photo := []gotgbot.PhotoSize{{FileId: "f", FileUniqueId: "u", Width: 90, Height: 90, FileSize: 100}}
	cases := []struct {
		name string
		msg  *gotgbot.Message
		want bool
		kind string
	}{
		{"photo", &gotgbot.Message{Photo: photo}, true, "the attached photo"},
		{"spoiler photo", &gotgbot.Message{Photo: photo, HasMediaSpoiler: true}, false, ""},
		{"spoiler video cover", &gotgbot.Message{HasMediaSpoiler: true, Video: &gotgbot.Video{
			Cover: []gotgbot.PhotoSize{{FileId: "c", FileSize: 10}},
		}}, false, ""},
		{"static sticker", &gotgbot.Message{Sticker: &gotgbot.Sticker{FileId: "s", FileSize: 100}}, true, "the attached sticker"},
		{"animated sticker frame", &gotgbot.Message{Sticker: &gotgbot.Sticker{
			FileId: "s", IsAnimated: true, Thumbnail: &gotgbot.PhotoSize{FileId: "t", FileSize: 10},
		}}, true, "one still frame of an animated sticker"},
		{"animation", &gotgbot.Message{Animation: &gotgbot.Animation{
			Thumbnail: &gotgbot.PhotoSize{FileId: "t", FileSize: 10},
		}}, true, "one still frame of a GIF"},
		{"video cover", &gotgbot.Message{Video: &gotgbot.Video{
			Cover: []gotgbot.PhotoSize{{FileId: "c", FileSize: 10}},
		}}, true, "one still frame of a video"},
		{"moving document frame", &gotgbot.Message{Document: &gotgbot.Document{
			FileId: "d", FileName: "clip.gif", MimeType: "image/gif", FileSize: 10,
			Thumbnail: &gotgbot.PhotoSize{FileId: "t", FileSize: 10},
		}}, true, "one still frame of a GIF"},
		{"image document", &gotgbot.Message{Document: &gotgbot.Document{
			FileId: "d", FileName: "x.png", MimeType: "image/png", FileSize: 10,
		}}, false, ""},
		{"pdf document", &gotgbot.Message{Document: &gotgbot.Document{
			FileId: "d", FileName: "x.pdf", MimeType: "application/pdf", FileSize: 10,
		}}, false, ""},
		{"voice", &gotgbot.Message{Voice: &gotgbot.Voice{FileId: "v", FileSize: 10}}, false, ""},
		{"audio file", &gotgbot.Message{Audio: &gotgbot.Audio{FileId: "a", FileSize: 10}}, false, ""},
		{"plain text", &gotgbot.Message{Text: "hello"}, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref, kind, ok := chatCaptionRef(tc.msg)
			if ok != tc.want {
				t.Fatalf("ok = %v, want %v (ref %+v)", ok, tc.want, ref)
			}
			if tc.want && kind != tc.kind {
				t.Errorf("kind = %q, want %q", kind, tc.kind)
			}
		})
	}
}

func TestChatCaptionLane(t *testing.T) {
	t.Run("an answer made without the picture is not stored", func(t *testing.T) {
		env := newChatCaptionEnv(t)
		chatCaptionStubDownload(t)
		chatCaptionSeed(t, env, 50, "[photo]")
		env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
			return chatAnswer{Text: `{"caption": "a cat on a mat"}`, TextOnly: true}, nil
		})
		chatCaptionProcessTask(chatCaptionTaskFor(env, 50))
		if got := chatCaptionMedia(t, env, 50); got != "[photo]" {
			t.Fatalf("media = %q, want the bare tag", got)
		}
	})

	t.Run("happy path rewrites the tag", func(t *testing.T) {
		env := newChatCaptionEnv(t)
		chatCaptionStubDownload(t)
		chatCaptionSeed(t, env, 50, "[photo]")
		env.provider.script(chatAnswerText(`{"caption": "a cat on a mat"}`))
		chatCaptionProcessTask(chatCaptionTaskFor(env, 50))
		if got := chatCaptionMedia(t, env, 50); got != "[photo: a cat on a mat]" {
			t.Fatalf("media = %q, want the rewritten tag", got)
		}
		reqs := env.provider.calls()
		if len(reqs) != 1 || len(reqs[0].Attachments) != 1 || !strings.Contains(reqs[0].User, "the attached photo") {
			t.Fatalf("provider calls = %+v", reqs)
		}
	})

	t.Run("provider error and refusal leave the tag", func(t *testing.T) {
		env := newChatCaptionEnv(t)
		chatCaptionStubDownload(t)
		chatCaptionSeed(t, env, 50, "[photo]")
		env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
			return chatAnswer{}, errors.New("provider down")
		})
		chatCaptionProcessTask(chatCaptionTaskFor(env, 50))
		if got := chatCaptionMedia(t, env, 50); got != "[photo]" {
			t.Fatalf("after error media = %q", got)
		}
		env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
			return chatAnswer{Outcome: chatRefused}, nil
		})
		chatCaptionProcessTask(chatCaptionTaskFor(env, 50))
		if got := chatCaptionMedia(t, env, 50); got != "[photo]" {
			t.Fatalf("after refusal media = %q", got)
		}
	})

	t.Run("an overlong description is refused", func(t *testing.T) {
		env := newChatCaptionEnv(t)
		chatCaptionStubDownload(t)
		chatCaptionSeed(t, env, 50, "[photo]")
		env.provider.script(chatAnswerText(`{"caption": "` + strings.Repeat("word ", 21) + `"}`))
		chatCaptionProcessTask(chatCaptionTaskFor(env, 50))
		if got := chatCaptionMedia(t, env, 50); got != "[photo]" {
			t.Fatalf("media = %q, want unchanged", got)
		}
	})

	t.Run("a message that left the ring is not reinserted", func(t *testing.T) {
		env := newChatCaptionEnv(t)
		chatCaptionStubDownload(t)
		env.provider.script(chatAnswerText(`{"caption": "a cat on a mat"}`))
		chatCaptionProcessTask(chatCaptionTaskFor(env, 50))
		if _, found, err := chatLogEntryAt(context.Background(), env.rc, env.chatID, 50); err != nil || found {
			t.Fatalf("entry reinserted: found=%v err=%v", found, err)
		}
	})

	t.Run("an already-captioned tag is left alone", func(t *testing.T) {
		env := newChatCaptionEnv(t)
		chatCaptionStubDownload(t)
		chatCaptionSeed(t, env, 50, "[photo: an old description]")
		env.provider.script(chatAnswerText(`{"caption": "a new description here"}`))
		chatCaptionProcessTask(chatCaptionTaskFor(env, 50))
		if got := chatCaptionMedia(t, env, 50); got != "[photo: an old description]" {
			t.Fatalf("media = %q, want the old description kept", got)
		}
	})

	t.Run("the budget refuses the next caption in the hour", func(t *testing.T) {
		env := newChatCaptionEnv(t)
		chatCaptionStubDownload(t)
		chatSwap(t, &chatCaptionChatBudget, int64(1))
		chatCaptionSeed(t, env, 50, "[photo]")
		chatCaptionSeed(t, env, 51, "[photo]")
		env.provider.script(chatAnswerText(`{"caption": "a cat on a mat"}`))
		chatCaptionProcessTask(chatCaptionTaskFor(env, 50))
		chatCaptionProcessTask(chatCaptionTaskFor(env, 51))
		if got := chatCaptionMedia(t, env, 50); got != "[photo: a cat on a mat]" {
			t.Fatalf("first media = %q", got)
		}
		if got := chatCaptionMedia(t, env, 51); got != "[photo]" {
			t.Fatalf("second media = %q, want unchanged (capped)", got)
		}
	})
}

func TestChatCaptionTrigger(t *testing.T) {
	settings := chatconv.Settings{Enabled: true, LogEnabled: true, CaptionsEnabled: true, Provider: chatconv.ProviderAnthropic}
	photoMsg := func(id int64, album string) *gotgbot.Message {
		return &gotgbot.Message{
			MessageId: id, MediaGroupId: album,
			Photo: []gotgbot.PhotoSize{{FileId: "f", FileUniqueId: "u", Width: 90, Height: 90, FileSize: 100}},
		}
	}
	entryOf := func(id int64) chatLogEntry {
		return chatLogEntry{MessageID: id, UserID: 7, Name: "Alice", Media: "[photo]", At: time.Now().Unix()}
	}

	t.Run("a photo is offered, switch off is not", func(t *testing.T) {
		env := newChatCaptionEnv(t)
		var offers []chatCaptionTask
		chatSwap(t, &chatCaptionOffer, func(task chatCaptionTask) bool {
			offers = append(offers, task)
			return true
		})
		chatCaptionAfterLog(nil, env.bot, env.chatID, photoMsg(60, ""), entryOf(60), settings, env.rc)
		if len(offers) != 1 || offers[0].messageID != 60 || offers[0].kind != "the attached photo" {
			t.Fatalf("offers = %+v", offers)
		}
		offers = nil
		off := settings
		off.CaptionsEnabled = false
		chatCaptionAfterLog(nil, env.bot, env.chatID, photoMsg(61, ""), entryOf(61), off, env.rc)
		if len(offers) != 0 {
			t.Fatalf("switch off offered %+v", offers)
		}
	})

	t.Run("a staff group offers nothing", func(t *testing.T) {
		env := newChatCaptionEnv(t)
		var offers []chatCaptionTask
		chatSwap(t, &chatCaptionOffer, func(task chatCaptionTask) bool {
			offers = append(offers, task)
			return true
		})
		chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{ChatID: env.chatID} })
		chatCaptionAfterLog(nil, env.bot, env.chatID, photoMsg(60, ""), entryOf(60), settings, env.rc)
		if len(offers) != 0 {
			t.Fatalf("staff group offered %+v", offers)
		}
	})

	t.Run("an album offers its first item only", func(t *testing.T) {
		env := newChatCaptionEnv(t)
		var offers []chatCaptionTask
		chatSwap(t, &chatCaptionOffer, func(task chatCaptionTask) bool {
			offers = append(offers, task)
			return true
		})
		chatCaptionAfterLog(nil, env.bot, env.chatID, photoMsg(60, "777"), entryOf(60), settings, env.rc)
		chatCaptionAfterLog(nil, env.bot, env.chatID, photoMsg(61, "777"), entryOf(61), settings, env.rc)
		if len(offers) != 1 || offers[0].messageID != 60 {
			t.Fatalf("album offers = %+v, want only the first item", offers)
		}
	})

	t.Run("an edited photo message offers nothing new", func(t *testing.T) {
		env := newChatCaptionEnv(t)
		var offers []chatCaptionTask
		chatSwap(t, &chatCaptionOffer, func(task chatCaptionTask) bool {
			offers = append(offers, task)
			return true
		})
		alice := env.member("Alice")
		msg := env.message(alice, "")
		msg.Caption = "the cat"
		msg.Photo = []gotgbot.PhotoSize{{FileId: "f", FileUniqueId: "u", Width: 90, Height: 90, FileSize: 100}}
		env.deliver(msg)
		if len(offers) != 1 {
			t.Fatalf("new photo offers = %d, want 1", len(offers))
		}
		edited := env.message(alice, "")
		edited.MessageId = msg.MessageId
		edited.Caption = "the dog instead"
		edited.Photo = msg.Photo
		env.deliverEdit(edited)
		if len(offers) != 1 {
			t.Fatalf("offers after edit = %d, want still 1", len(offers))
		}
	})
}

func TestShutdownEndsChatCaption(t *testing.T) {
	env := newChatCaptionEnv(t)
	chatSwap(t, &chatStopWait, 2*time.Second)
	chatCaptionStubDownload(t)
	chatCaptionSeed(t, env, 50, "[photo]")
	started := make(chan struct{})
	env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
		close(started)
		<-ctx.Done()
		return chatAnswer{}, ctx.Err()
	})
	restoreChatPool(t)
	if !chatCaptionEnqueue(chatCaptionTaskFor(env, 50)) {
		t.Fatal("caption job was not queued")
	}
	<-started
	if !StopChat() {
		t.Fatal("StopChat timed out")
	}
	if got := chatCaptionMedia(t, env, 50); got != "[photo]" {
		t.Fatalf("cut-off caption job rewrote the tag: %q", got)
	}
	shed := chatCaptionShedCount.Load()
	if chatCaptionEnqueue(chatCaptionTaskFor(env, 50)) {
		t.Error("caption job queued while draining")
	}
	if chatCaptionShedCount.Load() != shed+1 {
		t.Error("late caption offer not counted as shed")
	}
}
