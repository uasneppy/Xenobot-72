//go:build testtools

package modules

import (
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
)

func TestLockProgramsMatch(t *testing.T) {
	match := lockMap["programs"]
	doc := func(name, mime string) *gotgbot.Message {
		return &gotgbot.Message{Document: &gotgbot.Document{FileName: name, MimeType: mime}}
	}
	file := func(name string) gotgbot.Document { return gotgbot.Document{FileName: name} }
	for _, msg := range []*gotgbot.Message{
		doc("setup.exe", ""), doc("Setup.EXE", ""), doc("photo.jpg.scr", ""), doc(".exe", ""), doc("run.ps1", ""),
		doc("game.apk. . ", ""), doc("a.e\u200bxe", ""), doc("invoice.pdf\u202e.bat", ""), doc("a.exe\u202e", ""),
		doc("a.exe\x00\u00a0.", ""), doc("x", "application/vnd.android.package-archive"),
		doc("x.txt", "APPLICATION/X-MSDOWNLOAD"), doc("", "application/x-msi; charset=binary"),
		{Poll: &gotgbot.Poll{Media: &gotgbot.PollMedia{Document: &gotgbot.Document{FileName: "a.jar"}}}},
		{Poll: &gotgbot.Poll{Options: []gotgbot.PollOption{{Media: &gotgbot.PollMedia{Document: &gotgbot.Document{FileName: "a.msi"}}}}}},
		{RichMessage: &gotgbot.RichMessage{Blocks: []gotgbot.RichBlock{gotgbot.RichBlockDocument{Document: file("a.deb")}}}},
		{RichMessage: &gotgbot.RichMessage{Blocks: []gotgbot.RichBlock{gotgbot.RichBlockBlockQuotation{
			Blocks: []gotgbot.RichBlock{gotgbot.RichBlockDocument{Document: file("a.cmd")}},
		}}}},
	} {
		if !match(msg) {
			t.Errorf("not a program: document %+v, poll %+v, rich %+v", msg.Document, msg.Poll, msg.RichMessage)
		}
	}
	for _, msg := range []*gotgbot.Message{
		{Text: "setup.exe"}, doc("exe", ""), doc("a.zip", "application/zip"), doc("a.rar", ""), doc("a.7z", ""),
		doc("a.exe.txt", "text/plain"), doc("a.pdf", "application/pdf"), doc("a.exec", ""), doc("", ""),
		{RichMessage: &gotgbot.RichMessage{Blocks: []gotgbot.RichBlock{gotgbot.RichBlockDocument{Document: file("a.pdf")}}}},
	} {
		if match(msg) {
			t.Errorf("a program: %+v", msg)
		}
	}
}

// TestLockPrograms proves the programs lock deletes a new and an edited program, and spares an
// administrator's.
func TestLockPrograms(t *testing.T) {
	client := newModuleBotClient()
	client.responses["getChatAdministrators"] = []byte(
		`[{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"Xenobot-72"},"can_delete_messages":true},` +
			`{"status":"administrator","user":{"id":4302,"is_bot":false,"first_name":"Admin"},"can_delete_messages":true}]`)
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Lock Chat"}
	lockGoldenCleanup(t, chat.Id)
	if err := locks.UpdateLock(chat.Id, "programs", true); err != nil {
		t.Fatal(err)
	}
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadLocks(dispatcher)
	send := func(id, from int64, edited bool) int {
		t.Helper()
		msg := &gotgbot.Message{MessageId: id, Date: 1, Chat: chat, From: &gotgbot.User{Id: from, FirstName: "U"},
			Document: &gotgbot.Document{FileName: "setup.exe"}}
		update := &gotgbot.Update{UpdateId: id, Message: msg}
		if edited {
			msg.EditDate = 60
			update = &gotgbot.Update{UpdateId: id + 1000, EditedMessage: msg}
		}
		before := len(client.callsFor("deleteMessage"))
		if err := dispatcher.ProcessUpdate(bot, update, nil); err != nil {
			t.Fatal(err)
		}
		return len(client.callsFor("deleteMessage")) - before
	}
	if got := send(401, 42, false); got != 1 {
		t.Errorf("a new program: deleted %d times, want 1", got)
	}
	if got := send(402, 42, true); got != 1 {
		t.Errorf("an edit into a program: deleted %d times, want 1", got)
	}
	if got := send(403, 4302, false); got != 0 {
		t.Errorf("an administrator's program was deleted")
	}
}
