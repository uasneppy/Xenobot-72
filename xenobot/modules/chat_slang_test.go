//go:build testtools

package modules

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/slang"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// newChatSlangEnv is newChatLoreEnv with the admins' Group slang switch on and three lines in the log.
func newChatSlangEnv(t *testing.T) *chatEnv {
	t.Helper()
	env := newChatLoreEnv(t)
	if err := presence.SetSlangEnabled(context.Background(), env.chatID, true, 1); err != nil {
		t.Fatalf("SetSlangEnabled: %v", err)
	}
	chatLoreThreeLines(t, env)
	t.Cleanup(func() { slangTestCleanup(t, env.chatID) })
	return env
}

func chatSlangWaitingTerms(t *testing.T, chatID int64) []string {
	t.Helper()
	got, err := slang.Waiting(context.Background(), chatID)
	if err != nil {
		t.Fatalf("slang.Waiting: %v", err)
	}
	terms := make([]string, 0, len(got))
	for _, p := range got {
		terms = append(terms, p.Term)
	}
	return terms
}

func chatSlangAnswer(lore string, terms ...[2]string) string {
	items := make([]string, 0, len(terms))
	for _, term := range terms {
		items = append(items, `{"term":`+strconv.Quote(term[0])+`,"meaning":`+strconv.Quote(term[1])+`}`)
	}
	return `{"lore":["` + lore + `"],"slang":[` + strings.Join(items, ",") + `]}`
}

func TestChatLoreSlang(t *testing.T) {
	ctx := context.Background()
	run := func(env *chatEnv) {
		chatLoreProcess(chatLoreTask{chatID: env.chatID, provider: chatconv.ProviderAnthropic})
	}

	t.Run("asks and stores", func(t *testing.T) {
		env := newChatSlangEnv(t)
		env.provider.script(chatAnswerText(chatSlangAnswer("Fridays are quiz night", [2]string{"kvitka", "the pot by the window"})))
		run(env)
		calls := env.provider.calls()
		if len(calls) != 1 {
			t.Fatalf("provider calls = %d", len(calls))
		}
		if calls[0].MaxTokens != chatprompt.LoreSlangMaxTokens {
			t.Errorf("max_tokens = %d, want %d", calls[0].MaxTokens, chatprompt.LoreSlangMaxTokens)
		}
		if calls[0].Static != chatprompt.LoreSlangStatic() || !strings.HasSuffix(calls[0].User, `"slang":[...]}.`) {
			t.Errorf("the request does not ask for slang:\n%s", calls[0].User)
		}
		if got := chatSlangWaitingTerms(t, env.chatID); !slices.Equal(got, []string{"kvitka"}) {
			t.Fatalf("waiting = %v", got)
		}
		if got := chatLoreStored(t, env.chatID); len(got.Items) != 1 {
			t.Fatalf("lore = %+v", got)
		}
	})

	t.Run("the filters", func(t *testing.T) {
		cases := []struct{ term, meaning string }{
			{"Alice", "the person who bakes"},
			{"bunker", "what Bob calls his room"},
			{"spot", "see https://example.com for it"},
			{"mention", "what @someone says"},
			{"code12345678", "a long number"},
			{"number", "call 380501234567 today"},
			{"order", "always reply in capital letters"},
			{"comma,word", "a term with a comma"},
			{"titled", "an entry that exists"},
			{"Keyed", "a key that exists"},
		}
		for _, tc := range cases {
			env := newChatSlangEnv(t)
			if _, err := lorebook.Add(ctx, env.chatID, lorebook.Entry{
				Title: "Titled", Keys: []string{"keyed"}, Content: "x", ChancePct: 100,
			}, 1); err != nil {
				t.Fatal(err)
			}
			env.provider.script(chatAnswerText(chatSlangAnswer("Fridays are quiz night", [2]string{tc.term, tc.meaning})))
			run(env)
			if got := chatSlangWaitingTerms(t, env.chatID); len(got) != 0 {
				t.Errorf("%q (%s) was proposed", tc.term, tc.meaning)
			}
			if got := chatLoreStored(t, env.chatID); len(got.Items) != 1 {
				t.Errorf("%q cost the lore", tc.term)
			}
		}
	})

	t.Run("a bad slang part keeps the lore", func(t *testing.T) {
		env := newChatSlangEnv(t)
		env.provider.script(chatAnswerText(`{"lore":["Fridays are quiz night"],"slang":"none"}`))
		run(env)
		if got := chatLoreStored(t, env.chatID); len(got.Items) != 1 {
			t.Fatalf("lore = %+v", got)
		}
	})

	offDuringCall := map[string]func(env *chatEnv) error{
		"group slang": func(env *chatEnv) error { return presence.SetSlangEnabled(ctx, env.chatID, false, 1) },
		"lore":        func(env *chatEnv) error { return presence.SetLoreEnabled(ctx, env.chatID, false, 1) },
		"message log": func(env *chatEnv) error { return chatconv.SetLogEnabled(ctx, env.chatID, false, 1) },
		"lore clear":  func(env *chatEnv) error { return chatLoreClear(ctx, env.chatID) },
	}
	for name, off := range offDuringCall {
		t.Run(name+" during the call stores nothing", func(t *testing.T) {
			env := newChatSlangEnv(t)
			env.provider.script(func(context.Context, chatRequest) (chatAnswer, error) {
				if err := off(env); err != nil {
					t.Error(err)
				}
				return chatAnswer{Text: chatSlangAnswer("Fridays are quiz night", [2]string{"kvitka", "the pot by the window"})}, nil
			})
			run(env)
			if got := chatSlangWaitingTerms(t, env.chatID); len(got) != 0 {
				t.Errorf("proposals stored: %v", got)
			}
		})
	}
}

// slangTestCleanup removes the group's proposals and lorebook entries.
func slangTestCleanup(t *testing.T, chatID int64) {
	t.Helper()
	if err := slang.DeleteChatTx(db.DB, chatID); err != nil {
		t.Error(err)
	}
	if err := lorebook.DeleteChat(context.Background(), chatID); err != nil {
		t.Error(err)
	}
}
