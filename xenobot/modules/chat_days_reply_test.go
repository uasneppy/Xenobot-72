//go:build testtools

package modules

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// daysSeed stores one closed day of back days ago.
func daysSeed(t *testing.T, env *chatDaysEnv, back, messages int, mood string, points ...string) {
	t.Helper()
	ctx := context.Background()
	stored := make([]daymem.Point, len(points))
	for i, p := range points {
		stored[i] = daymem.Point{Text: p}
	}
	basis, err := daymem.BasisOf(ctx, env.chatID, env.date(back))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := daymem.Close(ctx, env.chatID, env.date(back), basis, 0, messages, mood, stored); err != nil || !ok {
		t.Fatalf("Close %d days back: ok %v, %v", back, ok, err)
	}
}

func daysNotes(t *testing.T, env *chatDaysEnv, back int, points ...string) {
	t.Helper()
	ctx := context.Background()
	stored := make([]daymem.Point, len(points))
	for i, p := range points {
		stored[i] = daymem.Point{Text: p}
	}
	basis, err := daymem.BasisOf(ctx, env.chatID, env.date(back))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := daymem.AddNotes(ctx, env.chatID, env.date(back), basis, 0, 30, stored); err != nil || !ok {
		t.Fatalf("AddNotes %d days back: ok %v, %v", back, ok, err)
	}
}

func daysDate(t *testing.T, env *chatDaysEnv, back int) time.Time {
	t.Helper()
	date, err := time.Parse(chatDaysDateShape, env.date(back))
	if err != nil {
		t.Fatal(err)
	}
	return date
}

// daysWorld is a chat with a memory: two old days, a quiet one, a deleted one, a day still in notes and
// today's notes.
func daysWorld(t *testing.T) *chatDaysEnv {
	t.Helper()
	env := newChatDaysEnv(t)
	daysSeed(t, env, 40, 50, "", "Тарас приніс фіолетовий гарбуз.")
	daysSeed(t, env, 20, 50, "", "The group planned a picnic by the river.")
	daysSeed(t, env, 6, 3, "")
	daysSeed(t, env, 4, 50, "", "A day that was deleted.")
	ctx := context.Background()
	rows, err := daymem.List(ctx, env.chatID, 0, 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("List: %v, %d", err, len(rows))
	}
	if ok, err := daymem.DeleteDay(ctx, env.chatID, rows[0].ID); err != nil || !ok {
		t.Fatalf("DeleteDay: %v %v", ok, err)
	}
	daysSeed(t, env, 2, 50, "a warm evening", "Olena showed a new bicycle.", "п1зда")
	daysNotes(t, env, 1, "The vote on the logo is still open.")
	today := make([]string, 22)
	for i := range today {
		today[i] = "Note number " + strconv.Itoa(i+1) + " of today."
	}
	daysNotes(t, env, 0, today...)
	return env
}

