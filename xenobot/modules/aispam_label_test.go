//go:build testtools

package modules

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
)

func TestSpamScrub(t *testing.T) {
	for in, want := range map[string]string{
		"write @crypto_king or bob@mail.example":         "write @user or bob@mail.example",
		"call +380 (50) 123-45-67 today":                 "call [number] today",
		"my id is 6123456789":                            "my id is [number]",
		"join https://t.me/scam_room?start=1 now":        "join https://t.me/… now",
		"T.ME/name and telegram.me/other":                "T.ME/… and telegram.me/…",
		"tg://user?id=12345 tg://resolve?domain=bob":     "tg://… tg://…",
		"see https://coins.example/u/6123456789/@bob":    "see https://coins.example/u/[number]/@user",
		"go to 1234567.example/offer":                    "go to 1234567.example/offer",
		"earn 500$ a day, 10 000 a month, meet at 18:30": "earn 500$ a day, 10 000 a month, meet at 18:30",
		"ping @ab and name@ x.t.me":                      "ping @user and name@ user.t.me",
		"١٢٣٤٥٦٧٨٩ and ０５０１２３４５６７":                       "[number] and [number]",
	} {
		if got := spamScrub(in); got != want {
			t.Errorf("spamScrub(%q) = %q, want %q", in, got, want)
		}
	}
}

func setImprove(t *testing.T, chatID int64, on bool) {
	t.Helper()
	if err := aispam.SetImprove(context.Background(), chatID, on); err != nil {
		t.Fatalf("SetImprove: %v", err)
	}
}

func (e *correctEnv) wantLabelled(t *testing.T, id int64, label, text string) {
	t.Helper()
	ev := evidenceOfRecord(t, id)
	if !ev.Labelled || ev.Label != label || ev.Text != text || time.Until(ev.ExpiresAt) < 89*24*time.Hour {
		t.Errorf("record %d: evidence = %+v, want %s %q for 90 days", id, ev, label, text)
	}
}

func TestSpamLabelling(t *testing.T) {
	e := newCorrectEnv(t)
	setImprove(t, e.chat.Id, true)
	const text = "write @coin_boss or +380501234567 for free coins"
	const scrubbed = "write @user or [number] for free coins"

	good, post := e.deletionOf(t, gotgbot.Message{Text: text})
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, good.ID))
	e.wantLabelled(t, good.ID, modevidence.LabelGood, scrubbed)
	// The repost still sends what was written.
	e.press(t, e.admin, e.logChat(), nil, spamData(spamRepost, good.ID))
	sends := e.callsTo("sendMessage", e.chat.Id)
	if len(sends) == 0 || !strings.HasSuffix(fmt.Sprint(sends[len(sends)-1].Params["text"]), "\n"+text) {
		t.Errorf("reposted = %v", sends)
	}

	banned, post := e.deletionOf(t, gotgbot.Message{Text: "another offer from @coin_boss, very long"})
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamBan, banned.ID))
	e.wantLabelled(t, banned.ID, modevidence.LabelBad, "another offer from @user, very long")

	// A text nobody could see whole is never labelled good.
	long, post := e.deletionOf(t, gotgbot.Message{Text: strings.Repeat("buy coins now ", 100)})
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, long.ID))
	if ev := evidenceOfRecord(t, long.ID); ev.Labelled {
		t.Errorf("a cut text was labelled: %+v", ev.Label)
	}

	// Without the switch a decision keeps nothing longer.
	setImprove(t, e.chat.Id, false)
	plain, post := e.deletionOf(t, gotgbot.Message{Text: "one more offer from the coin people"})
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, plain.ID))
	if ev := evidenceOfRecord(t, plain.ID); ev.Labelled {
		t.Error("labelled with the switch off")
	}
}

// /spam keeps the text only for a group that helps improve the filter, and then labelled bad.
func TestSpamCommandKeepsText(t *testing.T) {
	e := newCorrectEnv(t)
	send := func(text string) int64 {
		t.Helper()
		e.nextID += 10
		update := aispamMessageUpdate(e.chat, e.admin, e.nextID, "/spam")
		update.Message.Date = time.Now().Unix()
		update.Message.ReplyToMessage = &gotgbot.Message{MessageId: e.nextID - 1, Date: time.Now().Unix(), Chat: e.chat, From: &e.member, Text: text}
		aispamProcessRawUpdate(t, e.dispatcher, e.bot, update)
		rows := e.records(t)
		if len(rows) == 0 || rows[0].MessageID != e.nextID-1 {
			t.Fatalf("no record: %+v", rows)
		}
		return rows[0].ID
	}
	id := send("a missed offer from @coin_boss")
	if ev, err := modevidence.Get(context.Background(), id); err != nil || ev != nil {
		t.Fatalf("evidence without the switch = %+v, %v", ev, err)
	}
	setImprove(t, e.chat.Id, true)
	id = send("a second missed offer from @coin_boss")
	e.wantLabelled(t, id, modevidence.LabelBad, "a second missed offer from @user")
}

