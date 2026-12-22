package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTransportErrorsNeverShowTheToken(t *testing.T) {
	f := newFake(t)
	f.server.Close() // every call fails with an error that holds the URL
	res := runLive(context.Background(), t, f, "", append([]string{"join"}, groupArg()...)...)
	if res.code == 0 {
		t.Fatal("want a failure")
	}
	mustContain(t, res.screen, "getMe", "<TOKEN>")
	mustNotContain(t, res.screen+res.report, testToken, "throwaway-secret_value")
}

func TestTokenIsNeverShownWhenTelegramEchoesIt(t *testing.T) {
	f := newFake(t)
	f.errors["getChat"] = "Bad Request: chat not found for " + testToken
	res := runLive(context.Background(), t, f, "", append([]string{"join"}, groupArg()...)...)
	mustContain(t, res.report, "getChat", "chat not found for <TOKEN>")
	mustNotContain(t, res.screen+res.report, testToken)
}

func TestRefusesTheRealBot(t *testing.T) {
	for name, tc := range map[string]struct{ env, dotenv string }{
		"same token in the environment":     {env: testToken},
		"same token in a parent .env":       {dotenv: "BOT_TOKEN=" + testToken + "\n"},
		"same bot with another secret":      {env: "111111:an-older-secret"},
		"unreadable .env is not skipped":    {dotenv: "BOT_TOKEN='" + testToken},
		"quoted and exported value in .env": {dotenv: "export BOT_TOKEN=\"" + testToken + "\"\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			root := t.TempDir()
			dir := filepath.Join(root, "scripts")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.dotenv != "" {
				if err := os.WriteFile(filepath.Join(root, ".env"), []byte(tc.dotenv), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			code := run(context.Background(), append([]string{"join"}, groupArg()...), config{
				getenv: func(k string) string {
					return map[string]string{"LIVETEST_TOKEN": testToken, "BOT_TOKEN": tc.env}[k]
				},
				dir: dir, apiURL: f.server.URL, in: strings.NewReader(""), out: &out,
			})
			if code == 0 || len(f.calls) != 0 {
				t.Fatalf("code %d, %d calls: want a refusal before any call", code, len(f.calls))
			}
			mustContain(t, out.String(), "BOT_TOKEN")
			mustNotContain(t, out.String(), testToken)
		})
	}
}

func TestRefusesBadInput(t *testing.T) {
	for name, tc := range map[string]struct {
		token string
		args  []string
		want  string
	}{
		"no token":          {args: []string{"join", "-group", "-1001"}, want: "LIVETEST_TOKEN"},
		"not a token":       {token: "hello world", args: []string{"join", "-group", "-1001"}, want: "does not look like"},
		"no group":          {token: testToken, args: []string{"join"}, want: "-group"},
		"a private chat":    {token: testToken, args: []string{"tag", "-group", "42"}, want: "-group"},
		"unknown command":   {token: testToken, args: []string{"nuke", "-group", "-1001"}, want: "join, tag or ephemeral"},
		"web app not https": {token: testToken, args: []string{"join", "-group", "-1001", "-url", "http://x.test"}, want: "https"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			var out bytes.Buffer
			code := run(context.Background(), tc.args, config{
				getenv: func(k string) string { return map[string]string{"LIVETEST_TOKEN": tc.token}[k] },
				dir:    t.TempDir(), apiURL: f.server.URL, in: strings.NewReader(""), out: &out,
			})
			if code == 0 || len(f.calls) != 0 {
				t.Fatalf("code %d, %d calls", code, len(f.calls))
			}
			mustContain(t, out.String(), tc.want)
			mustNotContain(t, out.String(), "hello world")
		})
	}
}

func TestRefusesABotWithAWebhook(t *testing.T) {
	f := newFake(t)
	f.results["getWebhookInfo"] = []string{`{"url":"https://real.example/hook"}`}
	res := runLive(context.Background(), t, f, "", append([]string{"join"}, groupArg()...)...)
	if res.code == 0 || len(f.called("setWebhook"))+len(f.called("deleteWebhook"))+len(f.called("getChat")) != 0 {
		t.Fatalf("code %d, calls %v", res.code, f.calls)
	}
	mustContain(t, res.screen, "web hook")
}

func TestClientRefusesAnotherChat(t *testing.T) {
	f := newFake(t)
	s := newTestSession(t, f)
	ctx := context.Background()
	if _, err := s.bot.SendMessageWithContext(ctx, otherChat, "hi", nil); err == nil {
		t.Error("sendMessage to another chat went out")
	}
	if _, err := s.bot.AnswerChatJoinRequestQueryWithContext(ctx, "never-seen", "approve", nil); err == nil {
		t.Error("an unknown join query was answered")
	}
	if _, err := s.bot.BanChatMemberWithContext(ctx, testGroup, memberID, nil); err == nil {
		t.Error("a method the program does not need went out")
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls reached Telegram: %v", f.calls)
	}
	if _, err := s.bot.SendMessageWithContext(ctx, testGroup, "hi", nil); err != nil {
		t.Errorf("the test group is refused: %v", err)
	}
}
