//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aiusage"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/featherless"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/gemini"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/metrics"
)

// aiUsageReset empties the tally for the test and removes the chats' stored rows after it.
func aiUsageReset(t *testing.T, chatIDs ...int64) {
	t.Helper()
	empty := func() {
		aiUsageTake()
		aiTally.Lock()
		aiTally.dropped = 0
		aiTally.Unlock()
	}
	empty()
	t.Cleanup(func() {
		empty()
		if err := db.DB.Where("chat_id IN ?", chatIDs).Delete(&models.ChatAIUsage{}).Error; err != nil {
			t.Errorf("remove the usage rows: %v", err)
		}
	})
}

// aiUsageOf is what is waiting to be stored for one chat, per "lane/provider".
func aiUsageOf(chatID int64) map[string]aiusage.Row {
	aiTally.Lock()
	defer aiTally.Unlock()
	got := map[string]aiusage.Row{}
	for key, row := range aiTally.rows {
		if key.chatID == chatID {
			got[key.lane+"/"+key.provider] = *row
		}
	}
	return got
}

func wantAIUsage(t *testing.T, chatID int64, lane, provider string, calls, input, output int64) {
	t.Helper()
	row := aiUsageOf(chatID)[lane+"/"+provider]
	if row.Calls != calls || row.Input != input || row.Output != output {
		t.Errorf("%s/%s = %d calls, %d in, %d out, want %d, %d, %d (all: %v)",
			lane, provider, row.Calls, row.Input, row.Output, calls, input, output, aiUsageOf(chatID))
	}
}