func TestExportSpam(t *testing.T) {
	e := newCorrectEnv(t)
	LoadDev(e.dispatcher)
	t.Cleanup(func() { db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.ChatModEvidence{}) })
	// Rows of other tests share the table, so the export is looked at for this test's own.
	mark := fmt.Sprintf("export-%d", e.chat.Id*-1%1000)
	first := uniqueLinkOwnerID()
	for i, row := range []modevidence.Evidence{
		{Text: mark + " buy", Label: modevidence.LabelBad, Language: "english"},
		{Text: "[photo]\n" + mark + " caption", Label: modevidence.LabelGood, Language: "ukrainian"},
		{Text: "[photo]", Label: modevidence.LabelBad},
		{Text: mark + " by hand", Label: modevidence.LabelBad},
	} {
		row.RecordID, row.ChatID, row.Labelled, row.ExpiresAt = first+int64(i), e.chat.Id, true, time.Now().Add(time.Hour)
		if err := modevidence.Put(context.Background(), row); err != nil {
			t.Fatal(err)
		}
	}
	dev := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Dev"}
	if err := db.DB.Create(&models.DevSettings{UserId: dev.Id, IsDev: true}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("user_id = ?", dev.Id).Delete(&models.DevSettings{}) })
	if err := lang.ChangeUserLanguage(dev.Id, "en"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("user_id = ?", dev.Id).Delete(&models.User{}) })

	ask := func(from gotgbot.User, chat gotgbot.Chat) (docs []moduleBotCall) {
		t.Helper()
		before := len(e.botSite.client.callsFor("sendDocument"))
		update := aispamMessageUpdate(chat, from, uniqueLinkOwnerID(), "/exportspam")
		aispamProcessRawUpdate(t, e.dispatcher, e.bot, update)
		return e.botSite.client.callsFor("sendDocument")[before:]
	}
	private := gotgbot.Chat{Id: dev.Id, Type: "private"}
	if docs := ask(e.admin, gotgbot.Chat{Id: e.admin.Id, Type: "private"}); len(docs) != 0 {
		t.Fatal("a stranger got the export")
	}
	if docs := ask(dev, e.chat); len(docs) != 0 {
		t.Fatal("the export was sent to a group")
	}
	docs := ask(dev, private)
	if len(docs) != 1 {
		t.Fatalf("documents = %d, want 1", len(docs))
	}
	var got []string
	lines := bufio.NewScanner(strings.NewReader(documentText(t, docs[0])))
	for lines.Scan() {
		var line map[string]string
		if err := json.Unmarshal(lines.Bytes(), &line); err != nil || len(line) != 3 {
			t.Fatalf("line %q: %v", lines.Text(), err)
		}
		if strings.Contains(line["text"], mark) {
			got = append(got, lines.Text())
		}
	}
	want := []string{
		`{"text":"` + mark + ` buy","label":"spam","language":"en"}`,
		`{"text":"` + mark + ` caption","label":"good","language":"uk"}`,
		`{"text":"` + mark + ` by hand","label":"spam","language":"other"}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines = %q, want %q", got, want)
	}

	// A file over the cap is cut at a whole line and says so.
	mreqSwap(t, &spamExportMaxBytes, 10)
	docs = ask(dev, private)
	if len(docs) != 0 {
		t.Fatalf("a cap under one line sent %d documents", len(docs))
	}
	mreqSwap(t, &spamExportMaxBytes, len(want[0])+1)
	docs = ask(dev, private)
	if len(docs) != 1 || !strings.Contains(fmt.Sprint(docs[0].Params["caption"]), "cut") {
		t.Fatalf("cut export = %v", docs)
	}
	if text := documentText(t, docs[0]); len(text) > len(want[0])+1 || !strings.HasSuffix(text, "}\n") {
		t.Errorf("cut file = %q", text)
	}
}

// documentText is the content of a sent document.
func documentText(t *testing.T, call moduleBotCall) string {
	t.Helper()
	file, ok := call.Params["document"].(*gotgbot.FileReader)
	if !ok {
		t.Fatalf("document = %T", call.Params["document"])
	}
	content, err := io.ReadAll(file.Data)
	if err != nil {
		t.Fatalf("read the document: %v", err)
	}
	return string(content)
}
