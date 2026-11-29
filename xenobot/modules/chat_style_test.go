//go:build testtools

package modules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// styleEntries returns n log entries with the given text, newest last, in the given thread.
func styleEntries(n int, text string, thread int64, at int64) []chatLogEntry {
	entries := make([]chatLogEntry, 0, n)
	for i := 0; i < n; i++ {
		entries = append(entries, chatLogEntry{MessageID: int64(1000 + i), UserID: 5, Name: "Ann", Text: text, Thread: thread, At: at})
	}
	return entries
}

func TestChatStyleStats(t *testing.T) {
	t.Run("a lowercase group with no punctuation", func(t *testing.T) {
		got := chatStyleStatsOf(styleEntries(40, "ok sure thing", 0, 0))
		if got.Entries != 40 || got.MedianRunes != 13 || got.LowerShare != 1 || got.PunctShare != 0 || got.EmojiShare != 0 {
			t.Errorf("stats = %+v", got)
		}
	})
	t.Run("a sentence-case group that ends with full stops", func(t *testing.T) {
		got := chatStyleStatsOf(styleEntries(40, "Hello there.", 0, 0))
		if got.LowerShare != 0 || got.PunctShare != 1 {
			t.Errorf("stats = %+v", got)
		}
	})
	t.Run("emoji share counts messages that hold an emoji", func(t *testing.T) {
		entries := styleEntries(30, "fine", 0, 0)
		entries = append(entries, styleEntries(10, "lol 😂", 0, 0)...)
		if got := chatStyleStatsOf(entries); got.EmojiShare != 0.25 {
			t.Errorf("emoji share = %v, want 0.25", got.EmojiShare)
		}
	})
	t.Run("media-only entries and entries with no letters do not skew the shares", func(t *testing.T) {
		entries := styleEntries(40, "ok sure thing", 0, 0)
		entries = append(entries, chatLogEntry{MessageID: 5000, Media: "[photo]"}, chatLogEntry{MessageID: 5001, Text: "12345"})
		got := chatStyleStatsOf(entries)
		if got.Entries != 41 {
			t.Errorf("entries = %d, want 41 (the photo has no text and is not counted)", got.Entries)
		}
		if got.LowerShare != 1 {
			t.Errorf("a text with no letter must not count toward the lowercase share: %v", got.LowerShare)
		}
	})
	t.Run("no entries is the zero value", func(t *testing.T) {
		if got := chatStyleStatsOf(nil); got != (chatprompt.StyleStats{}) {
			t.Errorf("stats = %+v", got)
		}
	})
}

