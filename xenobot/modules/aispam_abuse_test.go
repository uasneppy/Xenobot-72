//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/adminguard"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
)

const abuseThreatText = "I know where you live, Sam, and I will break your legs"

// abuseEnv is the corrections environment with the abuse alerts on and a provider whose answer a
// test sets.
type abuseEnv struct {
	*correctEnv
	verdict atomic.Pointer[string]
	mu      sync.Mutex
	bodies  []string
	during  func() // run while the provider is asked
}

// abuseAnswer is a provider answer: the spam verdict and, unless choice is "", the abuse one.
func abuseAnswer(deleteProbability float64, choice string, abuseProbability float64) string {
	body := aispamDecisionBody(deleteProbability, "none")
	if choice == "" {
		return body
	}
	return strings.Replace(body, `"answers":{`, fmt.Sprintf(
		`"answers":{"abuse":{"type":"choice","choice":%q,"probabilities":{%q:%v}},`, choice, choice, abuseProbability), 1)
}

func newAbuseEnv(t *testing.T) *abuseEnv {
	t.Helper()
	e := &abuseEnv{correctEnv: newCorrectEnv(t)}
	e.judge(0.05, "threat", 0.95)
	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.bodies = append(e.bodies, string(raw))
		during := e.during
		e.mu.Unlock()
		e.asked.Add(1)
		if during != nil {
			during()
		}
		_, _ = fmt.Fprint(w, *e.verdict.Load())
	})
	if err := aispam.SetAbuseAlerts(context.Background(), e.chat.Id, true); err != nil {
		t.Fatalf("SetAbuseAlerts: %v", err)
	}
	// The admin may delete and restrict.
	e.allow(e.admin, true, true)
	e.allow(e.other, true, true)
	return e
}

// allow sets what a live read says of an administrator.
func (e *abuseEnv) allow(user gotgbot.User, restrict, remove bool) {
	body := strings.Replace(lockdownAdminJSON(user.Id, restrict, false),
		`"can_delete_messages":false`, `"can_delete_messages":`+strconv.FormatBool(remove), 1)
	e.client.mu.Lock()
	defer e.client.mu.Unlock()
	e.client.members[fmt.Sprint(user.Id)] = body
}

func (e *abuseEnv) judge(deleteProbability float64, choice string, abuseProbability float64) {
	body := abuseAnswer(deleteProbability, choice, abuseProbability)
	e.verdict.Store(&body)
}

func (e *abuseEnv) lastBody() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.bodies[len(e.bodies)-1]
}

// alerts are the abuse posts in the log channel.
func (e *abuseEnv) alerts() (out []moduleBotCall) {
	for _, call := range e.callsTo("sendMessage", e.channel) {
		if strings.Contains(fmt.Sprint(call.Params["text"]), "#ABUSE_ALERT") {
			out = append(out, call)
		}
	}
	return out
}

func (e *abuseEnv) say(t *testing.T, text string) int64 {
	t.Helper()
	return e.post(t, gotgbot.Message{Text: text}, false)
}

// alert posts a threat and returns its record and the post.
func (e *abuseEnv) alert(t *testing.T) (models.ChatModRecord, moduleBotCall) {
	t.Helper()
	e.say(t, abuseThreatText)
	rows, posts := practiceRows(t, e.chat.Id), e.alerts()
	if len(rows) == 0 || len(posts) == 0 {
		t.Fatalf("records = %d, alerts = %d, want one", len(rows), len(posts))
	}
	return rows[len(rows)-1], posts[len(posts)-1]
}

