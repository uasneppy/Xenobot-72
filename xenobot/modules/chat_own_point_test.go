//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
)

// A morning line that carried a point is kept with where the point came from, so it leaves with them.
func TestOwnPointLineLeavesWithItsSources(t *testing.T) {
	env := newShowsUpDayEnv(t)
	ownSendDate(env.chatEnv)
	env.ritualMemory()
	olena, taras := uniqueLinkOwnerID(), uniqueLinkOwnerID()
	env.day(1, "", daymem.Point{
		Text: "Olena is repainting the kitchen", Fit: true,
		About: []int64{olena}, Sources: []int64{taras}, Messages: []int64{500},
	})
	env.provider.script(chatAnswerText("Did the kitchen get painted, Olena?"))
	env.cycle()
	ctx := context.Background()
	words, err := chatOwnWords(ctx, env.rc, env.chatID, 0)
	if err != nil || len(words) != 1 {
		t.Fatalf("own words = %+v, %v", words, err)
	}
	line := words[0]
	if !slices.Equal(line.From, []int64{500}) || !slices.Contains(line.About, olena) || !slices.Contains(line.About, taras) {
		t.Fatalf("the line does not know its sources: %+v", line)
	}
	for why, remove := range map[string]func() (int64, error){
		"its message removed": func() (int64, error) { return chatDaysForgetMessages(ctx, env.chatID, 500) },
		"the person forgot":   func() (int64, error) { return chatDaysForgetMember(ctx, env.chatID, olena) },
		"the source forgot":   func() (int64, error) { return chatDaysForgetMember(ctx, env.chatID, taras) },
	} {
		chatKeepOwnWord(ctx, env.rc, env.chatID, line)
		if _, err := remove(); err != nil {
			t.Fatalf("%s: %v", why, err)
		}
		if left, err := chatOwnWords(ctx, env.rc, env.chatID, 0); err != nil || len(left) != 0 {
			t.Errorf("%s: the line stayed: %+v, %v", why, left, err)
		}
	}
}

// Marks, opt-outs and the day writer all see where a line's point came from.
func TestOwnLineMarksOfItsSources(t *testing.T) {
	env := newShowsUpDayEnv(t)
	ctx := context.Background()
	olena := uniqueLinkOwnerID()
	chatKeepOwnWord(ctx, env.rc, env.chatID, chatOwnWord{
		MessageID: 41, At: time.Now().Unix(), Text: "Did the kitchen get painted?",
		About: []int64{olena}, From: []int64{500},
	})
	words, err := chatOwnWords(ctx, env.rc, env.chatID, 0)
	if err != nil || len(words) != 1 {
		t.Fatalf("own words = %+v, %v", words, err)
	}
	job := &dayJob{chatID: env.chatID, client: env.rc, loc: env.loc}
	read := func() (said []string, shown []chatOwnWord) {
		t.Helper()
		opted, err := daymem.OptedOut(ctx, env.chatID)
		if err != nil {
			t.Fatal(err)
		}
		in := dayInput{date: dayDateOf(time.Now(), env.loc), last: true}
		shown, _, _, ok := job.ownLines(ctx, in, opted)
		if !ok {
			t.Fatal("ownLines failed")
		}
		return showsUpDayOwnLines(ctx, env.rc, env.chatID, 0), shown
	}
	if said, shown := read(); len(said) != 1 || len(shown) != 1 {
		t.Fatalf("an untouched line: %v / %v", said, shown)
	}
	r := job.request(ctx, dayDateOf(time.Now(), env.loc), nil, nil, words, nil)
	if len(r.lines) != 1 || !slices.Contains(r.lines[0].sources, olena) || !slices.Contains(r.lines[0].messages, int64(500)) {
		t.Errorf("the writer's item lacks the line's sources: %+v", r.lines)
	}
	for why, mark := range map[string]func(){
		"opted out": func() {
			if err := daymem.SetOptOut(ctx, env.chatID, olena, true); err != nil {
				t.Fatal(err)
			}
		},
		"message forgotten": func() {
			if err := env.rc.Set(ctx, chatAIForgetKey(env.chatID, 500), "1", time.Hour).Err(); err != nil {
				t.Fatal(err)
			}
		},
		"person forgotten": func() {
			if err := env.rc.Set(ctx, chatForgetKey(env.chatID, olena), time.Now().Unix(), time.Hour).Err(); err != nil {
				t.Fatal(err)
			}
		},
	} {
		mark()
		if said, shown := read(); len(said) != 0 || len(shown) != 0 {
			t.Errorf("%s: the line is still shown: %v / %v", why, said, shown)
		}
		if err := daymem.SetOptOut(ctx, env.chatID, olena, false); err != nil {
			t.Fatal(err)
		}
		env.rc.Del(ctx, chatAIForgetKey(env.chatID, 500), chatForgetKey(env.chatID, olena))
	}
}

// Both lines of a group plan leave with the plan's messages and members, and reply to nothing.
func TestOwnPlanLineSources(t *testing.T) {
	env := newPlanLines(t)
	env.seed()
	env.provider.script(chatAnswerText("<reply>Game night is coming.</reply>"))
	env.cycle()
	words, err := chatOwnWords(context.Background(), env.rc, env.chatID, 0)
	if err != nil || len(words) != 1 {
		t.Fatalf("own words = %+v, %v", words, err)
	}
	w := words[0]
	if !slices.Equal(w.From, []int64{100, 101}) || !slices.Contains(w.About, env.olena) ||
		!slices.Contains(w.About, env.taras) || len(w.ReplyTo) != 0 {
		t.Errorf("line = %+v", w)
	}
}

// A mark set while the provider was thinking stops the line although the point is still stored.
func TestRitualDayPointMarkedDuringCall(t *testing.T) {
	for name, mark := range map[string]func(*showsUpDayEnv, context.Context) error{
		"forgotten": func(e *showsUpDayEnv, ctx context.Context) error {
			return e.rc.ZAdd(ctx, chatForgotSetKey(e.chatID), redis.Z{Score: float64(time.Now().Unix()), Member: 5}).Err()
		},
		"opted out": func(e *showsUpDayEnv, ctx context.Context) error { return daymem.SetOptOut(ctx, e.chatID, 5, true) },
		"/aiforget": func(e *showsUpDayEnv, ctx context.Context) error {
			return e.rc.Set(ctx, chatAIForgetKey(e.chatID, 77), "1", time.Hour).Err()
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newShowsUpDayEnv(t)
			env.ritualMemory()
			env.day(1, "", daymem.Point{Text: "Max sold the car", Fit: true, About: []int64{5}, Messages: []int64{77}})
			env.provider.script(func(ctx context.Context, _ chatRequest) (chatAnswer, error) {
				return chatAnswer{Text: "Morning. Did the car sell, Max?"}, mark(env, ctx)
			})
			env.cycle()
			if lines := env.lines(); len(env.provider.calls()) != 1 || len(lines) != 0 {
				t.Fatalf("lines = %+v", lines)
			}
		})
	}
}

// A send with an unknown outcome may have arrived, so its point stays used.
func TestRitualDayPointUnknownSend(t *testing.T) {
	env := newShowsUpDayEnv(t)
	env.ritualMemory()
	env.day(1, "", daymem.Point{Text: "The choir sings on Friday", Fit: true})
	env.client.mu.Lock()
	env.client.errors["sendMessage"] = errors.New("connection reset")
	env.client.mu.Unlock()
	env.cycle()
	if len(env.provider.calls()) != 1 || !env.offered("The choir sings on Friday") {
		t.Fatal("the point of a line that may have arrived was given back")
	}
}
