//go:build testtools

package modules

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/raiddetection"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

const voiceTestKey = "gemini-voice-test-key"

// voiceEnv is a picture env with a Gemini stand-in for the transcription, a TypeSafe stand-in that
// keeps its bodies (spam when the judged text says SPAM), and the voice switch on.
type voiceEnv struct {
	*raidAIImageEnv

	gmu      sync.Mutex
	gemini   func(http.ResponseWriter, *http.Request)
	bodies   []string
	jev      []string
	jevTexts []string
}

func newVoiceEnv(t *testing.T) *voiceEnv {
	t.Helper()
	e := &voiceEnv{raidAIImageEnv: newPictureEnv(t)}
	LoadAISpam(e.dispatcher)
	raidAIOff(t, e.chat.Id)
	chatSwap(t, &aispamVoiceBreakers, newMemberReqAIBreaker())
	chatSwap(t, &aispamVoiceSlots, make(chan struct{}, 2))
	previous := config.AppConfig.GeminiAPIKey
	config.AppConfig.GeminiAPIKey = voiceTestKey
	t.Cleanup(func() { config.AppConfig.GeminiAPIKey = previous })

	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		e.gmu.Lock()
		e.bodies = append(e.bodies, r.URL.Path+" "+string(body))
		handler := e.gemini
		e.gmu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(google.Close)
	chatSwap(t, &chatGeminiEndpoint, google.URL)
	e.hear("SPAM buy coins")

	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			State aispamState `json:"state"`
		}
		_ = json.Unmarshal(raw, &body)
		e.gmu.Lock()
		e.jev = append(e.jev, string(raw))
		e.jevTexts = append(e.jevTexts, body.State.Message.Text)
		e.gmu.Unlock()
		if strings.Contains(body.State.Message.Text, "SPAM") {
			_, _ = w.Write([]byte(aispamDecisionBody(0.95, "scam")))
			return
		}
		_, _ = w.Write([]byte(aispamDecisionBody(0.1, "none")))
	})
	voiceSwitches(t, e.chat.Id, true, true)
	t.Cleanup(func() {
		e.settle()
		db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.ChatModEvidence{})
		db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.ChatSpamMark{})
		db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.ApprovedUsers{})
	})
	return e
}

func voiceSwitches(t *testing.T, chatID int64, filter, voice bool) {
	t.Helper()
	if err := aispam.SetAISpamEnabled(chatID, filter); err != nil {
		t.Fatalf("SetAISpamEnabled: %v", err)
	}
	if err := aispam.SetVoiceChecks(context.Background(), chatID, voice); err != nil {
		t.Fatalf("SetVoiceChecks: %v", err)
	}
}

func (e *voiceEnv) answerGemini(handler func(http.ResponseWriter, *http.Request)) {
	e.gmu.Lock()
	defer e.gmu.Unlock()
	e.gemini = handler
}

func voiceGeminiAnswer(text string) []byte {
	out, _ := json.Marshal(map[string]any{
		"candidates": []any{map[string]any{
			"content": map[string]any{"parts": []any{map[string]any{"text": text}}}, "finishReason": "STOP",
		}},
		"usageMetadata": map[string]any{"promptTokenCount": 11, "candidatesTokenCount": 3},
	})
	return out
}

// hear makes the stand-in transcribe every clip as words.
func (e *voiceEnv) hear(words string) {
	raw, _ := json.Marshal(map[string]string{"transcript": words})
	e.answerGemini(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(voiceGeminiAnswer(string(raw))) })
}

func (e *voiceEnv) counts() (gemini, typeSafe int) {
	e.gmu.Lock()
	defer e.gmu.Unlock()
	return len(e.bodies), len(e.jev)
}

func (e *voiceEnv) settle() { waitAISpamChecks(); e.settleAI() }

// clip serves data as the file of a new clip and returns its file ID.
func (e *voiceEnv) clip(name string, data []byte) string {
	id := name + strconv.FormatInt(e.updateID(), 10) + strconv.FormatInt(e.chat.Id, 10)
	e.serve("files/"+id, raidAIServed{status: http.StatusOK, body: data})
	return id
}

