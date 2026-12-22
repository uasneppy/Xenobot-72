package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestJoin(t *testing.T) {
	f := newFake(t)
	f.batches = [][]string{
		{joinRequest(otherChat, "foreign"), joinRequest(testGroup, "q-web")},
		{joinRequest(testGroup, "q-approve")},
		{joinRequest(testGroup, "q-decline")},
		{joinRequest(testGroup, "q-queue")},
		{joinRequest(testGroup, "q-late")},
	}
	f.errors["approveChatJoinRequest"] = "unused"
	res := runLive(context.Background(), t, f, strings.Repeat("y\nOlena saw @olena_k Kovalenko\n\ny\n", 10),
		append([]string{"join"}, groupArg()...)...)
	if res.code != 0 {
		t.Fatalf("code %d:\n%s", res.code, res.screen)
	}
	web := f.called("sendChatJoinRequestWebApp")
	if len(web) != 1 || web[0]["chat_join_request_query_id"] != "q-web" || web[0]["web_app_url"] != "https://example.com" {
		t.Errorf("web app calls: %v", web)
	}
	var answers []string
	for _, p := range f.called("answerChatJoinRequestQuery") {
		answers = append(answers, p["chat_join_request_query_id"]+"="+p["result"])
	}
	want := "q-web=approve q-approve=approve q-decline=decline q-queue=queue q-late=approve"
	if got := strings.Join(answers, " "); got != want {
		t.Errorf("answers %q, want %q", got, want)
	}
	mustContain(t, res.report, "sendChatJoinRequestWebApp ok", "answerChatJoinRequestQuery ok", " ms",
		"after the request arrived", "5550001", "-1001234567890", "Did a page open", "What did the second account see")
	mustContain(t, res.report, "[name]")
	mustNotContain(t, res.report, testToken, "Olena", "olena_k", "Kovalenko", "Secret Club", "-1009999999999", "foreign")
}

func TestJoinWithoutAQueryID(t *testing.T) {
	f := newFake(t)
	f.batches = [][]string{{joinRequest(testGroup, "")}}
	res := runLive(context.Background(), t, f, yes(10), append([]string{"join"}, groupArg()...)...)
	if n := len(f.called("answerChatJoinRequestQuery")) + len(f.called("sendChatJoinRequestWebApp")); n != 0 {
		t.Fatalf("%d answers without a query id", n)
	}
	mustContain(t, res.report, "no query_id")
}

func TestInterruptAnswersTheWaitingRequestAndWritesTheReport(t *testing.T) {
	f := newFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The web app is shown, then the person presses Ctrl+C instead of answering.
	f.batches = [][]string{{joinRequest(testGroup, "q-web")}}
	res := runLive(ctx, t, f, "", append([]string{"join"}, groupArg()...)...)
	got := f.called("answerChatJoinRequestQuery")
	if len(got) != 1 || got[0]["result"] != "queue" {
		t.Fatalf("the pending request must be left to admins: %v", got)
	}
	if res.reports != 1 {
		t.Fatalf("%d reports", res.reports)
	}
	mustContain(t, res.report, "stopped before the end")
}

func TestCancelWhileWaiting(t *testing.T) {
	f := newFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.onIdle = cancel
	res := runLive(ctx, t, f, "", append([]string{"tag"}, groupArg()...)...)
	if res.code != 130 || res.reports != 1 {
		t.Fatalf("code %d, %d reports:\n%s", res.code, res.reports, res.screen)
	}
}