func TestChatDaysFor(t *testing.T) {
	env := daysWorld(t)
	ctx := context.Background()

	got := chatDaysFor(ctx, env.chatID, chatconv.ProviderAnthropic, "")
	if len(got.Today) != 20 || got.Today[0] != "Note number 3 of today." || got.Today[19] != "Note number 22 of today." {
		t.Errorf("today's notes must be the newest 20, got %d: %q", len(got.Today), got.Today)
	}
	if got.Older != nil {
		t.Errorf("an empty ask looked days up: %+v", got.Older)
	}
	if got.View.Mood != "a warm evening" || got.View.Today != env.today || !got.View.Since.Equal(daysDate(t, env, 40)) {
		t.Errorf("view = %+v", got.View)
	}
	var days []string
	for _, day := range got.View.Days {
		days = append(days, day.Date.Format(chatDaysDateShape)+" "+strconv.FormatBool(day.Quiet)+" "+strconv.FormatBool(day.Open))
	}
	if want := []string{env.date(6) + " true false", env.date(2) + " false false", env.date(1) + " false true"}; !slices.Equal(days, want) {
		t.Errorf("days = %q, want %q", days, want)
	}
	var missing []string
	for _, date := range got.View.Missing {
		missing = append(missing, date.Format(chatDaysDateShape))
	}
	if want := []string{env.date(4)}; !slices.Equal(missing, want) {
		t.Errorf("missing = %q, want %q", missing, want)
	}

	var unwritten []string
	for _, date := range got.View.Unwritten {
		unwritten = append(unwritten, date.Format(chatDaysDateShape))
	}
	if want := []string{env.date(7), env.date(5), env.date(3)}; !slices.Equal(unwritten, want) {
		t.Errorf("unwritten = %q, want %q", unwritten, want)
	}

	// A blocked word never reaches a request.
	for _, day := range got.View.Days {
		if slices.Contains(day.Points, "п1зда") {
			t.Errorf("a blocked point is read: %q", day.Points)
		}
	}
	// With too little time left for the send, nothing is read.
	short, cancel := context.WithTimeout(ctx, chatSendReserve/2)
	defer cancel()
	daysWantNone(t, chatDaysFor(short, env.chatID, chatconv.ProviderAnthropic, "гарбуз"), "with no time to spare")

	older := func(ask string) []string {
		var dates []string
		for _, day := range chatDaysFor(ctx, env.chatID, chatconv.ProviderAnthropic, ask).Older {
			dates = append(dates, day.Date.Format(chatDaysDateShape))
		}
		return dates
	}
	if got := older("what happened on " + daysDate(t, env, 20).Format("02.01.2006") + "?"); !slices.Equal(got, []string{env.date(20)}) {
		t.Errorf("lookup by date = %q", got)
	}
	// The stored point says "гарбуз"; the question declines it.
	if got := older("а що там було з тим гарбузом"); !slices.Equal(got, []string{env.date(40)}) {
		t.Errorf("lookup by a declined word = %q", got)
	}
	// A named date comes before a shared word.
	both := older("гарбуз, " + daysDate(t, env, 20).Format("02.01.2006"))
	if !slices.Equal(both, []string{env.date(20), env.date(40)}) {
		t.Errorf("dates first = %q", both)
	}
	for _, ask := range []string{"привіт, як справи?", "hi, how are you today?"} {
		if got := older(ask); len(got) != 0 {
			t.Errorf("small talk %q found %q", ask, got)
		}
	}

	if err := chatconv.SetDays(ctx, env.chatID, false, chatconv.ProviderAnthropic, 1); err != nil {
		t.Fatal(err)
	}
	daysWantNone(t, chatDaysFor(ctx, env.chatID, chatconv.ProviderAnthropic, "гарбуз"), "with Daily memory off")
	if err := chatconv.SetDays(ctx, env.chatID, true, chatconv.ProviderAnthropic, 1); err != nil {
		t.Fatal(err)
	}
	moved := uniqueModuleChatID()
	t.Cleanup(func() { _ = daymem.DeleteChat(context.Background(), moved) })
	chatDaysMoveChat(env.chatID, moved)
	daysWantNone(t, chatDaysFor(ctx, env.chatID, chatconv.ProviderAnthropic, "гарбуз"), "in the old chat after a move")
	daysWantNone(t, chatDaysFor(ctx, moved, chatconv.ProviderAnthropic, "гарбуз"), "in the new chat after a move")
}

func daysWantNone(t *testing.T, got chatDaysContext, when string) {
	t.Helper()
	if chatprompt.DaysSection(got.View) != "" || got.Today != nil || got.Older != nil {
		t.Errorf("%s the days are still read: %+v", when, got)
	}
}

// daysInOrder fails unless every string is in text, in this order.
func daysInOrder(t *testing.T, text string, parts ...string) {
	t.Helper()
	at := 0
	for _, part := range parts {
		i := strings.Index(text[at:], part)
		if i < 0 {
			t.Errorf("%q is missing or out of order in:\n%s", part, text)
			return
		}
		at += i + len(part)
	}
}