// pressPost taps data under the post as Telegram holds it: its text and formatting.
func (e *abuseEnv) pressPost(t *testing.T, from gotgbot.User, post moduleBotCall, data string) string {
	t.Helper()
	before := len(e.botSite.client.callsFor("answerCallbackQuery"))
	markup := gotgbot.InlineKeyboardMarkup{InlineKeyboard: staffKeyboardOf(post.Params["reply_markup"])}
	message := gotgbot.Message{
		MessageId: 555, Date: time.Now().Unix(), Chat: e.logChat(), ReplyMarkup: &markup, Text: "the alert",
		Entities: []gotgbot.MessageEntity{{Type: "bold", Offset: 0, Length: 3}},
	}
	id := uniqueLinkOwnerID()
	aispamProcessRawUpdate(t, e.dispatcher, e.bot, &gotgbot.Update{UpdateId: id, CallbackQuery: &gotgbot.CallbackQuery{
		Id: fmt.Sprint(id), From: from, Message: message, Data: data, ChatInstance: "abuse-test",
	}})
	answers := e.botSite.client.callsFor("answerCallbackQuery")[before:]
	if len(answers) != 1 {
		t.Fatalf("%q was answered %d times, want once", data, len(answers))
	}
	return fmt.Sprint(answers[0].Params["text"])
}

// wantUntouched fails when the bot did anything to the member or the message.
func (e *abuseEnv) wantUntouched(t *testing.T) {
	t.Helper()
	e.wantNothingDone(t)
}

func TestAbuseAlertThreat(t *testing.T) {
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	target := gotgbot.Message{MessageId: 6001, Chat: e.chat, From: &e.other, Text: "hello everyone", Date: time.Now().Unix()}
	id := e.post(t, gotgbot.Message{Text: abuseThreatText, ReplyToMessage: &target}, false)

	e.wantUntouched(t)
	posts := e.alerts()
	if len(posts) != 1 {
		t.Fatalf("alerts = %d, want one", len(posts))
	}
	text := fmt.Sprint(posts[0].Params["text"])
	for _, want := range []string{
		"<code>" + abuseThreatText + "</code>", "<b>• AI verdict:</b> threat, sure", "<b>• From:</b>", "In reply to",
		"View message", "/" + strconv.FormatInt(id, 10), "/6001",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("alert %q lacks %q", text, want)
		}
	}
	if strings.Contains(text, "hello everyone") || strings.Contains(text, "0.9") {
		t.Errorf("alert %q shows the replied text or a number", text)
	}
	rows := practiceRows(t, e.chat.Id)
	if len(rows) != 1 || !rows[0].Practice || rows[0].Source != modrecords.SourceAbuseAlert || rows[0].AICategory != "threat" {
		t.Fatalf("records = %+v", rows)
	}
	want := []string{
		"Delete message|" + abuseData(abuseDelete, rows[0].ID), "Mute for 1 hour|" + abuseData(abuseMute, rows[0].ID),
		"Delete and mute|" + abuseData(abuseBoth, rows[0].ID),
		"Fine|" + abuseData(abuseFine, rows[0].ID),
	}
	if rows := staffKeyboardOf(posts[0].Params["reply_markup"]); len(rows) > 3 {
		t.Errorf("keyboard has %d rows", len(rows))
	}
	if got := buttonsOf(posts[0].Params["reply_markup"]); !slices.Equal(got, want) {
		t.Fatalf("buttons = %q, want %q", got, want)
	}
	if ev := evidenceOfRecord(t, rows[0].ID); ev.Text != abuseThreatText || ev.Fingerprint != "" || ev.Labelled {
		t.Errorf("evidence = %+v", ev)
	}
	if left := time.Until(evidenceOfRecord(t, rows[0].ID).ExpiresAt); left > 7*24*time.Hour {
		t.Errorf("evidence expires in %v", left)
	}
	if listed := e.records(t); len(listed) != 0 {
		t.Errorf("history lists the alert: %+v", listed)
	}
	counts, err := modrecords.CountAISpam(context.Background(), e.chat.Id, time.Time{})
	if err != nil || counts != (modrecords.AISpamCounts{}) {
		t.Errorf("counts = %+v, %v", counts, err)
	}
	if n, err := modrecords.CountAIDecisions(context.Background(), e.chat.Id); err != nil || n != 0 {
		t.Errorf("the review list holds %d, %v", n, err)
	}
	for _, key := range e.redis.Keys() {
		if strings.Contains(key, ":raid:") && strings.HasSuffix(key, ":av") {
			t.Errorf("the raid burst counter was written: %s", key)
		}
	}
	// The one request asked it.
	if e.asked.Load() != 1 || !strings.Contains(e.lastBody(), `"abuse":`) {
		t.Errorf("asked %d, body %s", e.asked.Load(), e.lastBody())
	}
}