// TestAIUsageChatLanes: every request of a conversation lane is counted once, with its outcome and
// tokens, a media retry as two, and a call that was never sent not at all.
func TestAIUsageChatLanes(t *testing.T) {
	chat := uniqueModuleChatID()
	aiUsageReset(t, chat)
	provider := &chatFakeProvider{}
	chatSwap(t, &chatProviderOf, func(string) chatProvider { return provider })
	ctx := context.Background()

	answer := chatAnswer{Text: "ok", InputTokens: 10, OutputTokens: 4, CacheReadTokens: 6, CacheWriteTokens: 2, ThoughtTokens: 3}
	provider.script(func(context.Context, chatRequest) (chatAnswer, error) { return answer, nil })
	if _, err := chatConverse(ctx, ctx, chatCall{Lane: aiusage.LaneBrief, ChatID: chat}, "google", chatRequest{}); err != nil {
		t.Fatal(err)
	}
	// Google counts cached tokens inside the input and thinking outside the output.
	wantAIUsage(t, chat, aiusage.LaneBrief, "google", 1, 10, 7)
	provider.script(func(context.Context, chatRequest) (chatAnswer, error) { return answer, nil })
	_, _ = chatConverse(ctx, ctx, chatCall{Lane: aiusage.LaneLore, ChatID: chat}, "anthropic", chatRequest{})
	// Anthropic reports the cached parts beside the input.
	wantAIUsage(t, chat, aiusage.LaneLore, "anthropic", 1, 18, 7)
	if row := aiUsageOf(chat)[aiusage.LaneLore+"/anthropic"]; row.CacheRead != 6 || row.CacheWrite != 2 {
		t.Errorf("cache = %d read, %d write, want 6, 2", row.CacheRead, row.CacheWrite)
	}

	outcome := func(name string) float64 {
		return testutil.ToFloat64(metrics.AICalls.WithLabelValues(aiusage.LaneMemory, "google", name))
	}
	before := map[string]float64{"ok": outcome("ok"), "refused": outcome("refused"), "empty": outcome("empty"), "error": outcome("error")}
	provider.script(
		func(context.Context, chatRequest) (chatAnswer, error) { return chatAnswer{Outcome: chatRefused}, nil },
		chatAnswerErr(&gemini.EmptyAnswerError{FinishReason: "STOP"}),
		chatAnswerErr(errors.New("boom")),
	)
	for range 3 {
		_, _ = chatConverse(ctx, ctx, chatCall{Lane: aiusage.LaneMemory, ChatID: chat}, "google", chatRequest{})
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	provider.script(chatAnswerErr(context.Canceled), chatAnswerErr(claude.ErrNotConfigured))
	_, _ = chatConverse(cancelled, ctx, chatCall{Lane: aiusage.LaneMemory, ChatID: chat}, "google", chatRequest{})
	_, _ = chatConverse(ctx, ctx, chatCall{Lane: aiusage.LaneMemory, ChatID: chat}, "google", chatRequest{})
	wantAIUsage(t, chat, aiusage.LaneMemory, "google", 3, 0, 0)
	for name, want := range map[string]float64{"ok": 0, "refused": 1, "empty": 1, "error": 1} {
		if got := outcome(name) - before[name]; got != want {
			t.Errorf("outcome %s rose by %v, want %v", name, got, want)
		}
	}

	// A rejected attachment is sent again without it: two requests.
	provider.script(chatAnswerErr(&gemini.HTTPError{Status: http.StatusBadRequest}))
	_, _ = chatConverse(ctx, ctx, chatCall{Lane: aiusage.LaneInspect, ChatID: chat}, "google",
		chatRequest{Attachments: []chatAttachment{{MIMEType: "audio/ogg"}}})
	wantAIUsage(t, chat, aiusage.LaneInspect, "google", 2, 0, 0)
}

// TestAIUsageModerationLanes: the spam filter, the raid text and image checks, the name check and
// the embedding each count under their own lane with the tokens their answer names.
func TestAIUsageModerationLanes(t *testing.T) {
	t.Run("aispam", func(t *testing.T) {
		env := newRaidAIEnv(t)
		chat := env.chat.Id
		aiUsageReset(t, chat)
		withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, aispamDecisionBody(0.01, "none"))
		})
		kept := metrics.AICalls.WithLabelValues(aiusage.LaneAISpam, "typesafe", aiOK)
		before := testutil.ToFloat64(kept)
		member := env.newMembers(1, 2*time.Hour)[0]
		processAISpam(aispamTask{
			bot: env.bot, chat: env.chat, chatID: chat, user: member, userID: member.Id, messageID: 4101,
			text: "see you at seven", language: "en",
		})
		if row := aiUsageOf(chat)[aiusage.LaneAISpam+"/typesafe"]; row.Calls != 1 || row.Input == 0 || row.Output == 0 {
			t.Errorf("aispam row = %+v, want 1 call with the answer's tokens (all: %v)", row, aiUsageOf(chat))
		}
		if got := testutil.ToFloat64(kept) - before; got != 1 {
			t.Errorf("ok calls rose by %v, want 1", got)
		}
	})

	t.Run("raid_text job", func(t *testing.T) {
		env := newRaidAIEnv(t)
		aiUsageReset(t, env.chat.Id)
		member := env.newMembers(1, 2*time.Hour)[0]
		env.sendText(member, spamLink)
		env.settleAI()
		if row := aiUsageOf(env.chat.Id)[aiusage.LaneRaidText+"/typesafe"]; row.Calls != 1 || row.Input == 0 || row.Output == 0 {
			t.Errorf("raid_text row = %+v, want 1 call with the answer's tokens", row)
		}
		if len(aiUsageOf(env.chat.Id)) != 1 {
			t.Errorf("rows = %v, want raid_text alone", aiUsageOf(env.chat.Id))
		}
	})

	t.Run("raid_image", func(t *testing.T) {
		env := newRaidAIImageEnv(t)
		aiUsageReset(t, env.chat.Id)
		caller := raidAIImageCallerFor(env.chat.Id)
		if _, err := caller.classify(context.Background(), claude.Image{MIMEType: "image/jpeg", Data: raidAITestJPEG("x")}); err != nil {
			t.Fatal(err)
		}
		wantAIUsage(t, env.chat.Id, aiusage.LaneRaidImage, "anthropic", 1, 700, 20)
	})

	t.Run("names", func(t *testing.T) {
		env := newMemberReqEnv(t)
		aiUsageReset(t, env.chat.Id)
		withAIConfigured(t)
		mreqAICleanup(t, []int64{env.chat.Id}, nil)
		state := mreqInstallAIFake(t)
		mreqAIAsk(env, &memberReqNames{First: "Usage " + strconv.FormatInt(env.chat.Id, 10)}, memberReqLookupMode{})
		if state.count() != 1 {
			t.Fatalf("provider requests = %d, want 1", state.count())
		}
		if row := aiUsageOf(env.chat.Id)[aiusage.LaneNames+"/anthropic"]; row.Calls != 1 || row.Input == 0 {
			t.Errorf("names row = %+v, want 1 call with tokens", row)
		}
	})

	t.Run("featherless raid_image and names", func(t *testing.T) {
		env := newMemberReqEnv(t)
		aiUsageReset(t, env.chat.Id)
		withAIConfigured(t)
		mreqAICleanup(t, []int64{env.chat.Id}, nil)
		cfg := config.AppConfig
		mreqSwap(t, &cfg.AnthropicAPIKey, "")
		mreqSwap(t, &cfg.FeatherlessAPIKey, featherlessModTestKey)
		mreqSwap(t, &cfg.FeatherlessModel, featherlessModTestModel)
		mreqSwap(t, &cfg.AIModerationProvider, "")
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"spam_probability\":0.1}"},"finish_reason":"stop"}],`+
				`"usage":{"prompt_tokens":30,"completion_tokens":5}}`)
		}))
		t.Cleanup(server.Close)
		mreqSwap(t, &raidAIFeatherlessEndpoint, server.URL)
		mreqSwap(t, &raidAIFeatherlessHTTP, server.Client())
		mreqSwap(t, &memberReqFeatherlessEndpoint, server.URL)
		mreqSwap(t, &memberReqFeatherlessHTTP, server.Client())

		caller := raidAIImageCallerFor(env.chat.Id)
		if _, err := caller.classify(context.Background(), claude.Image{MIMEType: "image/jpeg", Data: raidAITestJPEG("x")}); err != nil {
			t.Fatal(err)
		}
		mreqAIAsk(env, &memberReqNames{First: "Featherless " + strconv.FormatInt(env.chat.Id, 10)}, memberReqLookupMode{})
		wantAIUsage(t, env.chat.Id, aiusage.LaneRaidImage, "featherless", 1, 30, 5)
		wantAIUsage(t, env.chat.Id, aiusage.LaneNames, "featherless", 1, 30, 5)
	})

	t.Run("embed", func(t *testing.T) {
		chat := uniqueModuleChatID()
		aiUsageReset(t, chat)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"embedding":{"values":[`+strings.TrimSuffix(strings.Repeat("0,", gemini.EmbedDim), ",")+
				`]},"usageMetadata":{"promptTokenCount":9}}`)
		}))
		t.Cleanup(server.Close)
		chatSwap(t, &chatGeminiEndpoint, server.URL)
		chatSwap(t, &config.AppConfig.GeminiAPIKey, "usage-test-key")
		chatSwap(t, &config.AppConfig.ChatEmbedModel, gemini.DefaultEmbedModel)
		if _, err := chatEmbedText(context.Background(), chat, "the plan"); err != nil {
			t.Fatal(err)
		}
		wantAIUsage(t, chat, aiusage.LaneEmbed, "google", 1, 9, 0)
	})
}

