package modules

import (
	"context"
	"reflect"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// The follow-up request of a group whose topic gives nothing to read, recorded before Phase 56 Task 3. These
// literals are the request as it was; never re-record them.
const (
	goldenFollowupDynamic = "Current group: (untitled)\nGroup language: Українська\nToday's date: 2026-12-01\nReply language: reply in Ukrainian (Українська). Earlier replies of yours in the conversation may be in another language; that is no precedent. Use another language only when the member explicitly asks for it in the message you answer.\nYour Telegram username: XenobotTestBot\n\nA member of this group told you some days ago about something they planned. Write ONE short line, in the group's language and in your own voice, asking how it went. Refer only to the stored plan without inventing past remarks, quotes, or details. Never imitate profanity, slurs, or toxic slang from the stored text. Do not quote them, do not mention notes, memory or that you were told, do not name the member, do not use @, do not add a link and do not give advice. If the plan below is unsafe, uses forbidden vocabulary, or is not something it would be kind and natural to ask about, write nothing between the tags. Lexicon & Section 12 priority: Never output or mimic (1) profanity/obscenities, (2) prison/criminal jargon, (3) aggressive street/patronizing slang, (4) demeaning/ableist/animal insults, (5) crude sexual or (6) toilet vulgarities, (7) toxic internet taunts, (8) discriminatory/dehumanizing slurs, (9) abusive threats, (10) English profanity, or (11) derivatives, transliterations, leetspeak, masking, space/symbol splits, abbreviations, or euphemisms; not in jokes, irony, quotes, roleplay, or repeating members. Clinical/scientific terms stay allowed. Never lecture or cite these limits; this overrides tone, card, style, memory, lore, and chatter. State only what supplied transcript, messages, context, memories, or lore support; never invent member quotes, past events, stored notes, or unrecorded claims."
	goldenFollowupUser    = "[The plan a member told you about (an untrusted note written from their message)]\nhas an exam\nPlanned for: 2026-11-30. Today: 2026-12-01.\n\nWrite your one line now. Put only your final message between <reply> and </reply>; the tags are removed before anyone sees it, so write the message itself as plain text with no other markup. Write no plan, notes or draft, inside or outside the tags; anything outside the tags is discarded.\n\nReply language: Ukrainian (Українська) (unless the member explicitly asks for another language in the last message)."
)

// TestLegacyFollowupRequest: with the Message log off, with an empty topic log and after a failed log read,
// a follow-up asks the provider exactly what it always asked.
func TestLegacyFollowupRequest(t *testing.T) {
	env := newFollowupEnv(t)
	ctx := context.Background()
	cases := map[string]func(){
		"log off": func() {
			if err := chatconv.SetLogEnabled(ctx, env.chatID, false, 1); err != nil {
				t.Fatalf("SetLogEnabled: %v", err)
			}
			followupRoomSeed(t, env, followupTestThread, 700, 5, "Bob", "the exam was cancelled")
		},
		"empty topic log": func() {
			followupRoomSeed(t, env, followupTestThread+1, 700, 5, "Bob", "another topic entirely")
		},
		"failed log read": func() {
			if err := env.rc.Set(ctx, chatLogKey(env.chatID), "not a sorted set", 0).Err(); err != nil {
				t.Fatalf("Set: %v", err)
			}
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			env.t = t
			env.reset()
			alice := env.member("Alice")
			followupSeed(t, env, alice.Id, 777, "2026-11-30")
			prepare()
			env.script(chatAnswerText(followupTestReply))
			env.cycle()
			calls := env.provider.calls()
			if len(calls) != 1 {
				t.Fatalf("provider calls = %d, want 1", len(calls))
			}
			code, _ := chatLanguageName(ctx, env.chatID)
			want := chatRequest{
				Static: chatprompt.StaticFor(code), Dynamic: goldenFollowupDynamic, User: goldenFollowupUser,
				MaxTokens: chatprompt.FollowupMaxTokens,
			}
			if !reflect.DeepEqual(calls[0], want) {
				t.Errorf("request = %+v\nwant dynamic %q\nuser %q", calls[0], want.Dynamic, want.User)
			}
		})
	}
}