func TestChatLogRecentThreadWithin(t *testing.T) {
	ctx := context.Background()
	_, client := withChatRedis(t)
	chatID := uniqueModuleChatID()
	old := time.Now().Add(-5 * time.Hour).Unix()
	for _, e := range styleEntries(3, "an old message", 0, old) {
		if err := chatLogRecord(client, chatID, e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := chatLogRecentThreadWithin(ctx, client, chatID, 0, 1<<62, 10, 0)
	if err != nil || len(got) != 3 {
		t.Fatalf("no age cutoff: got %d entries, %v; want 3", len(got), err)
	}
	if got, err := chatLogRecentThreadWithin(ctx, client, chatID, 0, 1<<62, 10, time.Hour); err != nil || len(got) != 0 {
		t.Fatalf("one hour cutoff kept an old entry: %d, %v", len(got), err)
	}
	if got, err := chatLogRecentThread(ctx, client, chatID, 0, 1<<62, 10); err != nil || len(got) != 0 {
		t.Fatalf("chatLogRecentThread must keep its 3 hour cutoff: %d, %v", len(got), err)
	}
}

func TestChatStyleLine(t *testing.T) {
	ctx := context.Background()
	t.Run("under 40 entries gives no line and is not cached", func(t *testing.T) {
		mr, client := withChatRedis(t)
		chatID := uniqueModuleChatID()
		for _, e := range styleEntries(39, "ok sure thing", 0, time.Now().Unix()) {
			if err := chatLogRecord(client, chatID, e); err != nil {
				t.Fatal(err)
			}
		}
		if got := chatStyleLine(ctx, client, chatID, 0); got != "" {
			t.Fatalf("39 entries gave %q", got)
		}
		if mr.Exists(presenceStyleKey(chatID, 0)) {
			t.Error("a sample too small to judge was cached")
		}
		if err := chatLogRecord(client, chatID, chatLogEntry{MessageID: 9000, UserID: 5, Name: "Ann", Text: "ok sure thing", At: time.Now().Unix()}); err != nil {
			t.Fatal(err)
		}
		if got := chatStyleLine(ctx, client, chatID, 0); got == "" {
			t.Error("the 40th entry must give a line at once")
		}
	})

	t.Run("a line is cached per thread and a log older than the recency cutoff still counts", func(t *testing.T) {
		mr, client := withChatRedis(t)
		chatID := uniqueModuleChatID()
		old := time.Now().Add(-5 * time.Hour).Unix()
		for _, e := range styleEntries(45, "ok sure thing", 5, old) {
			if err := chatLogRecord(client, chatID, e); err != nil {
				t.Fatal(err)
			}
		}
		for _, e := range styleEntries(10, "ok sure thing", 0, old) {
			e.MessageID += 100000
			if err := chatLogRecord(client, chatID, e); err != nil {
				t.Fatal(err)
			}
		}
		line := chatStyleLine(ctx, client, chatID, 5)
		if !strings.Contains(line, "Group style:") || !strings.Contains(line, "lowercase") {
			t.Fatalf("topic line = %q", line)
		}
		if got := chatStyleLine(ctx, client, chatID, 0); got != "" {
			t.Errorf("a thread with 10 entries gave %q", got)
		}
		if !mr.Exists(presenceStyleKey(chatID, 5)) || mr.Exists(presenceStyleKey(chatID, 0)) {
			t.Error("the statistics must be cached under their own thread's key only")
		}
		// The second call is served from the cache: the log itself is gone.
		mr.Del(chatLogKey(chatID))
		if again := chatStyleLine(ctx, client, chatID, 5); again != line {
			t.Errorf("the cached line changed: %q vs %q", again, line)
		}
	})

	t.Run("no client and a failing Redis give no line", func(t *testing.T) {
		if got := chatStyleLine(ctx, nil, uniqueModuleChatID(), 0); got != "" {
			t.Errorf("nil client gave %q", got)
		}
		mr, client := withChatRedis(t)
		mr.Close()
		if got := chatStyleLine(ctx, client, uniqueModuleChatID(), 0); got != "" {
			t.Errorf("a failing Redis gave %q", got)
		}
	})
}

func TestChatBuildRequestVoice(t *testing.T) {
	ctx := context.Background()
	_, client := withChatRedis(t)
	chatID := uniqueModuleChatID()
	presenceCleanup(t, chatID)
	chatSwap(t, &chatSettingsLookup, func(context.Context, int64) (chatconv.Settings, error) {
		return chatconv.Settings{Enabled: true, LogEnabled: true, Provider: chatconv.ProviderAnthropic}, nil
	})
	job := chatJob{chatID: chatID, chatTitle: "Lab", userID: 7, messageID: 99, turn: chatprompt.Turn{Name: "Ann", Text: "hello bot"}, provider: chatconv.ProviderAnthropic}

	base := chatBuildRequest(ctx, job, "xeno_bot", nil, nil, chatDownloadedMedia{})
	for _, marker := range []string{"Tone for this group", "Notes from this group's admins", "Group style:"} {
		if strings.Contains(base.Dynamic, marker) {
			t.Fatalf("a group with nothing set got %q in its dynamic block:\n%s", marker, base.Dynamic)
		}
	}

	if err := presence.SetTone(ctx, chatID, presence.ToneWarm, 1); err != nil {
		t.Fatal(err)
	}
	if err := presence.SetCharacterCard(ctx, chatID, "We love football.", 1); err != nil {
		t.Fatal(err)
	}
	if err := presence.SetVoiceMatch(ctx, chatID, true, 1); err != nil {
		t.Fatal(err)
	}
	for _, e := range styleEntries(45, "ok sure thing", 0, time.Now().Unix()) {
		if err := chatLogRecord(client, chatID, e); err != nil {
			t.Fatal(err)
		}
	}
	req := chatBuildRequest(ctx, job, "xeno_bot", nil, nil, chatDownloadedMedia{})
	if req.Static != base.Static || req.User != base.User {
		t.Error("tone, card and style must change the dynamic block only: the static text is cached and the user text is the conversation")
	}
	if !strings.HasPrefix(req.Dynamic, base.Dynamic) {
		t.Errorf("the group's own lines must come first and stay as they were:\n%s", req.Dynamic)
	}
	for _, want := range []string{chatprompt.ToneLine(presence.ToneWarm), "Group style:", chatprompt.CardBlock("We love football.")} {
		if !strings.Contains(req.Dynamic, want) {
			t.Errorf("the dynamic block is missing %q:\n%s", want, req.Dynamic)
		}
	}
	// The group's style reaches a conversation reply as a lean toward short sentences only: never a
	// character count, casing or punctuation to copy, which is what flattened the announcer persona into
	// 20-character lines (the root cause of the character loss of v3.4.0), and the persona's rules win.
	for _, want := range []string{"one or two short sentences", "announcer voice"} {
		if !strings.Contains(req.Dynamic, want) {
			t.Errorf("the conversation style line is missing %q:\n%s", want, req.Dynamic)
		}
	}
	for _, forbidden := range []string{"characters", "casing", "lowercase", "full stop", "sentence case"} {
		if strings.Contains(req.Dynamic, forbidden) {
			t.Errorf("a conversation reply was told to copy the group's %q:\n%s", forbidden, req.Dynamic)
		}
	}

	// Voice matching needs the owner's Message log: with it off there is no style line, the rest stays.
	chatSwap(t, &chatSettingsLookup, func(context.Context, int64) (chatconv.Settings, error) {
		return chatconv.Settings{Enabled: true, LogEnabled: false, Provider: chatconv.ProviderAnthropic}, nil
	})
	noLog := chatBuildRequest(ctx, job, "xeno_bot", nil, nil, chatDownloadedMedia{})
	if strings.Contains(noLog.Dynamic, "Group style:") || !strings.Contains(noLog.Dynamic, chatprompt.ToneLine(presence.ToneWarm)) {
		t.Errorf("with the log off the style goes and the tone stays:\n%s", noLog.Dynamic)
	}
}