func TestAbuseAlertVerdicts(t *testing.T) {
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	for name, answer := range map[string]string{
		"below the bar":        abuseAnswer(0.05, "threat", 0.84),
		"none":                 abuseAnswer(0.05, "none", 0.99),
		"no answer":            abuseAnswer(0.05, "", 0),
		"an unknown choice":    abuseAnswer(0.05, "rude", 0.99),
		"an unreadable one":    strings.Replace(abuseAnswer(0.05, "", 0), `"answers":{`, `"answers":{"abuse":"threat",`, 1),
		"a bad probability":    abuseAnswer(0.05, "harassment", 7),
		"no probability of it": strings.Replace(abuseAnswer(0.05, "harassment", 0.99), `{"harassment":0.99}`, `{}`, 1),
	} {
		e.verdict.Store(&answer)
		e.say(t, "you are useless, "+name)
		if got := e.alerts(); len(got) != 0 {
			t.Fatalf("%s: alerts = %d, want none", name, len(got))
		}
	}
	e.wantUntouched(t)

	// A broken abuse answer never spoils the spam verdict.
	broken := strings.Replace(abuseAnswer(0.95, "", 0), `"answers":{`, `"answers":{"abuse":[1],`, 1)
	e.verdict.Store(&broken)
	e.say(t, "cheap coins for everyone, write me")
	if len(e.callsTo("deleteMessage", e.chat.Id)) != 1 {
		t.Fatal("the spam was not deleted")
	}

	e.judge(0.05, "harassment", 0.85)
	e.say(t, "nobody wants you here, Sam, go away")
	posts := e.alerts()
	if len(posts) != 1 || !strings.Contains(fmt.Sprint(posts[0].Params["text"]), "harassment, sure") {
		t.Fatalf("alerts at the bar = %v", posts)
	}
}

func TestAbuseAlertSwitchOff(t *testing.T) {
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	e.say(t, abuseThreatText)
	on := e.lastBody()
	if err := aispam.SetAbuseAlerts(context.Background(), e.chat.Id, false); err != nil {
		t.Fatal(err)
	}
	e.say(t, abuseThreatText+"!")
	off := e.lastBody()
	if strings.Contains(off, "abuse") {
		t.Fatalf("switch off: body %s", off)
	}
	if len(e.alerts()) != 1 {
		t.Fatalf("alerts = %d, want the one from before", len(e.alerts()))
	}
	// The switch adds the one question and nothing else.
	var a, b map[string]map[string]any
	for body, into := range map[string]*map[string]map[string]any{on: &a, off: &b} {
		raw := map[string]json.RawMessage{}
		if err := json.Unmarshal([]byte(body), &raw); err != nil {
			t.Fatal(err)
		}
		delete(raw, "model")
		out := map[string]map[string]any{}
		for key, value := range raw {
			part := map[string]any{}
			if err := json.Unmarshal(value, &part); err != nil {
				t.Fatal(err)
			}
			out[key] = part
		}
		*into = out
	}
	delete(a["questions"], "abuse")
	if fmt.Sprint(a["questions"]) != fmt.Sprint(b["questions"]) {
		t.Errorf("the other questions changed: %v / %v", a["questions"], b["questions"])
	}
}

func TestAbuseAlertNeedsItsConditions(t *testing.T) {
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	step := func(name string, asks bool) {
		t.Helper()
		before := e.asked.Load()
		e.say(t, "you will regret this, Sam: "+name)
		if e.asked.Load() == before {
			return
		}
		if got := strings.Contains(e.lastBody(), `"abuse":`); got != asks {
			t.Errorf("%s: asked about abuse = %v, want %v", name, got, asks)
		}
	}
	if err := logchannels.SetCategory(e.chat.Id, logchannels.CategoryAutomated, false); err != nil {
		t.Fatal(err)
	}
	step("the category off", false)
	db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.LogChannel{})
	if err := logchannels.Set(e.chat.Id, e.chat.Title, e.channel); err != nil {
		t.Fatal(err)
	}
	if err := logchannels.SetCategory(e.chat.Id, logchannels.CategoryAutomated, true); err != nil {
		t.Fatal(err)
	}
	step("linked again", true)
}