func TestChatRequestDays(t *testing.T) {
	env := daysWorld(t)
	ctx := context.Background()
	alice := env.member("Alice")
	ask := "what happened on " + daysDate(t, env, 20).Format("02.01.2006") + "?"

	// Through the watcher: the question reaches the lookup.
	env.deliver(env.mention(alice, ask))
	calls := env.provider.calls()
	// The notes writer asks the same provider afterwards.
	if len(calls) == 0 {
		t.Fatal("no provider call")
	}
	daysInOrder(t, calls[0].Background, "[Your memory of this group's past days", "Olena showed a new bicycle.", "a warm evening")
	daysInOrder(t, calls[0].User, "[Your notes on earlier today", "Note number 22 of today.",
		"[Older memories of yours", "picnic by the river", ask)

	// All three real adapters keep the order and send no user ID.
	job := chatJob{
		chatID: env.chatID, chatTitle: "Lab", userID: alice.Id, messageID: 99,
		turn:         chatprompt.Turn{Name: "Alice", Text: ask},
		summary:      "SUMMARY-SENTINEL",
		recallChunks: []chatprompt.Recalled{{Text: "RECALL-SENTINEL", At: env.now.AddDate(0, 0, -30)}},
		days:         chatDaysFor(ctx, env.chatID, chatconv.ProviderAnthropic, ask),
	}
	standIn := &chatProviderStandIn{}
	server := httptest.NewServer(http.HandlerFunc(standIn.handler))
	t.Cleanup(server.Close)
	chatSwap(t, &chatAnthropicEndpoint, server.URL)
	chatSwap(t, &chatGeminiEndpoint, server.URL)
	chatSwap(t, &chatFeatherlessEndpoint, server.URL)
	chatSwap(t, &chatProviderHTTP, server.Client())
	cfg := config.AppConfig
	chatSwap(t, &cfg.ChatAnthropicModel, "claude-haiku-5-5")
	chatSwap(t, &cfg.ChatGeminiModel, "gemini-4-hydrogen")
	chatSwap(t, &cfg.ChatFeatherlessModel, "Qwen/Qwen3-32B")
	req := chatBuildRequest(ctx, job, "xeno_bot", nil, chatDownloadedMedia{})
	for _, provider := range []string{chatconv.ProviderAnthropic, chatconv.ProviderGoogle, chatconv.ProviderFeatherless} {
		if _, err := chatProviderFor(provider).converse(ctx, req); err != nil {
			t.Fatalf("%s: %v", provider, err)
		}
	}
	if len(standIn.bodies) != 3 {
		t.Fatalf("bodies = %d, want 3", len(standIn.bodies))
	}
	for _, body := range standIn.bodies {
		daysInOrder(t, body, "[Your memory of this group's past days", "Olena showed", "SUMMARY-SENTINEL",
			"[Your notes on earlier today", "[Older memories of yours", "RECALL-SENTINEL")
		if strings.Contains(body, strconv.FormatInt(alice.Id, 10)) {
			t.Error("a body carries the user ID")
		}
	}

	// Off: the request is the one of a chat that never had a memory. The first line of the user text is the
	// clock.
	if err := chatconv.SetDays(ctx, env.chatID, false, chatconv.ProviderAnthropic, 1); err != nil {
		t.Fatal(err)
	}
	request := func() chatRequest {
		job.days = chatDaysFor(ctx, env.chatID, chatconv.ProviderAnthropic, ask)
		r := chatBuildRequest(ctx, job, "xeno_bot", nil, chatDownloadedMedia{})
		_, r.User, _ = strings.Cut(r.User, "\n")
		return r
	}
	off := request()
	if err := daymem.DeleteChat(ctx, env.chatID); err != nil {
		t.Fatal(err)
	}
	never := request()
	if off.Static != never.Static || off.Dynamic != never.Dynamic || off.User != never.User || off.Background != never.Background {
		t.Errorf("with Daily memory off the request differs:\n%+v\n%+v", off, never)
	}
	if off.Background != chatprompt.SummarySection("SUMMARY-SENTINEL") {
		t.Errorf("Background = %q, want the summary alone", off.Background)
	}
}

func TestChimeRequestDays(t *testing.T) {
	ctx := context.Background()
	env := newChimeEnv(t, presence.ChimeModeSometimes)
	ownDaysOn(t, env.chatID)
	t.Cleanup(func() { _ = daymem.DeleteChat(context.Background(), env.chatID) })
	now := time.Now()
	today := dayDateOf(now, chatClock(ctx, env.chatID))
	for date, seed := range map[string]string{dayShift(today, -20): "An old picnic.", dayShift(today, -2): "Olena showed a new bicycle."} {
		basis, err := daymem.BasisOf(ctx, env.chatID, date)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok, err := daymem.Close(ctx, env.chatID, date, basis, 0, 50, "", []daymem.Point{{Text: seed}}); err != nil || !ok {
			t.Fatalf("Close: %v %v", ok, err)
		}
	}
	basis, err := daymem.BasisOf(ctx, env.chatID, today)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := daymem.AddNotes(ctx, env.chatID, today, basis, 0, 30, []daymem.Point{{Text: "A kettle broke."}}); err != nil || !ok {
		t.Fatalf("AddNotes: %v %v", ok, err)
	}
	job := chatChimeJob{
		bot: env.bot, chatID: env.chatID, chatTitle: "Lab", messageID: 99, kind: chatprompt.ChimeMessage,
		turn: chatprompt.Turn{Name: "Alice", Text: "anyone remember the old picnic?"},
	}
	on := chatChimeRequest(ctx, job, nil, nil)
	daysInOrder(t, on.Background, "[Your memory of this group's past days", "Olena showed a new bicycle.")
	daysInOrder(t, on.User, "[Your notes on earlier today", "A kettle broke.")
	// A chime-in looks nothing up.
	if strings.Contains(on.User+on.Background, "An old picnic.") {
		t.Errorf("a chime-in request holds an older day:\n%s\n%s", on.Background, on.User)
	}

	if err := chatconv.SetDays(ctx, env.chatID, false, chatconv.ProviderAnthropic, 1); err != nil {
		t.Fatal(err)
	}
	off := chatChimeRequest(ctx, job, nil, nil)
	if off.Background != "" || strings.Contains(off.User, "A kettle broke.") || strings.Contains(off.User, "[Your notes") {
		t.Errorf("with Daily memory off a chime-in still sees days:\n%s\n%s", off.Background, off.User)
	}
}