// TestAIUsageFlush: a flush adds to what is stored, a write that certainly did not land keeps the
// counts for the next one, an unknown outcome drops them, and a full tally stops taking new keys.
func TestAIUsageFlush(t *testing.T) {
	chat := uniqueModuleChatID()
	aiUsageReset(t, chat)
	ctx := context.Background()
	calls := func() int64 {
		rows, err := aiusage.Sum(ctx, chat, time.Now().AddDate(0, 0, -1))
		if err != nil {
			t.Fatalf("Sum: %v", err)
		}
		var n int64
		for _, row := range rows {
			n += row.Calls
		}
		return n
	}
	count := func() { aiCount(chat, aiusage.LaneBrief, "google", aiOK, aiTokens{Input: 5}) }

	count()
	aiUsageFlush(ctx)
	count() // a second replica's tally, or the next minute's
	aiUsageFlush(ctx)
	aiUsageFlush(ctx)
	if got := calls(); got != 2 {
		t.Fatalf("calls after two flushes = %d, want 2", got)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	count()
	aiUsageFlush(cancelled) // nothing is sent to the database
	if got := calls(); got != 2 {
		t.Fatalf("calls after a failed flush = %d, want 2", got)
	}
	count()
	wantAIUsage(t, chat, aiusage.LaneBrief, "google", 2, 10, 0)
	aiUsageFlush(ctx)
	if got := calls(); got != 4 {
		t.Fatalf("calls after the next flush = %d, want 4", got)
	}

	add := aiUsageAdd
	chatSwap(t, &aiUsageAdd, func(ctx context.Context, day time.Time, rows []aiusage.Row) error {
		if err := add(ctx, day, rows); err != nil {
			return err
		}
		return aiusage.ErrUnknownOutcome
	})
	count()
	aiUsageFlush(ctx)
	aiUsageFlush(ctx)
	if got := calls(); got != 5 {
		t.Fatalf("calls after an unknown outcome = %d, want 5: never counted twice", got)
	}

	chatSwap(t, &aiUsageMaxKeys, 1)
	count()
	before := testutil.ToFloat64(metrics.AICalls.WithLabelValues(aiusage.LaneLore, "google", aiOK))
	aiCount(chat, aiusage.LaneLore, "google", aiOK, aiTokens{})
	count()
	if got := aiUsageOf(chat); len(got) != 1 || got[aiusage.LaneBrief+"/google"].Calls != 2 {
		t.Errorf("full tally = %v, want only the key it already had, with 2 calls", got)
	}
	if got := testutil.ToFloat64(metrics.AICalls.WithLabelValues(aiusage.LaneLore, "google", aiOK)); got != before+1 {
		t.Errorf("the dropped key must still reach Prometheus: %v, want %v", got, before+1)
	}
}

// TestAIUsageMetricLabels: the AI metrics carry no label but lane, provider, outcome and kind.
func TestAIUsageMetricLabels(t *testing.T) {
	aiUsageReset(t)
	aiCount(-1001234, aiusage.LaneBrief, "google", aiOK, aiTokens{Input: 1, Output: 1, CacheRead: 1, CacheWrite: 1})
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, family := range families {
		if !strings.HasPrefix(family.GetName(), "xenobot_ai_") {
			continue
		}
		seen++
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if !slices.Contains([]string{"lane", "provider", "outcome", "kind"}, label.GetName()) {
					t.Errorf("%s has label %q", family.GetName(), label.GetName())
				}
			}
		}
	}
	if seen != 2 {
		t.Errorf("AI metric families = %d, want 2", seen)
	}
}