func TestTag(t *testing.T) {
	f := newFake(t)
	f.batches = [][]string{
		{command(otherChat, "/tagme"), command(testGroup, "/tagme@lt_bot")},
		{`"chat_member":{"chat":{"id":-1001234567890,"type":"supergroup"},"from":{"id":900,"is_bot":false,"first_name":"Boss"},"date":1,` +
			`"old_chat_member":` + member("lt-bot") + `,"new_chat_member":` + member("Boss pick") + `}`,
			`"chat_member":{"chat":{"id":-1001234567890,"type":"supergroup"},"from":{"id":111111,"is_bot":true,"first_name":"Robot"},"date":1,` +
				`"old_chat_member":` + member("Boss pick") + `,"new_chat_member":` + member("lt-again") + `}`},
	}
	f.results["getChatMember"] = []string{
		adminMember,         // the bot's rights
		member("before"),    // who sent /tagme
		member("lt-bot"),    // read back after set
		member(""),          // read back after clear
		member("Boss pick"), // read after the admin's change
		member("lt-again"),  // read back after overwrite
		member("before"),    // read back after restore
	}
	res := runLive(context.Background(), t, f, strings.Repeat("y\ny\ny\ny\n", 5), append([]string{"tag"}, groupArg()...)...)
	if res.code != 0 {
		t.Fatalf("code %d:\n%s", res.code, res.screen)
	}
	var tags []string
	for _, p := range f.called("setChatMemberTag") {
		if p["user_id"] != "5550001" || p["chat_id"] != "-1001234567890" {
			t.Errorf("wrong target: %v", p)
		}
		tags = append(tags, p["tag"])
	}
	if got, want := strings.Join(tags, ","), "lt-bot,,lt-bot,lt-again,before"; got != want {
		t.Errorf("tags %q, want %q", got, want)
	}
	mustContain(t, res.report, "setChatMemberTag ok", "changed by user 900", "not a tag the bot set", "changed by the bot; the new tag is the bot's second tag")
	mustNotContain(t, res.report, "Boss pick", "Olena", "olena_k")
}

func TestEphemeral(t *testing.T) {
	press := `"callback_query":{"id":"cb","chat_instance":"x","data":"lt-show","from":{"id":5550001,"is_bot":false,"first_name":"Olena"},` +
		`"message":{"message_id":90,"date":1,"chat":{"id":-1001234567890,"type":"supergroup"}}}`
	f := newFake(t)
	f.results["getChatMember"] = []string{adminMember, member("")}
	f.batches = [][]string{
		{command(testGroup, "/here")},
		{command(testGroup, "/plain")},
		{command(testGroup, "/secret")},
		{press},
		{command(testGroup, "/plain")},
		{press},
	}
	res := runLive(context.Background(), t, f, strings.Repeat("y\n", 80), append([]string{"ephemeral"}, groupArg()...)...)
	if res.code != 0 {
		t.Fatalf("code %d:\n%s", res.code, res.screen)
	}
	var private, byCallback int
	for _, p := range f.called("sendMessage") {
		if strings.Contains(p["ephemeral_message_parameters"], `"receiver_user_id":5550001`) {
			private++
			if strings.Contains(p["ephemeral_message_parameters"], `"callback_query_id":"cb"`) {
				byCallback++
			}
		}
	}
	if private != 5 || byCallback != 2 {
		t.Errorf("%d private messages, %d for a button; want 5 and 2", private, byCallback)
	}
	for _, m := range []string{"editEphemeralMessageText", "deleteEphemeralMessage"} {
		if got := f.called(m); len(got) != 5 || got[0]["ephemeral_message_id"] != "77" || got[0]["receiver_user_id"] != "5550001" {
			t.Errorf("%s: %v", m, got)
		}
	}
	if len(f.called("setMyCommands")) != 1 || len(f.called("deleteMyCommands")) != 1 {
		t.Error("the test command must be registered once and removed once")
	}
	mustContain(t, res.report, "offline", "editEphemeralMessageText ok", "deleteEphemeralMessage ok")
}

func TestEphemeralRefusedByTelegram(t *testing.T) {
	f := newFake(t)
	f.errors["sendMessage"] = "Bad Request: not enough rights"
	f.results["getChatMember"] = []string{adminMember, member("")}
	f.batches = [][]string{{command(testGroup, "/here")}, {command(testGroup, "/plain")}}
	res := runLive(context.Background(), t, f, strings.Repeat("y\n", 20), append([]string{"ephemeral"}, groupArg()...)...)
	if n := len(f.called("editEphemeralMessageText")); n != 0 {
		t.Errorf("%d edits of a message that was never sent", n)
	}
	mustContain(t, res.report, "sendMessage error 400: Bad Request: not enough rights")
}

const leftMember = `{"status":"left","user":{"id":5550001,"is_bot":false,"first_name":"Olena"}}`

func TestJoinTellsThePersonToLeaveAndToDecideAFailedRequest(t *testing.T) {
	f := newFake(t)
	f.errors["answerChatJoinRequestQuery"] = "Bad Request: query is too old"
	f.results["getChatMember"] = []string{adminMember, leftMember, leftMember, member("")}
	f.batches = [][]string{{joinRequest(testGroup, "q-1")}}
	// Page opened, how, Enter, in the group, seen, Enter after deciding by hand,
	// then Enter after adding the account back.
	res := runLive(context.Background(), t, f, "y\npage\n\nn\nsaw\n\n\n", append([]string{"join"}, groupArg()...)...)
	mustContain(t, res.screen, "leave the group itself", "Removed users",
		"Accept or decline the waiting request by hand", "The second account is not in the group")
	mustContain(t, res.report, "The second account is in the group.")
}