func TestAbuseAlertSpamWins(t *testing.T) {
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	e.judge(0.95, "threat", 0.99)
	e.say(t, abuseThreatText)
	if len(e.callsTo("deleteMessage", e.chat.Id)) != 1 || len(e.alerts()) != 0 {
		t.Fatalf("on: deleted %d, alerts %d, want the deletion alone", len(e.callsTo("deleteMessage", e.chat.Id)), len(e.alerts()))
	}
	practiceMode(t, e.chat.Id)
	e.say(t, abuseThreatText+" tonight")
	posts := e.callsTo("sendMessage", e.channel)
	would := 0
	for _, call := range posts {
		if strings.Contains(fmt.Sprint(call.Params["text"]), "Would have deleted") {
			would++
		}
	}
	if would != 1 || len(e.alerts()) != 1 || len(e.callsTo("deleteMessage", e.chat.Id)) != 1 {
		t.Fatalf("practice: would %d, alerts %d", would, len(e.alerts()))
	}
}

func TestAbuseAlertOnceAndCaps(t *testing.T) {
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	id := e.say(t, abuseThreatText)
	e.post(t, gotgbot.Message{MessageId: id, Text: abuseThreatText + " soon"}, true)
	e.say(t, abuseThreatText+" again") // the same member within 10 minutes
	if len(e.alerts()) != 1 {
		t.Fatalf("alerts = %d, want one for the message and the member", len(e.alerts()))
	}
	// After the member's window an edit of the told message still says nothing.
	e.redis.FastForward(aispamAbusePerMember + time.Second)
	e.post(t, gotgbot.Message{MessageId: id, Text: abuseThreatText + " very soon"}, true)
	if len(e.alerts()) != 1 {
		t.Fatalf("an edit after the window told again: %d", len(e.alerts()))
	}
	// An album is one.
	other := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Al"}
	for i := range 2 {
		e.post(t, gotgbot.Message{From: &other, Caption: fmt.Sprintf("%s, picture %d", abuseThreatText, i), MediaGroupId: "abuse-al",
			Photo: []gotgbot.PhotoSize{{FileId: "f", FileUniqueId: fmt.Sprint(i), Width: 1, Height: 1}}}, false)
	}
	if len(e.alerts()) != 2 {
		t.Fatalf("alerts = %d, want one for the album", len(e.alerts()))
	}
	// 10 a day.
	for i := range aispamAbusePerDay {
		from := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "M"}
		e.post(t, gotgbot.Message{From: &from, Text: fmt.Sprintf("%s number %d", abuseThreatText, i)}, false)
	}
	if len(e.alerts()) != aispamAbusePerDay {
		t.Fatalf("alerts = %d, want %d a day", len(e.alerts()), aispamAbusePerDay)
	}
	e.wantUntouched(t)

	mreqSwap(t, &modRedisClient, func() *redis.Client { return nil })
	fresh := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "N"}
	e.post(t, gotgbot.Message{From: &fresh, Text: abuseThreatText + " without redis"}, false)
	if len(e.alerts()) != aispamAbusePerDay {
		t.Fatal("told without Redis")
	}
}

func TestAbuseAlertForgottenMember(t *testing.T) {
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	e.during = func() {
		if err := e.redis.Set(chatForgetKey(e.chat.Id, e.member.Id), strconv.FormatInt(time.Now().Unix()+5, 10)); err != nil {
			t.Error(err)
		}
	}
	row, post := e.alert(t)
	if text := fmt.Sprint(post.Params["text"]); strings.Contains(text, abuseThreatText) {
		t.Errorf("the forgotten text is in the post: %q", text)
	}
	if ev, err := evidenceRow(row.ID); err != nil || ev != 0 {
		t.Errorf("evidence rows = %d, %v", ev, err)
	}
}

func evidenceRow(recordID int64) (int64, error) {
	var n int64
	err := db.DB.Model(&models.ChatModEvidence{}).Where("record_id = ?", recordID).Count(&n).Error
	return n, err
}