func (e *voiceEnv) voiceMessage(seconds int) gotgbot.Message {
	id := e.clip("voice", chatTestOggOf("x", seconds*50))
	return gotgbot.Message{Voice: &gotgbot.Voice{FileId: id, FileUniqueId: "u-" + id, Duration: int64(seconds), FileSize: 100}}
}

// say sends msg as user and waits for every check; it returns the message's ID.
func (e *voiceEnv) say(user gotgbot.User, msg gotgbot.Message) int64 {
	e.t.Helper()
	id := e.deliverPicture(user, msg, false)
	e.settle()
	return id
}

func (e *voiceEnv) member() gotgbot.User { return e.newMembers(1, 2*time.Hour)[0] }

func (e *voiceEnv) wantCounts(gemini, typeSafe, deleted int) {
	e.t.Helper()
	g, j := e.counts()
	if g != gemini || j != typeSafe || len(e.deletedIDs()) != deleted {
		e.t.Errorf("transcriptions/checks/deleted = %d/%d/%d, want %d/%d/%d", g, j, len(e.deletedIDs()), gemini, typeSafe, deleted)
	}
}

func voiceTestVideoNote(seconds uint32) []byte {
	b := append([]byte("\x00\x00\x00\x18ftypisom\x00\x00\x00\x6cmvhd"), make([]byte, 12)...)
	b = binary.BigEndian.AppendUint32(b, 1000)
	b = binary.BigEndian.AppendUint32(b, seconds*1000)
	return append(b, make([]byte, 80)...)
}

