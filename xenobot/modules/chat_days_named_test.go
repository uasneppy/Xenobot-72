//go:build testtools

package modules

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/daymem"
	"github.com/uasneppy/Xenobot-72/xenobot/db/groupplan"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
)

// Ruling R64: removing a member also removes what names them, linked to them or not.
func TestDayForgetNamed(t *testing.T) {
	env := newChatDaysEnv(t)
	ctx := context.Background()
	ids := monthUsers(t, "Olena Kovalenko", "Taras", "Olena", "Will")
	olena, taras, namesake, will := ids[0], ids[1], ids[2], ids[3]
	env.say(olena, "Lena", "morning", env.at(2, 9))
	env.seed(env.date(2),
		daymem.Point{Text: "Olena crashed her car", About: []int64{taras}, Sources: []int64{taras}},
		daymem.Point{Text: "Olena baked a cake", About: []int64{namesake}},
		daymem.Point{Text: "Lena won the race"},
		daymem.Point{Text: "We will see about the party"},
		daymem.Point{Text: "Then Will left early"},
		daymem.Point{Text: "Nothing about anybody"},
	)
	if err := db.DB.Model(&models.ChatDay{}).Where("chat_id = ?", env.chatID).Update("mood", "heavy for Olena").Error; err != nil {
		t.Fatal(err)
	}
	for _, w := range []chatOwnWord{
		{MessageID: 9001, AnsweredID: taras, Text: "So Olena crashed her car, huh"},
		{MessageID: 9002, AnsweredID: taras, Text: "Sleep well"},
	} {
		w.At = time.Now().Unix()
		chatKeepOwnWord(ctx, env.rc, env.chatID, w)
	}
	if n, err := memoriesDaysCount(ctx, env.chatID, olena); err != nil || n != 2 {
		t.Errorf("count = %d %v, want the two points that name them", n, err)
	}

	// The command takes the member's lines out of the log first, so the log's name is read before that.
	msg := env.message(&gotgbot.User{Id: olena, FirstName: "Lena"}, "/forgetme")
	msg.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: int64(len("/forgetme"))}}
	env.deliver(msg)

	want := []string{"Nothing about anybody", "Olena baked a cake", "Then Will left early", "We will see about the party"}
	if got := dayPointsOf(t, env.chatID); !slices.Equal(got, want) {
		t.Errorf("points = %q, want %q", got, want)
	}
	if mood := env.stored()[0].Mood; mood != "" {
		t.Errorf("mood = %q", mood)
	}
	words, err := chatOwnWords(ctx, env.rc, env.chatID, 0)
	if err != nil || len(words) != 1 || words[0].MessageID != 9002 {
		t.Errorf("own words = %+v %v", words, err)
	}

	// A common word names somebody only where Mentioned says so.
	if _, err := chatDaysForgetMember(ctx, env.chatID, will); err != nil {
		t.Fatalf("forget: %v", err)
	}
	want = []string{"Nothing about anybody", "Olena baked a cake", "We will see about the party"}
	if got := dayPointsOf(t, env.chatID); !slices.Equal(got, want) {
		t.Errorf("points = %q, want %q", got, want)
	}
}

func TestDayForgetNamedIsQuick(t *testing.T) {
	env := newChatDaysEnv(t)
	ids := monthUsers(t, "Olena Kovalenko", "Olena Shevchuk")
	day := models.ChatDay{ChatID: env.chatID, Kind: models.ChatDayDay, Day: env.date(2), Days: 1}
	if err := db.DB.Create(&day).Error; err != nil {
		t.Fatal(err)
	}
	points := make([]models.ChatDayPoint, 1000)
	for i := range points {
		points[i] = models.ChatDayPoint{ChatID: env.chatID, DayID: day.ID, Pos: i, Text: "Olena told everybody about the garden " + strconv.Itoa(i)}
	}
	if err := db.DB.CreateInBatches(points, 100).Error; err != nil {
		t.Fatal(err)
	}
	links := make([]models.ChatDayLink, 500)
	for i := range links {
		links[i] = models.ChatDayLink{ChatID: env.chatID, PointID: points[i].ID, Kind: models.ChatDayLinkAbout, Ref: ids[1]}
	}
	if err := db.DB.CreateInBatches(links, 100).Error; err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	removed, err := chatDaysForgetMember(context.Background(), env.chatID, ids[0])
	took := time.Since(start)
	if err != nil || removed != 500 || took > 2*time.Second {
		t.Errorf("removed %d %v in %v", removed, err, took)
	}
	t.Logf("a thousand points took %v", took)
}