func (e *abuseEnv) wantNoSpamTrace(t *testing.T) {
	t.Helper()
	var marks, labelled int64
	db.DB.Model(&models.ChatSpamMark{}).Where("chat_id = ?", e.chat.Id).Count(&marks)
	db.DB.Model(&models.ChatModEvidence{}).Where("chat_id = ? AND labelled = ?", e.chat.Id, true).Count(&labelled)
	if marks != 0 || labelled != 0 {
		t.Errorf("marks = %d, labelled texts = %d, want none", marks, labelled)
	}
	counts, err := modrecords.CountAISpam(context.Background(), e.chat.Id, time.Time{})
	if err != nil || counts != (modrecords.AISpamCounts{}) {
		t.Errorf("AI spam counts = %+v, %v", counts, err)
	}
}

func TestAbuseAlertDeleteButton(t *testing.T) {
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	if err := aispam.SetImprove(context.Background(), e.chat.Id, true); err != nil {
		t.Fatal(err)
	}
	row, post := e.alert(t)
	data := abuseData(abuseDelete, row.ID)

	e.allow(e.admin, true, false) // demoted: no delete right any more
	if got := e.pressPost(t, e.admin, post, data); !strings.Contains(got, "delete messages") {
		t.Errorf("no delete right: answer %q", got)
	}
	stranger := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Eve"}
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(stranger.Id)] = memberJSON(stranger, "member")
	e.client.mu.Unlock()
	if got := e.pressPost(t, stranger, post, data); got == "" || len(e.callsTo("deleteMessage", e.chat.Id)) != 0 {
		t.Errorf("a member: answer %q", got)
	}

	// A refused delete gives the decision back.
	e.allow(e.admin, false, true)
	e.client.mu.Lock()
	e.client.fail["deleteMessage"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message can't be deleted"}
	e.client.mu.Unlock()
	e.pressPost(t, e.admin, post, data)
	if rec, _ := modrecords.Get(context.Background(), row.ID); rec.CorrectedAt != nil {
		t.Fatalf("a failed delete kept the decision: %+v", rec)
	}
	e.client.mu.Lock()
	delete(e.client.fail, "deleteMessage")
	e.client.mu.Unlock()

	posts := len(e.callsTo("sendMessage", e.channel))
	if got := e.pressPost(t, e.admin, post, data); got != "The message is gone from the group." {
		t.Errorf("answer = %q", got)
	}
	calls := e.callsTo("deleteMessage", e.chat.Id)
	if len(calls) == 0 || fmt.Sprint(calls[len(calls)-1].Params["message_id"]) != fmt.Sprint(row.MessageID) {
		t.Fatalf("deletes = %+v", calls)
	}
	listed := e.records(t)
	if len(listed) != 1 || listed[0].Action != modrecords.ActionDelete || listed[0].ActorID != e.admin.Id ||
		listed[0].Source != modrecords.SourceCommand {
		t.Fatalf("records = %+v, want the admin's deletion", listed)
	}
	if got := e.callsTo("sendMessage", e.channel); len(got) != posts+1 {
		t.Errorf("log posts = %d, want the admin's deletion", len(got)-posts)
	}
	edits := e.botSite.client.callsFor("editMessageText")
	if len(edits) != 1 || edits[0].Params["text"] != "the alert\n\nMessage deleted by Ada." {
		t.Fatalf("edits = %+v", edits)
	}
	if edits[0].Params["entities"] == nil || len(buttonsOf(edits[0].Params["reply_markup"])) != 0 {
		t.Errorf("the edit lost the formatting or kept buttons: %+v", edits[0].Params)
	}
	if got := e.pressPost(t, e.other, post, abuseData(abuseMute, row.ID)); got != "Ada already decided this." {
		t.Errorf("a second presser: %q", got)
	}
	if len(e.botSite.client.callsFor("restrictChatMember")) != 0 {
		t.Error("the losing press muted")
	}
	e.wantNoSpamTrace(t)
}