func TestAISpamVoice(t *testing.T) {
	t.Run("a newcomer's spam voice goes, with its words shown as a transcript", func(t *testing.T) {
		env := newVoiceEnv(t)
		member := env.member()
		usage := func() int64 {
			aiUsageFlush(context.Background())
			rows, err := aiusage.Sum(context.Background(), env.chat.Id, time.Now().UTC().Add(-48*time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			n := int64(0)
			for _, r := range rows {
				if r.Lane == aiusage.LaneVoice {
					n += r.Calls
				}
			}
			return n
		}
		msg := env.voiceMessage(12)
		msg.Caption = "listen to this"
		id := env.say(member, msg)
		env.wantCounts(1, 1, 1)
		if got := env.deletedIDs(); len(got) != 1 || got[0] != strconv.FormatInt(id, 10) {
			t.Errorf("deleted = %v, want %d", got, id)
		}
		env.gmu.Lock()
		text := env.jevTexts[0]
		env.gmu.Unlock()
		if text != "listen to this\nSPAM buy coins" {
			t.Errorf("judged text = %q", text)
		}
		rows := autoRows(t, env.chat.Id, member.Id, "delete aispam ai 0")
		ev, err := modevidence.Get(context.Background(), rows[0].ID)
		if err != nil || ev == nil {
			t.Fatalf("evidence = %v, %v", ev, err)
		}
		if ev.Text != "listen to this\n[transcript] SPAM buy coins" || ev.MediaID == "" || ev.Fingerprint == "" {
			t.Errorf("evidence = %q media %q fingerprint %q", ev.Text, ev.MediaID, ev.Fingerprint)
		}
		if got := usage(); got != 1 {
			t.Errorf("voice usage = %d, want 1", got)
		}
	})

	t.Run("an ordinary one stays", func(t *testing.T) {
		env := newVoiceEnv(t)
		env.hear("good morning everyone")
		env.say(env.member(), env.voiceMessage(3))
		env.wantCounts(1, 1, 0)
	})

	t.Run("audio files are checked, sent either way", func(t *testing.T) {
		env := newVoiceEnv(t)
		member := env.member()
		id := env.clip("audio", chatTestWAV(5))
		env.say(member, gotgbot.Message{Audio: &gotgbot.Audio{FileId: id, FileUniqueId: "u-" + id, Duration: 5}})
		id = env.clip("file", chatTestWAV(6))
		env.say(member, gotgbot.Message{Document: &gotgbot.Document{FileId: id, FileUniqueId: "u-" + id, MimeType: "audio/wav"}})
		env.wantCounts(2, 2, 2)
	})

	t.Run("who is never sent", func(t *testing.T) {
		env := newVoiceEnv(t)
		approved := env.member()
		if err := approvals.AddApprovedUser(env.chat.Id, approved.Id, 1, "test"); err != nil {
			t.Fatal(err)
		}
		seedRecentJoin(env.lockdownEnv, env.admin.Id, time.Hour)
		established := env.newJoiner("Established")
		lastWeek := env.newJoiner("LastWeek")
		seedJoinedIn(t, env.chat.Id, lastWeek.Id, 7*24*time.Hour)
		for _, user := range []gotgbot.User{approved, env.admin, established, lastWeek} {
			env.say(user, env.voiceMessage(3))
		}
		env.wantCounts(0, 0, 0)
		if got := env.client.getFiles(); len(got) != 0 {
			t.Errorf("getFile = %v, want nothing fetched", got)
		}
	})

	t.Run("off sends nothing", func(t *testing.T) {
		for _, c := range []struct {
			name          string
			filter, voice bool
			noKey         bool
		}{{"the switch", true, false, false}, {"the filter", false, true, false}, {"no key", true, true, true}} {
			t.Run(c.name, func(t *testing.T) {
				env := newVoiceEnv(t)
				voiceSwitches(t, env.chat.Id, c.filter, c.voice)
				if c.noKey {
					config.AppConfig.GeminiAPIKey = ""
				}
				env.say(env.member(), env.voiceMessage(3))
				env.wantCounts(0, 0, 0)
				if got := env.client.getFiles(); len(got) != 0 {
					t.Errorf("getFile = %v", got)
				}
			})
		}
	})

	t.Run("practice deletes nothing", func(t *testing.T) {
		env := newVoiceEnv(t)
		practiceMode(t, env.chat.Id)
		withPracticeLog(t, env.chat)
		member := env.member()
		env.say(member, env.voiceMessage(3))
		env.wantCounts(1, 1, 0)
		rows := practiceRows(t, env.chat.Id)
		if len(rows) != 1 || !rows[0].Practice {
			t.Fatalf("records = %+v, want one practice record", rows)
		}
		if ev, _ := modevidence.Get(context.Background(), rows[0].ID); ev == nil || !strings.Contains(ev.Text, aispamTranscriptMark) {
			t.Errorf("evidence = %+v", ev)
		}
	})

	t.Run("long, big and unmeasurable clips", func(t *testing.T) {
		env := newVoiceEnv(t)
		member := env.member()
		long := env.voiceMessage(61)
		big := env.voiceMessage(3)
		big.Voice.FileSize = 5<<20 + 1
		for _, msg := range []gotgbot.Message{long, big} {
			env.say(member, msg)
		}
		if got := env.client.getFiles(); len(got) != 0 {
			t.Errorf("getFile = %v, want none for a declared over-limit clip", got)
		}
		lies := env.voiceMessage(65)
		lies.Voice.Duration = 10
		noise := env.voiceMessage(3)
		env.serve("files/"+noise.Voice.FileId, raidAIServed{status: http.StatusOK, body: []byte("OggS\x00\x02 no packets")})
		for _, msg := range []gotgbot.Message{lies, noise} {
			env.say(member, msg)
		}
		if got := len(env.client.getFiles()); got != 2 {
			t.Errorf("getFile calls = %d, want 2", got)
		}
		env.wantCounts(0, 0, 0)
	})

	t.Run("a round video is sent as video at the lowest resolution, a voice is not", func(t *testing.T) {
		env := newVoiceEnv(t)
		member := env.member()
		id := env.clip("round", voiceTestVideoNote(20))
		env.say(member, gotgbot.Message{VideoNote: &gotgbot.VideoNote{FileId: id, FileUniqueId: "u-" + id, Duration: 20}})
		env.say(member, env.voiceMessage(3))
		env.gmu.Lock()
		defer env.gmu.Unlock()
		if len(env.bodies) != 2 {
			t.Fatalf("transcriptions = %d", len(env.bodies))
		}
		for i, want := range []struct {
			mime string
			low  bool
		}{{"video/mp4", true}, {"audio/ogg", false}} {
			body := env.bodies[i]
			if !strings.Contains(body, `"mimeType":"`+want.mime+`"`) ||
				strings.Contains(body, `"mediaResolution":"MEDIA_RESOLUTION_LOW"`) != want.low ||
				!strings.Contains(body, `"responseMimeType":"application/json"`) {
				t.Errorf("body %d = %.400s", i, body)
			}
		}
	})

	t.Run("no speech judges only a caption", func(t *testing.T) {
		env := newVoiceEnv(t)
		env.hear("")
		member := env.member()
		env.say(member, env.voiceMessage(3))
		env.wantCounts(1, 0, 0)
		msg := env.voiceMessage(4)
		msg.Caption = "SPAM in the caption"
		env.say(member, msg)
		env.wantCounts(2, 1, 1)
		rows := autoRows(t, env.chat.Id, member.Id, "delete aispam ai 0")
		if ev, _ := modevidence.Get(context.Background(), rows[0].ID); ev == nil || ev.Text != "SPAM in the caption" || ev.MediaID != "" {
			t.Errorf("evidence = %+v, want the caption as a text", ev)
		}
	})

	t.Run("a provider that fails leaves the message, and the caption is still judged", func(t *testing.T) {
		status := func(code int) func(http.ResponseWriter, *http.Request) {
			return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
		}
		answer := func(raw string) func(http.ResponseWriter, *http.Request) {
			return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(raw)) }
		}
		for name, handler := range map[string]func(http.ResponseWriter, *http.Request){
			"failing":     status(http.StatusInternalServerError),
			"slow":        func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
			"not JSON":    answer(string(voiceGeminiAnswer("SPAM SPAM"))),
			"extra field": answer(string(voiceGeminiAnswer(`{"transcript":"SPAM","note":1}`))),
			"two objects": answer(string(voiceGeminiAnswer(`{"transcript":"SPAM"} {}`))),
			"no field":    answer(string(voiceGeminiAnswer(`{}`))),
			"refusing":    answer(`{"promptFeedback":{"blockReason":"SAFETY"}}`),
		} {
			t.Run(name, func(t *testing.T) {
				env := newVoiceEnv(t)
				env.answerGemini(handler)
				chatSwap(t, &aispamVoiceTimeout, 1500*time.Millisecond)
				member := env.member()
				_, _, _, _, before := GetAISpamStats()
				env.say(member, env.voiceMessage(3))
				env.wantNoDeletion()
				if _, _, _, _, after := GetAISpamStats(); after != before+1 {
					t.Errorf("failed = %d, want %d", after, before+1)
				}
				if _, j := env.counts(); j != 0 {
					t.Errorf("checks = %d, want none without words", j)
				}
				msg := env.voiceMessage(4)
				msg.Caption = "SPAM in the caption"
				env.say(member, msg)
				if got := len(env.deletedIDs()); got != 1 {
					t.Errorf("deleted = %d, want the captioned one", got)
				}
			})
		}
	})

	t.Run("five failures pause the group's clips", func(t *testing.T) {
		env := newVoiceEnv(t)
		env.answerGemini(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
		chatSwap(t, &aispamVoiceUserHourlyBudget, 100)
		member := env.member()
		for range 7 {
			env.say(member, env.voiceMessage(2))
		}
		g, _ := env.counts()
		if g != 10 { // five clips, each tried twice by the client
			t.Errorf("requests = %d, want 10", g)
		}
		if aispamBreakerPaused(env.chat.Id) {
			t.Error("a failing transcription paused the text checks")
		}
	})

	t.Run("budgets", func(t *testing.T) {
		env := newVoiceEnv(t)
		env.hear("hello")
		member := env.member()
		for range 6 {
			env.say(member, env.voiceMessage(2))
		}
		env.wantCounts(5, 5, 0)
		chatSwap(t, &aispamVoiceChatHourlyBudget, 6)
		other := env.member()
		for range 3 {
			env.say(other, env.voiceMessage(2))
		}
		env.wantCounts(6, 6, 0)
	})

	t.Run("a repeat of one clip is written down once", func(t *testing.T) {
		env := newVoiceEnv(t)
		env.hear("hello there friends")
		member := env.member()
		msg := env.voiceMessage(3)
		env.say(member, msg)
		env.say(member, msg)
		env.wantCounts(1, 2, 0)
		for _, key := range env.redis.Keys() {
			if strings.HasPrefix(key, aispamTranscriptPrefix) {
				if strings.Contains(key, msg.Voice.FileUniqueId) {
					t.Errorf("the cache key holds the file ID: %s", key)
				}
				if ttl := env.redis.TTL(key); ttl != time.Hour {
					t.Errorf("ttl = %s", ttl)
				}
			}
		}
	})

	t.Run("an admin's decision on the words holds for the next clip", func(t *testing.T) {
		env := newVoiceEnv(t)
		env.hear("SPAM buy our cheap coins today")
		member := env.member()
		env.say(member, env.voiceMessage(3))
		rows := autoRows(t, env.chat.Id, member.Id, "delete aispam ai 0")
		ev, err := modevidence.Get(context.Background(), rows[0].ID)
		if err != nil || ev == nil {
			t.Fatal(ev, err)
		}
		if err := spammarks.Set(context.Background(), env.chat.Id, ev.Fingerprint, spammarks.VerdictGood, 1); err != nil {
			t.Fatal(err)
		}
		env.say(env.member(), env.voiceMessage(4))
		env.wantCounts(2, 1, 1)
	})

	t.Run("a clip a lock removes is not sent", func(t *testing.T) {
		env := newVoiceEnv(t)
		if err := locks.UpdateLock(env.chat.Id, "voice", true); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.LockSettings{}) })
		env.say(env.member(), env.voiceMessage(3))
		env.wantCounts(0, 0, 0)
	})

	t.Run("approved while it was written down", func(t *testing.T) {
		env := newVoiceEnv(t)
		member := env.member()
		env.answerGemini(func(w http.ResponseWriter, _ *http.Request) {
			if err := approvals.AddApprovedUser(env.chat.Id, member.Id, 1, "test"); err != nil {
				t.Error(err)
			}
			_, _ = w.Write(voiceGeminiAnswer(`{"transcript":"SPAM buy coins"}`))
		})
		env.say(member, env.voiceMessage(3))
		env.wantCounts(1, 1, 0)
	})

	t.Run("a shutdown cuts the transcription and leaves the message", func(t *testing.T) {
		env := newVoiceEnv(t)
		restoreAISpamPool(t)
		asked := make(chan struct{}, 1)
		env.answerGemini(func(_ http.ResponseWriter, r *http.Request) {
			asked <- struct{}{}
			<-r.Context().Done()
		})
		env.deliverPicture(env.member(), env.voiceMessage(3), false)
		select {
		case <-asked:
		case <-time.After(5 * time.Second):
			t.Fatal("no transcription")
		}
		started := time.Now()
		DrainAISpamChecks()
		if took := time.Since(started); took > 3*time.Second {
			t.Errorf("drain took %s", took)
		}
		env.wantCounts(1, 0, 0)
		env.deliverPicture(env.member(), env.voiceMessage(3), false)
		env.wantCounts(1, 0, 0)
	})

	t.Run("requests hold no IDs or names, logs no words", func(t *testing.T) {
		env := newVoiceEnv(t)
		hook := logrustest.NewGlobal()
		previous := log.GetLevel()
		log.SetLevel(log.DebugLevel)
		t.Cleanup(func() { log.SetLevel(previous); hook.Reset() })
		env.hear("SPAM sentinelwords")
		member := env.member()
		msg := env.voiceMessage(3)
		env.say(member, msg)
		env.answerGemini(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
		env.say(member, env.voiceMessage(4))
		env.gmu.Lock()
		defer env.gmu.Unlock()
		forbidden := []string{strconv.FormatInt(member.Id, 10), strconv.FormatInt(env.chat.Id, 10), member.FirstName, msg.Voice.FileId}
		for _, body := range env.bodies {
			for _, word := range append(forbidden, env.chat.Title) {
				if strings.Contains(body, word) {
					t.Errorf("a transcription request holds %q", word)
				}
			}
			if !strings.Contains(body, base64.StdEncoding.EncodeToString([]byte("OggS"))[:5]) {
				t.Error("no clip in the request")
			}
		}
		for _, body := range env.jev {
			for _, word := range forbidden {
				if strings.Contains(body, word) {
					t.Errorf("a check holds %q", word)
				}
			}
		}
		for _, entry := range hook.AllEntries() {
			line := entry.Message + fmt.Sprint(entry.Data)
			for _, word := range []string{"sentinelwords", voiceTestKey, env.bot.Token, msg.Voice.FileId, member.FirstName} {
				if strings.Contains(line, word) {
					t.Errorf("a log line holds %q: %s", word, line)
				}
			}
		}
	})
}