// A note merged into a point without being cited still gives it its links; a raw message does not.
func TestDayCloseMergedNotes(t *testing.T) {
	env := newChatDaysEnv(t)
	ctx := context.Background()
	alice, bob, carol := uniqueLinkOwnerID(), uniqueLinkOwnerID(), uniqueLinkOwnerID()
	date := env.date(1)
	basis, err := daymem.BasisOf(ctx, env.chatID, date)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := daymem.AddNotes(ctx, env.chatID, date, basis, 0, 20, []daymem.Point{
		{Text: "The fence broke in the storm", About: []int64{alice}, Sources: []int64{alice}},
		{Text: "More talk about the broken fence", About: []int64{bob}, Sources: []int64{bob}},
	}); !ok || err != nil {
		t.Fatalf("AddNotes: %v %v", ok, err)
	}
	env.say(carol, "Carol", "that fence again", env.at(1, 12))
	env.provider.script(chatAnswerText(`{"points":[{"text":"A storm broke the fence","people":[],"lines":[1],"own":false,"fit":true}],"mood":""}`))
	env.run(chatDaysClose, date)

	days := env.stored()
	if len(days) != 1 || len(days[0].Points) != 1 {
		t.Fatalf("stored %v", env.kinds())
	}
	if p := days[0].Points[0]; !slices.Contains(p.Sources, bob) || slices.Contains(p.Sources, carol) {
		t.Fatalf("point = %+v", p)
	}
	if _, err := chatDaysForgetMember(ctx, env.chatID, bob); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if got := dayPointsOf(t, env.chatID); len(got) != 0 {
		t.Errorf("after /forgetme: %q", got)
	}
}

// A leave whose delete failed is run again by the chat's next day task.
func TestLeaveRetriesDays(t *testing.T) {
	env := newChatDaysEnv(t)
	alice := uniqueLinkOwnerID()
	env.seed(env.date(2), daymem.Point{Text: "about them", About: []int64{alice}})
	if err := groupplan.Sync(context.Background(), env.chatID, []groupplan.Plan{{
		ChatID: env.chatID, What: "they go", Date: "2030-01-02", Sources: []int64{alice}, MadeAt: time.Now(),
		Next: models.ChatPlanBefore, DueAt: time.Now().Add(48 * time.Hour),
	}}); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	t.Cleanup(func() { _ = groupplan.DeleteChat(context.Background(), env.chatID) })
	real := chatPlansDeleteMember
	chatSwap(t, &chatPlansDeleteMember, func(context.Context, int64, int64) (int64, error) { return 0, errors.New("down") })
	chatForgetMember(context.Background(), env.chatID, alice)
	env.run(chatDaysClose, env.date(1))
	if got := dayPlansOf(t, env.chatID); len(got) != 1 {
		t.Fatalf("plans = %q", got)
	}
	chatPlansDeleteMember = real
	env.run(chatDaysClose, env.date(1))
	if got := dayPlansOf(t, env.chatID); len(got) != 0 {
		t.Errorf("plans = %q after the retry", got)
	}
	if n, err := env.rc.Exists(context.Background(), chatDaysKey(env.chatID, "left")).Result(); err != nil || n != 0 {
		t.Errorf("the leftover set stays: %d %v", n, err)
	}
}

// Only a leaver the bot had something of is kept out by name; /forgetme always is.
func TestLeaveForgotSet(t *testing.T) {
	env := newChatDaysEnv(t)
	ctx := context.Background()
	silent, spoke, asked := uniqueLinkOwnerID(), uniqueLinkOwnerID(), uniqueLinkOwnerID()
	env.say(spoke, "Spoke", "hello", env.at(1, 12))
	noted := uniqueLinkOwnerID()
	env.seed(env.date(2), daymem.Point{Text: "about them", About: []int64{noted}})
	kept := func(id int64) bool {
		return env.rc.ZScore(ctx, chatForgotSetKey(env.chatID), strconv.FormatInt(id, 10)).Err() == nil
	}
	for _, id := range []int64{silent, spoke, noted} {
		chatForgetMember(ctx, env.chatID, id)
	}
	if kept(silent) || !kept(spoke) || !kept(noted) {
		t.Errorf("forgotset: silent %v, spoke %v, noted %v", kept(silent), kept(spoke), kept(noted))
	}
	msg := env.message(&gotgbot.User{Id: asked, FirstName: "Ann"}, "/forgetme")
	msg.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: int64(len("/forgetme"))}}
	env.deliver(msg)
	// A later leave finds nothing left and keeps what /forgetme noted.
	chatForgetMember(ctx, env.chatID, asked)
	if !kept(asked) {
		t.Error("/forgetme is not kept out")
	}
}