func TestAbuseAlertMuteButton(t *testing.T) {
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	row, post := e.alert(t)
	data := abuseData(abuseMute, row.ID)

	e.allow(e.admin, false, true)
	if got := e.pressPost(t, e.admin, post, data); !strings.Contains(got, "restrict") {
		t.Errorf("no restrict right: answer %q", got)
	}
	e.allow(e.admin, true, false)

	// The target became an administrator.
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(e.member.Id)] = lockdownAdminJSON(e.member.Id, true, false)
	e.client.mu.Unlock()
	if got := e.pressPost(t, e.admin, post, data); !strings.Contains(got, "admins") {
		t.Errorf("an admin target: %q", got)
	}
	// Muted for good by somebody else: the hour would shorten it.
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(e.member.Id)] = fmt.Sprintf(
		`{"status":"restricted","is_member":true,"can_send_messages":false,"until_date":0,"user":{"id":%d,"first_name":"Mal"}}`, e.member.Id)
	e.client.mu.Unlock()
	if got := e.pressPost(t, e.admin, post, data); got != "This member is already muted for longer." {
		t.Errorf("already muted: %q", got)
	}
	if len(e.botSite.client.callsFor("restrictChatMember")) != 0 {
		t.Fatal("a refused press muted")
	}
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(e.member.Id)] = memberJSON(e.member, "member")
	e.client.mu.Unlock()

	// An anonymous admin mutes and stays "an admin".
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(e.admin.Id)] = strings.Replace(e.client.members[fmt.Sprint(e.admin.Id)], `"is_anonymous":false`, `"is_anonymous":true`, 1)
	e.client.mu.Unlock()
	before := time.Now()
	e.pressPost(t, e.admin, post, data)
	calls := e.botSite.client.callsFor("restrictChatMember")
	if len(calls) != 1 || fmt.Sprint(calls[0].Params["user_id"]) != fmt.Sprint(e.member.Id) {
		t.Fatalf("restricts = %+v", calls)
	}
	until, _ := strconv.ParseInt(fmt.Sprint(calls[0].Params["until_date"]), 10, 64)
	if d := time.Unix(until, 0).Sub(before); d < 59*time.Minute || d > 61*time.Minute {
		t.Errorf("muted for %v, want 1 hour", d)
	}
	listed := e.records(t)
	if len(listed) != 1 || listed[0].Action != modrecords.ActionMute || listed[0].ActorKind != modrecords.ActorAnonAdmin || listed[0].ActorID != 0 {
		t.Fatalf("records = %+v", listed)
	}
	edits := e.botSite.client.callsFor("editMessageText")
	if len(edits) != 1 || strings.Contains(fmt.Sprint(edits[0].Params["text"]), "Ada") ||
		!strings.Contains(fmt.Sprint(edits[0].Params["text"]), "Muted for 1 hour by") {
		t.Fatalf("edits = %+v", edits)
	}
	e.wantNoSpamTrace(t)
}

func TestAbuseAlertFineAndForged(t *testing.T) {
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	row, post := e.alert(t)
	// A spam button cannot decide an alert, nor an abuse button another record.
	for _, data := range []string{spamData(spamNotSpam, row.ID), spamData(spamRight, row.ID), abuseData(abuseFine, row.ID+100000)} {
		e.pressPost(t, e.admin, post, data)
	}
	if rec, _ := modrecords.Get(context.Background(), row.ID); rec.CorrectedAt != nil {
		t.Fatal("a forged press decided the alert")
	}
	if got := e.pressPost(t, e.admin, post, abuseData(abuseFine, row.ID)); got != "Noted. Nothing was done." {
		t.Errorf("answer = %q", got)
	}
	e.wantUntouched(t)
	if len(e.records(t)) != 0 {
		t.Error("fine was recorded as an action")
	}
	e.wantNoSpamTrace(t)
}