func (e *voiceEnv) wantNoDeletion() {
	e.t.Helper()
	if got := e.deletedIDs(); len(got) != 0 {
		e.t.Errorf("deleted = %v, want none", got)
	}
}

func TestAISpamVoiceSettings(t *testing.T) {
	env := newSettingsASEnv(t)
	owner := env.newOwner(env.chat)
	previous := config.AppConfig.GeminiAPIKey
	config.AppConfig.GeminiAPIKey = ""
	t.Cleanup(func() { config.AppConfig.GeminiAPIKey = previous })
	stored := func() bool {
		s, _ := settingsASStored(t, env.chat.Id)
		return s.VoiceChecks
	}

	settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASVoiceKey, "v", "1")
	if answer, alert := env.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_as_no_voice_key")) {
		t.Errorf("answer = %q (alert %v), want the missing key", answer, alert)
	}
	if stored() {
		t.Error("the refused press wrote")
	}
	config.AppConfig.GeminiAPIKey = voiceTestKey
	settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASVoiceKey, "v", "1")
	if !stored() {
		t.Fatal("not stored")
	}
	text, _ := env.lastEdit(owner.Id, settingsASMsgID)
	for _, key := range []string{"settings_as_line_voice", "settings_as_voice_text"} {
		if !strings.Contains(text, staffMarker(key)) {
			t.Errorf("page lacks %s", key)
		}
	}
	// Off always works, with no key too.
	config.AppConfig.GeminiAPIKey = ""
	settingsASPress(env, owner, "a", "tg", "p", settingsPageAISpam, "t", settingsASVoiceKey, "v", "0")
	if stored() {
		t.Error("Off did not write")
	}
}