func TestTagAndEphemeralWantTheSecondAccountInTheGroup(t *testing.T) {
	for _, tc := range []struct{ test, command string }{{"tag", "/tagme"}, {"ephemeral", "/here"}} {
		f := newFake(t)
		f.results["getChatMember"] = []string{adminMember, leftMember}
		f.batches = [][]string{{command(testGroup, tc.command)}}
		res := runLive(context.Background(), t, f, "", append([]string{tc.test}, groupArg()...)...)
		mustContain(t, res.screen, "The second account is not in the group")
		if n := len(f.called("setChatMemberTag")) + len(f.called("sendMessage")); n != 0 {
			t.Errorf("%s: %d actions for someone who is not in the group", tc.test, n)
		}
	}
}

func TestWhatWasTypedAheadIsDropped(t *testing.T) {
	f := newFake(t)
	f.batches = [][]string{{joinRequest(testGroup, "q-web")}}
	f.onWait = func(p *typist) {
		p.typeLine("")
		p.typeLine("n")
	}
	res := runLive(context.Background(), t, f, "y\n", append([]string{"join"}, groupArg()...)...)
	mustContain(t, res.report, "Did a page open on the second account? Answer: yes")
	mustNotContain(t, res.report, "Answer: no")
}

func TestAWaitingStepCanBeSkipped(t *testing.T) {
	f := newFake(t)
	f.onWait = func(p *typist) { p.typeLine("s") }
	started := time.Now()
	res := runLive(context.Background(), t, f, "", append([]string{"join"}, groupArg()...)...)
	if res.code != 0 {
		t.Fatalf("code %d:\n%s", res.code, res.screen)
	}
	mustContain(t, res.report, "Skipped by the person")
	mustNotContain(t, res.report, "No join request arrived")
	if took := time.Since(started); took > time.Second {
		t.Errorf("five skipped steps took %s", took)
	}
}

func TestALostConnectionIsReportedAsSuch(t *testing.T) {
	f := newFake(t)
	f.lost = true
	res := runLive(context.Background(), t, f, "", append([]string{"join"}, groupArg()...)...)
	if res.code == 0 {
		t.Fatal("want a failure")
	}
	mustContain(t, res.report, "connection to Telegram was lost")
	mustNotContain(t, res.report, "No join request arrived")
}

func TestNothingFromTheSecondAccountIsSaidInUkrainian(t *testing.T) {
	f := newFake(t)
	res := runLive(context.Background(), t, f, "", append([]string{"tag", "-lang", "uk"}, groupArg()...)...)
	if res.code == 0 {
		t.Fatal("want a failure")
	}
	mustContain(t, res.screen, texts["timed_out"].uk)
	mustNotContain(t, res.screen, "nothing arrived")
}

func TestTheCommandIsAskedForAgain(t *testing.T) {
	f := newFake(t)
	f.results["getChatMember"] = []string{adminMember, leftMember}
	f.batches = [][]string{{command(testGroup, "/tagme")}}
	res := runLive(context.Background(), t, f, "", append([]string{"tag"}, groupArg()...)...)
	mustContain(t, res.screen, "Then send the command again.")
}

func TestTheMembershipWaitSaysHowToLeaveIt(t *testing.T) {
	f := newFake(t)
	f.errors["getChatMember"] = "Bad Request: member not found"
	s := newTestSession(t, f)
	var out bytes.Buffer
	s.cfg = testConfig(t, f, "s\n", &out)
	s.lang = "en"
	s.startInput(context.Background())
	if err := s.ensureInGroup(context.Background(), memberID); err != nil {
		t.Fatal(err)
	}
	mustContain(t, out.String(), "Could not check", "s and Enter to go on without it")
	mustNotContain(t, out.String(), "is not in the group")
}

func TestJoinWithoutAQueryIDDoesNotAskForTheAccountBack(t *testing.T) {
	f := newFake(t)
	f.results["getChatMember"] = []string{adminMember, leftMember}
	f.batches = [][]string{{joinRequest(testGroup, "")}}
	res := runLive(context.Background(), t, f, yes(3), append([]string{"join"}, groupArg()...)...)
	mustContain(t, res.screen, "No join request from it may be waiting")
	mustNotContain(t, res.screen, "is not in the group")
}