// Thousands of kept out names cost little, and their names are read in chunks.
func TestDayKeptOutMany(t *testing.T) {
	ids := make([]int64, 70000)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	if _, err := chatDaysUsers(ids, nil); err != nil {
		t.Fatalf("chatDaysUsers: %v", err)
	}
	kept := dayKeptOut{names: map[int64][]string{}}
	for i := range 5000 {
		kept.names[int64(i+1)] = []string{"Visitor" + strconv.Itoa(i) + " Stranger" + strconv.Itoa(i)}
	}
	start := time.Now()
	kept.index()
	j := &dayJob{}
	refused := 0
	for range 11 {
		if kept.refuses(j, daymem.Point{Text: "The group talked about the garden and the weather all day"}, nil, nil) {
			refused++
		}
	}
	if !kept.refuses(j, daymem.Point{Text: "Then Visitor42 broke the fence"}, []int64{1}, nil) {
		t.Error("a named one is not refused")
	}
	took := time.Since(start)
	if refused != 0 || took > time.Second {
		t.Errorf("refused %d in %v", refused, took)
	}
	t.Logf("5000 names and 12 points took %v", took)
}

// A commenter or somebody whose leave was never seen can still see the count and opt out; nobody else learns
// anything.
func TestMemoriesNotAMember(t *testing.T) {
	env := newMemoriesEnv(t)
	alice, stranger := env.member("Alice"), env.member("Sam")
	memoriesDaySeed(t, env.chatID, alice.Id)
	memoriesSeed(t, env.chatID, alice.Id, "Has two cats")
	env.tg.set(env.chatID, alice.Id, "left")
	env.tg.set(env.chatID, stranger.Id, "left")
	chat := strconv.FormatInt(env.chatID, 10)

	tg := newMemoriesPM(env, alice)
	tg.command()
	tg.wants(chatCanned(t, "memories_btn_optout"))
	for _, b := range memoriesButtonsOf(tg.shown) {
		if fields, ok := memoriesDecode(b.CallbackData); ok && (fields["a"] == memActDelete || fields["a"] == memActAsk) {
			t.Errorf("a button for the notes: %v", fields)
		}
	}
	if strings.Contains(tg.last(), "Has two cats") || strings.Contains(tg.last(), chatCanned(t, "memories_days_forgetme")) {
		t.Errorf("screen:\n%s", tg.last())
	}
	tg.press(map[string]string{"a": memActOptOut, "c": chat, "v": "1"})
	out, err := daymem.OptedOut(context.Background(), env.chatID)
	if err != nil || !out[alice.Id] || len(dayPointsOf(t, env.chatID)) != 0 {
		t.Fatalf("opted out %v %v", out, err)
	}
	// The opt-out alone still opens the group, and takes the wish back.
	tg.press(map[string]string{"a": memActOpen, "c": chat})
	tg.wants(chatCanned(t, "memories_btn_optin"))
	tg.press(map[string]string{"a": memActOptOut, "c": chat, "v": "0"})
	if out, _ := daymem.OptedOut(context.Background(), env.chatID); out[alice.Id] {
		t.Error("the wish was not taken back")
	}

	// Somebody with neither learns nothing.
	other := newMemoriesPM(env, stranger)
	other.command()
	// The empty screen says how to opt out.
	other.wants("/memories")
	other.press(map[string]string{"a": memActOptOut, "c": chat, "v": "1"})
	other.answered(chatCanned(t, "memories_unavailable"))
	other.press(map[string]string{"a": memActOpen, "c": chat})
	other.answered(chatCanned(t, "memories_unavailable"))
	if out, _ := daymem.OptedOut(context.Background(), env.chatID); out[stranger.Id] {
		t.Error("a stranger opted out")
	}
}