// withPracticeLog links a log channel, which practice needs.
func withPracticeLog(t *testing.T, chat gotgbot.Chat) {
	t.Helper()
	if err := logchannels.Set(chat.Id, chat.Title, uniqueModuleChatID()); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
}

func TestAISpamVoiceEditsAndJoinList(t *testing.T) {
	t.Run("a replaced clip is checked, an edited caption only as a text", func(t *testing.T) {
		env := newVoiceEnv(t)
		env.hear("good morning everyone")
		member := env.member()
		msg := env.voiceMessage(3)
		msg.MessageId = env.say(member, msg)
		msg.Caption = "a new caption for the same clip"
		env.deliverPicture(member, msg, true)
		env.settle()
		env.wantCounts(1, 2, 0)
		replaced := env.voiceMessage(4)
		replaced.MessageId = msg.MessageId
		env.hear("SPAM buy coins")
		env.deliverPicture(member, replaced, true)
		env.settle()
		env.wantCounts(2, 3, 1)
	})

	t.Run("the voice switch alone keeps the join list", func(t *testing.T) {
		env := newVoiceEnv(t)
		for _, set := range []func(int64, bool) error{raiddetection.SetJoinEnabled, raiddetection.SetFloodEnabled, raiddetection.SetAIEnabled} {
			if err := set(env.chat.Id, false); err != nil {
				t.Fatal(err)
			}
		}
		env.selfJoins(3)
		env.settle()
		if members, err := env.redis.ZMembers(raidKey(env.chat.Id, raidPartJoined)); err != nil || len(members) != 3 {
			t.Errorf("join list = %v (%v), want 3", members, err)
		}
	})
}