func TestAbuseAlertLogsCarryIDsOnly(t *testing.T) {
	level, hooks := log.GetLevel(), log.StandardLogger().ReplaceHooks(log.LevelHooks{})
	hook := logrustest.NewGlobal()
	log.SetLevel(log.DebugLevel)
	t.Cleanup(func() { log.SetLevel(level); log.StandardLogger().ReplaceHooks(hooks) })
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	row, post := e.alert(t)
	e.client.mu.Lock()
	e.client.fail["deleteMessage"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: nope"}
	e.client.fail["editMessageText"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: nope"}
	e.client.mu.Unlock()
	e.pressPost(t, e.admin, post, abuseData(abuseDelete, row.ID))
	e.pressPost(t, e.admin, post, abuseData(abuseFine, row.ID))
	for _, entry := range hook.AllEntries() {
		line, _ := entry.String()
		for _, secret := range []string{abuseThreatText, "Mal<b>", "Ada"} {
			if strings.Contains(line, secret) {
				t.Errorf("log line holds %q: %s", secret, line)
			}
		}
	}
}

func TestSettingsAISpamAbuseSwitch(t *testing.T) {
	env := newSettingsASEnv(t)
	owner := env.newOwner(env.chat)
	press := func(value string) string {
		before := len(env.fake.callsFor("answerCallbackQuery"))
		settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASAbuseKey, "v", value)
		answers := env.fake.callsFor("answerCallbackQuery")[before:]
		if len(answers) != 1 {
			t.Fatalf("answered %d times", len(answers))
		}
		if answers[0].Params["text"] == nil {
			return ""
		}
		return fmt.Sprint(answers[0].Params["text"])
	}
	stored := func() bool {
		s, err := aispam.LoadSettingsFresh(context.Background(), env.chat.Id)
		if err != nil {
			t.Fatal(err)
		}
		return s.AbuseAlerts
	}
	for _, c := range []struct {
		name string
		mode aispam.Mode
		log  bool
	}{{"off, no channel", aispam.ModeOff, false}, {"on, no channel", aispam.ModeOn, false}, {"off, a channel", aispam.ModeOff, true}} {
		if err := aispam.SetMode(context.Background(), env.chat.Id, c.mode); err != nil {
			t.Fatal(err)
		}
		if c.log {
			settingsASLogChannel(t, env.chat)
		}
		if got := press("1"); got != staffMarker("settings_as_abuse_needs") || stored() {
			t.Errorf("%s: answer %q, stored %v", c.name, got, stored())
		}
	}
	if err := aispam.SetMode(context.Background(), env.chat.Id, aispam.ModePractice); err != nil {
		t.Fatal(err)
	}
	if got := press("1"); got != "" || !stored() {
		t.Fatalf("turn on: answer %q, stored %v", got, stored())
	}
	text, _ := env.lastEdit(owner.Id, settingsASMsgID)
	if !strings.Contains(text, staffMarker("settings_as_abuse_text")) || strings.Contains(text, staffMarker("settings_as_abuse_needs")) {
		t.Errorf("page = %q", text)
	}
	if err := aispam.SetMode(context.Background(), env.chat.Id, aispam.ModeOff); err != nil {
		t.Fatal(err)
	}
	settingsASPress(env, owner, "a", "op", "p", settingsPageAISpam)
	if text, _ := env.lastEdit(owner.Id, settingsASMsgID); !strings.Contains(text, staffMarker("settings_as_abuse_needs")) {
		t.Errorf("page with the filter off = %q", text)
	}
	if press("0"); stored() {
		t.Error("off did not work with the filter off")
	}
}

func TestAbuseAlertDeleteAndMuteButton(t *testing.T) {
	refused := &gotgbot.TelegramError{Code: 400, Description: "Bad Request: nope"}
	for _, c := range []struct {
		name         string
		fail         []string
		answer, line string
		actions      []string // the admin's records, newest first
	}{
		{"both", nil, "Muted and deleted.", "Muted for 1 hour and message deleted by Ada.",
			[]string{modrecords.ActionDelete, modrecords.ActionMute}},
		{"the delete fails", []string{"deleteMessage"}, "Muted. The message was not deleted.",
			"Muted for 1 hour by Ada. The message was not deleted.", []string{modrecords.ActionMute}},
		{"the mute fails", []string{"restrictChatMember"}, "Message deleted. The member was not muted.",
			"Message deleted by Ada. The member was not muted.", []string{modrecords.ActionDelete}},
		{"neither", []string{"deleteMessage", "restrictChatMember"}, "", "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer raidPosts.wait()
			e := newAbuseEnv(t)
			row, post := e.alert(t)
			data := abuseData(abuseBoth, row.ID)
			// Either right missing is a refusal.
			for _, rights := range [][2]bool{{true, false}, {false, true}} {
				e.allow(e.admin, rights[0], rights[1])
				e.pressPost(t, e.admin, post, data)
			}
			if len(e.botSite.client.callsFor("restrictChatMember")) != 0 || len(e.callsTo("deleteMessage", e.chat.Id)) != 0 {
				t.Fatal("a press without both rights acted")
			}
			e.allow(e.admin, true, true)
			e.client.mu.Lock()
			for _, method := range c.fail {
				e.client.fail[method] = refused
			}
			e.client.mu.Unlock()

			got := e.pressPost(t, e.admin, post, data)
			rec, err := modrecords.Get(context.Background(), row.ID)
			if err != nil {
				t.Fatal(err)
			}
			var actions []string
			for _, r := range e.records(t) {
				if r.ActorID != e.admin.Id {
					t.Errorf("record of %d, want the presser", r.ActorID)
				}
				actions = append(actions, r.Action)
			}
			if !slices.Equal(actions, c.actions) {
				t.Errorf("records = %v, want %v", actions, c.actions)
			}
			edits := e.botSite.client.callsFor("editMessageText")
			if c.line == "" {
				if rec.CorrectedAt != nil || len(edits) != 0 {
					t.Fatalf("nothing worked, yet decided %v, edits %d", rec.CorrectedAt, len(edits))
				}
				return
			}
			if got != c.answer {
				t.Errorf("answer = %q, want %q", got, c.answer)
			}
			if rec.CorrectedAt == nil || len(edits) != 1 || edits[0].Params["text"] != "the alert\n\n"+c.line {
				t.Fatalf("decided %v, edits = %+v", rec.CorrectedAt, edits)
			}
			e.wantNoSpamTrace(t)
		})
	}
}