// TestAIUsageLanesAreListed: every lane a call site passes is a constant of aiusage, so it is in
// aiusage.Lanes, and every listed lane has a call site.
func TestAIUsageLanesAreListed(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var parsed []*ast.File
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		parsed = append(parsed, file)
	}
	lanesUsed := map[string]bool{}
	constant := func(e ast.Expr) (string, bool) {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok {
			return "", false
		}
		pkg, ok := sel.X.(*ast.Ident)
		return sel.Sel.Name, ok && pkg.Name == "aiusage" && strings.HasPrefix(sel.Sel.Name, "Lane")
	}
	aliases := map[string]bool{}
	for _, file := range parsed {
		ast.Inspect(file, func(n ast.Node) bool {
			if spec, ok := n.(*ast.ValueSpec); ok {
				for i, value := range spec.Values {
					if name, ok := constant(value); ok {
						aliases[spec.Names[i].Name] = true
						lanesUsed[name] = true
					}
				}
			}
			return true
		})
	}
	// Which argument is the lane.
	laneArgs := map[string]int{"aiCount": 1, "aiCountCall": 2, "aiCountJev": 2, "chatRitualGuardLine": 2}
	check := func(e ast.Expr) {
		if name, ok := constant(e); ok {
			lanesUsed[name] = true
			return
		}
		switch v := e.(type) {
		case *ast.Ident:
			if aliases[v.Name] || v.Name == "lane" {
				return
			}
		case *ast.SelectorExpr:
			if v.Sel.Name == "Lane" { // passed on from a chatCall or a guard spec
				return
			}
		}
		t.Errorf("%s: a lane that is no aiusage constant", fset.Position(e.Pos()))
	}
	for _, file := range parsed {
		ast.Inspect(file, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.KeyValueExpr:
				if key, ok := v.Key.(*ast.Ident); ok && key.Name == "Lane" {
					check(v.Value)
				}
			case *ast.CallExpr:
				if fn, ok := v.Fun.(*ast.Ident); ok {
					if i, ok := laneArgs[fn.Name]; ok {
						check(v.Args[i])
					}
				}
			}
			return true
		})
	}
	// The daily memory's lanes are listed ahead of their call sites; each leaves this list with its first one.
	for _, pending := range []string{"LaneDays", "LanePlan"} {
		if lanesUsed[pending] {
			t.Errorf("%s has a call site now: take it off the pending list", pending)
		}
		lanesUsed[pending] = true
	}
	if len(lanesUsed) != len(aiusage.Lanes) {
		t.Errorf("call sites use %d lanes, aiusage.Lanes holds %d: %v", len(lanesUsed), len(aiusage.Lanes), lanesUsed)
	}
}