// TestDaysNotInBriefs: only replies and chime-ins put past days into a request. Briefs, /judge, reactions,
// polls and the digest build theirs elsewhere, so no other file may name what carries them.
func TestDaysNotInBriefs(t *testing.T) {
	allowed := map[string]bool{"chat_days_reply.go": true, "chat_run.go": true, "chat_prompt.go": true, "chat_chime.go": true}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || allowed[name] {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, banned := range []string{"chatDaysFor(", "DaysSection(", "TodayNotesSection(", "OlderDaysSection(", "DaysView"} {
			if strings.Contains(string(raw), banned) {
				t.Errorf("%s names %s", name, banned)
			}
		}
	}
}

// TestChatDaysEdges: a memory that started this week lists no missing day before its first one, and a word that
// many points share finds nothing.
func TestChatDaysEdges(t *testing.T) {
	env := newChatDaysEnv(t)
	ctx := context.Background()
	daysSeed(t, env, 3, 50, "", "Olena showed a new bicycle.")
	got := chatDaysFor(ctx, env.chatID, chatconv.ProviderAnthropic, "")
	var missing []string
	for _, date := range got.View.Unwritten {
		missing = append(missing, date.Format(chatDaysDateShape))
	}
	if want := []string{env.date(2), env.date(1)}; !slices.Equal(missing, want) {
		t.Errorf("unwritten = %q, want %q", missing, want)
	}
	for back := 20; back < 24; back++ {
		daysSeed(t, env, back, 50, "", "Another evening of chess.")
	}
	if older := chatDaysFor(ctx, env.chatID, chatconv.ProviderAnthropic, "who plays chess?").Older; len(older) != 0 {
		t.Errorf("a word four days share found %+v", older)
	}
}

func TestChatDaysFeatherlessAndMood(t *testing.T) {
	env := newChatDaysEnv(t)
	ctx := context.Background()
	daysSeed(t, env, 40, 50, "", "Olena showed a new bicycle.")
	daysSeed(t, env, 3, 50, "", "Taras baked a pie.")
	daysSeed(t, env, 2, 50, "a loud evening", "Iryna found a key.")

	got := chatDaysFor(ctx, env.chatID, chatconv.ProviderFeatherless, "")
	if len(got.View.Days) != 1 || !got.View.Days[0].Date.Equal(daysDate(t, env, 2)) || got.View.Mood != "a loud evening" {
		t.Errorf("Featherless view = %+v, want the day 2 back alone and its mood", got.View)
	}
	if len(got.View.Unwritten) != 1 || !got.View.Unwritten[0].Equal(daysDate(t, env, 1)) {
		t.Errorf("Featherless unwritten = %v, want yesterday alone", got.View.Unwritten)
	}
	if older := chatDaysFor(ctx, env.chatID, chatconv.ProviderFeatherless, "who baked a pie?").Older; len(older) != 1 {
		t.Errorf("Featherless older = %+v, want the day 3 back", older)
	}

	// The newest closed day decides the mood, also when it has none.
	daysSeed(t, env, 1, 50, "", "A quiet walk.")
	if mood := chatDaysFor(ctx, env.chatID, chatconv.ProviderAnthropic, "").View.Mood; mood != "" {
		t.Errorf("mood = %q, want none: yesterday closed without one", mood)
	}
}