// TestAbuseAlertOutsideTheMinuteCap: with the minute's posts of automatic and practice actions used up,
// the alert is still posted and is not counted into the summary.
func TestAbuseAlertOutsideTheMinuteCap(t *testing.T) {
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	at := time.Now()
	mreqSwap(t, &modLogNow, func() time.Time { return at })
	minute := at.Unix() / 60
	for _, key := range []string{modLogCountKey(e.chat.Id, minute), modLogPracticeKey(e.chat.Id, minute)} {
		if err := e.redis.Set(key, strconv.Itoa(modLogPerMinute)); err != nil {
			t.Fatal(err)
		}
	}
	e.say(t, abuseThreatText)
	if len(e.alerts()) != 1 {
		t.Fatalf("alerts = %d, want the alert past the cap", len(e.alerts()))
	}
	if e.redis.Exists(modLogSkipKey(e.chat.Id)) {
		t.Error("the alert was counted as skipped")
	}
}

// TestAbuseAlertPausedAdmin: the buttons sit in the log channel, out of the admin guard's door, so the
// press itself refuses an admin the guard has paused in the group.
func TestAbuseAlertPausedAdmin(t *testing.T) {
	defer raidPosts.wait()
	e := newAbuseEnv(t)
	row, post := e.alert(t)
	ctx := context.Background()
	if err := adminguard.SetEnabled(ctx, e.chat.Id, true, e.admin.Id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = adminguard.SetEnabled(ctx, e.chat.Id, false, e.admin.Id) })
	if added, err := adminguard.AddPause(ctx, adminguard.Pause{ChatID: e.chat.Id, UserID: e.admin.Id, Removed: 10}); err != nil || !added {
		t.Fatalf("AddPause = %v, %v", added, err)
	}
	for _, what := range []string{abuseDelete, abuseMute, abuseBoth, abuseFine} {
		e.pressPost(t, e.admin, post, abuseData(what, row.ID))
	}
	e.wantUntouched(t)
	if rec, err := modrecords.Get(ctx, row.ID); err != nil || rec.CorrectedAt != nil {
		t.Fatalf("a paused admin decided the alert: %+v, %v", rec, err)
	}
	if got := e.pressPost(t, e.other, post, abuseData(abuseFine, row.ID)); got != "Noted. Nothing was done." {
		t.Errorf("an admin who is not paused: %q", got)
	}
}