// TestAIUsageNeverSent: an error a client returns before it sends anything counts no call.
func TestAIUsageNeverSent(t *testing.T) {
	ctx := context.Background()
	cl := &claude.Client{APIKey: "k", Model: "claude-test-1", Endpoint: "://bad"}
	gem := &gemini.Client{APIKey: "k", Model: gemini.DefaultEmbedModel, Endpoint: "://bad"}
	fl := &featherless.Client{APIKey: "k", Model: featherlessModTestModel, Endpoint: "://bad"}
	errs := map[string]error{}
	_, errs["claude not configured"] = (&claude.Client{}).Converse(ctx, claude.ConverseRequest{})
	_, errs["claude incomplete"] = cl.Converse(ctx, claude.ConverseRequest{})
	_, errs["claude no names"] = cl.ClassifyNames(ctx, claude.Names{})
	_, errs["claude build"] = cl.Converse(ctx, claude.ConverseRequest{Static: "s", User: "u", MaxTokens: 1})
	_, errs["gemini incomplete"] = gem.Generate(ctx, gemini.Request{})
	_, errs["gemini build"] = gem.Generate(ctx, gemini.Request{Static: "s", User: "u", MaxTokens: 1})
	_, errs["embed empty"] = gem.Embed(ctx, " ", 0)
	_, errs["embed dimension"] = gem.Embed(ctx, "x", 1<<20)
	_, errs["featherless incomplete"] = fl.Converse(ctx, featherless.ConverseRequest{})
	_, errs["featherless build"] = fl.Converse(ctx, featherless.ConverseRequest{Static: "s", User: "u", MaxTokens: 1})
	_, errs["featherless no names"] = fl.ClassifyNames(ctx, featherless.Names{})
	_, errs["jev build"] = jev.Client{Endpoint: "://bad"}.Decide(ctx, jev.State{})
	for name, err := range errs {
		if err == nil || !aiNeverSent(err) {
			t.Errorf("%s: %v counts as sent", name, err)
		}
	}
	if aiNeverSent(errors.New("connection reset")) {
		t.Error("another error counts as never sent")
	}
}

// TestAIUsageFlushWarnings: a full tally is reported once per flush as a number, and a failed write
// by its database error class without the error's values.
func TestAIUsageFlushWarnings(t *testing.T) {
	chat := uniqueModuleChatID()
	aiUsageReset(t, chat)
	hook := captureLogs(t, log.WarnLevel)
	chatSwap(t, &aiUsageMaxKeys, 1)
	chatSwap(t, &aiUsageAdd, func(context.Context, time.Time, []aiusage.Row) error {
		return fmt.Errorf("add: %w", &pgconn.PgError{Code: "23505", Detail: "Key (chat_id)=(-100777) already exists."})
	})
	for _, lane := range []string{aiusage.LaneBrief, aiusage.LaneLore, aiusage.LaneChime} {
		aiCount(chat, lane, "google", aiOK, aiTokens{})
	}
	aiUsageFlush(context.Background())
	var lines []string
	for _, entry := range hook.AllEntries() {
		lines = append(lines, entry.Message)
	}
	got := strings.Join(lines, "\n")
	if len(lines) != 2 || !strings.Contains(got, "2 calls") || !strings.Contains(got, "SQLSTATE 23505") || strings.Contains(got, "-100777") {
		t.Errorf("warnings = %q, want the dropped number and the SQLSTATE alone", got)
	}
	aiUsageTake()
	hook.Reset()
	aiUsageFlush(context.Background())
	if len(hook.AllEntries()) != 0 {
		t.Errorf("an empty flush warned again: %v", hook.LastEntry().Message)
	}
}

// TestShowsUpWorkerSurvivesAPanic: a panic in one tick leaves the loop running.
func TestShowsUpWorkerSurvivesAPanic(t *testing.T) {
	env := newChatEnv(t)
	aiUsageReset(t, env.chatID)
	StopShowsUpWorkerForTest()
	t.Cleanup(StopShowsUpWorkerForTest)
	chatSwap(t, &showsUpTick, 10*time.Millisecond)
	var ticks atomic.Int64
	recovered := make(chan struct{})
	chatSwap(t, &aiUsageAdd, func(context.Context, time.Time, []aiusage.Row) error {
		switch ticks.Add(1) {
		case 1:
			aiCount(env.chatID, aiusage.LaneBrief, "google", aiOK, aiTokens{}) // for the next tick
			panic("tick")
		case 2:
			close(recovered)
		}
		return nil
	})
	aiCount(env.chatID, aiusage.LaneBrief, "google", aiOK, aiTokens{})
	StartShowsUpWorker(env.bot)
	select {
	case <-recovered:
	case <-time.After(5 * time.Second):
		t.Fatal("no tick ran after the one that panicked")
	}
}