// Ruling R66: a leave removes by name only what a member the bot had something of would be named in, so that
// nobody can take points with a name by joining and leaving.
func TestLeaveByNameNeedsSomething(t *testing.T) {
	env := newChatDaysEnv(t)
	ids := monthUsers(t, "Garden", "Olena")
	stranger, olena := ids[0], ids[1]
	env.say(olena, "Olena", "morning", env.at(2, 9))
	env.seed(env.date(2),
		daymem.Point{Text: "We watered the Garden"},
		daymem.Point{Text: "Then Olena crashed her car"},
	)
	chatForgetMember(context.Background(), env.chatID, stranger)
	if got := dayPointsOf(t, env.chatID); len(got) != 2 {
		t.Errorf("after a stranger left: %q", got)
	}
	chatForgetMember(context.Background(), env.chatID, olena)
	if got := dayPointsOf(t, env.chatID); slices.Contains(got, "Then Olena crashed her car") {
		t.Errorf("after a member left: %q", got)
	}
}

// R67: without a proved membership nothing goes by name, so that a kicked member cannot rename themself to
// search the memory by word or delete points of others.
func TestMemoriesKickedNotByName(t *testing.T) {
	env := newMemoriesEnv(t)
	kicked := env.member("Garden")
	if err := user.EnsureUserInDb(kicked.Id, "", "Garden"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DB.Where("user_id = ?", kicked.Id).Delete(&models.User{}).Error })
	memoriesDaySeed(t, env.chatID, kicked.Id)
	var day models.ChatDay
	if err := db.DB.Where("chat_id = ?", env.chatID).First(&day).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.ChatDayPoint{ChatID: env.chatID, DayID: day.ID, Pos: 1, Text: "We watered the Garden"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := daymem.SetOptOut(context.Background(), env.chatID, kicked.Id, true); err != nil {
		t.Fatal(err)
	}
	env.tg.set(env.chatID, kicked.Id, "kicked")

	tg := newMemoriesPM(env, kicked)
	tg.command()
	tg.wants(chatCannedTextWith(0, "memories_days_count", i18n.TranslationParams{"count": 1}))
	tg.press(map[string]string{"a": memActOptOut, "c": strconv.FormatInt(env.chatID, 10), "v": "1"})
	if got := dayPointsOf(t, env.chatID); !slices.Equal(got, []string{"We watered the Garden"}) {
		t.Errorf("points = %q", got)
	}
}

// A leaver of whom only a recall chunk is left is still somebody the bot knew.
func TestLeaveKnownByRecallOnly(t *testing.T) {
	env := newChatDaysEnv(t)
	ctx := context.Background()
	olena := monthUsers(t, "Olena")[0]
	t.Cleanup(func() { _ = recall.DeleteChat(ctx, env.chatID) })
	if _, _, err := recall.Insert(ctx, env.chatID, recall.Chunk{FirstMsgID: 10, LastMsgID: 10, MsgIDs: []int64{10}, UserIDs: []int64{olena}, Text: "Olena: hi"}); err != nil {
		t.Fatal(err)
	}
	env.seed(env.date(2), daymem.Point{Text: "Then Olena crashed her car"})
	chatForgetMember(ctx, env.chatID, olena)
	if got := dayPointsOf(t, env.chatID); len(got) != 0 {
		t.Errorf("points = %q", got)
	}
}

// Outages do not count toward settling a day empty.
func TestDayOutagesThenUnreadable(t *testing.T) {
	env := newChatDaysEnv(t)
	env.say(uniqueLinkOwnerID(), "Alice", "hello", env.at(2, 12))
	env.chatter(12, uniqueLinkOwnerID(), env.at(1, 12))
	for range chatDaysMaxTries + 1 {
		env.provider.script(chatAnswerErr(&claude.HTTPError{Status: 529}))
	}
	env.provider.script(chatAnswerText("nothing readable"))
	for range chatDaysMaxTries + 2 {
		env.run(chatDaysClose, env.date(1))
		env.mr.FastForward(chatDaysSlowWait + time.Second)
	}
	if got := len(env.provider.calls()); got != chatDaysMaxTries+2 {
		t.Fatalf("calls = %d", got)
	}
	if slices.Contains(env.kinds(), "day "+env.date(1)) {
		t.Errorf("settled empty: %v", env.kinds())
	}
}