func TestAISpamVoiceLogPost(t *testing.T) {
	env := newVoiceEnv(t)
	channel := uniqueModuleChatID()
	if err := logchannels.Set(env.chat.Id, env.chat.Title, channel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	env.say(env.member(), env.voiceMessage(3))
	var posts []string
	for _, call := range callsToChat(env.fake.staffBotClient, "sendMessage", channel) {
		posts = append(posts, fmt.Sprint(call.Params["text"]))
	}
	all := strings.Join(posts, "\n")
	for _, want := range []string{aispamTranscriptMark + " SPAM buy coins", "log_w_spoken"} {
		if want == "log_w_spoken" {
			want = logWord(i18n.MustNewTranslator("en"), want, nil)
		}
		if want == "" || !strings.Contains(all, want) {
			t.Errorf("log post lacks %q: %q", want, all)
		}
	}
}

// TestAISpamVoiceAbuseAlert: a threat spoken in a clip is told to the admins as a transcript, for one
// transcription and one check, is never learnt from, and Delete removes the clip.
func TestAISpamVoiceAbuseAlert(t *testing.T) {
	defer raidPosts.wait()
	env := newVoiceEnv(t)
	channel := uniqueModuleChatID()
	if err := logchannels.Set(env.chat.Id, env.chat.Title, channel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	if err := aispam.SetAbuseAlerts(context.Background(), env.chat.Id, true); err != nil {
		t.Fatalf("SetAbuseAlerts: %v", err)
	}
	env.hear(abuseThreatText)
	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		env.gmu.Lock()
		env.jev = append(env.jev, string(raw))
		env.gmu.Unlock()
		_, _ = w.Write([]byte(abuseAnswer(0.05, "threat", 0.95)))
	})

	id := env.say(env.member(), env.voiceMessage(3))
	env.wantCounts(1, 1, 0)
	var rows []models.ChatModRecord
	if err := db.DB.Where("chat_id = ?", env.chat.Id).Find(&rows).Error; err != nil || len(rows) != 1 ||
		rows[0].Source != modrecords.SourceAbuseAlert {
		t.Fatalf("records = %+v, %v", rows, err)
	}
	evidence := evidenceOfRecord(t, rows[0].ID)
	if evidence.Text != aispamTranscriptMark+" "+abuseThreatText || evidence.MediaID == "" || evidence.Labelled {
		t.Errorf("evidence = %+v", evidence)
	}
	if left := time.Until(evidence.ExpiresAt); left > modevidence.Life {
		t.Errorf("evidence expires in %v", left)
	}
	for _, good := range []bool{true, false} {
		examples, err := modevidence.Examples(context.Background(), env.chat.Id, good, time.Time{}, 10)
		if err != nil || len(examples) != 0 {
			t.Errorf("examples = %+v, %v; a transcript is never learnt from", examples, err)
		}
	}
	posts := callsToChat(env.fake.staffBotClient, "sendMessage", channel)
	if len(posts) != 1 {
		t.Fatalf("posts = %d, want the alert", len(posts))
	}
	text := fmt.Sprint(posts[0].Params["text"])
	if !strings.Contains(text, aispamTranscriptMark+" "+abuseThreatText) || strings.Contains(text, " log_w_spoken") {
		t.Errorf("alert %q lacks the labelled transcript or shows a raw key", text)
	}

	owner := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Olena"}
	env.fake.setMember(env.chat.Id, owner.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusOwner})
	press := uniqueLinkOwnerID()
	aispamProcessRawUpdate(t, env.dispatcher, env.bot, &gotgbot.Update{UpdateId: press, CallbackQuery: &gotgbot.CallbackQuery{
		Id: fmt.Sprint(press), From: owner, ChatInstance: "voice-abuse", Data: abuseData(abuseDelete, rows[0].ID),
		Message: gotgbot.Message{MessageId: 555, Date: time.Now().Unix(), Chat: gotgbot.Chat{Id: channel, Type: "channel"}, Text: "x"},
	}})
	env.settle()
	if got := env.deletedIDs(); len(got) != 1 || got[0] != strconv.FormatInt(id, 10) {
		t.Errorf("deleted = %v, want %d", got, id)
	}
}
