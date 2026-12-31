package modules

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatreply"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/featherless"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/gemini"
)

// The request of one conversation turn and the one interface every provider sits behind, so the
// runtime never branches on the provider.

// chatMaxOutputTokens is the output cap of a conversation request on both providers. Thinking
// tokens count against it, which is why it is far above the visible reply.
const chatMaxOutputTokens = 2000

// chatOutcome is how a provider answer ended.
type chatOutcome int

const (
	// chatAnswered is a complete answer.
	chatAnswered chatOutcome = iota
	// chatRefused is the provider declining to answer.
	chatRefused
	// chatTruncated is an answer cut by the output cap that still has text.
	chatTruncated
)

// chatRequest is one turn as every provider takes it.
type chatRequest struct {
	Static  string
	Dynamic string
	User    string
	// MaxTokens is the output cap; 0 means chatMaxOutputTokens.
	MaxTokens int
	// Attachments holds validated inline images, PDFs and (Google only) audio clips for the user turn.
	Attachments []chatAttachment
	// UserNoMedia, when set, is the User text to send if the provider rejects the attachments and the
	// request is sent again without them: the same turn, with notes that say the pictures and the audio
	// are not available instead of describing attachments that are no longer there. Empty keeps User.
	UserNoMedia string
	// Background is the cacheable context block that precedes the user turn (the group's lore today); empty
	// sends none. Every retry that copies the request keeps it as it is.
	Background string
	// NumberedNames is the plain name behind each name the request numbers; chatConverse writes the plain one into
	// the answer. No provider gets it. A lane whose answer is JSON does that itself, once it is parsed.
	NumberedNames map[string]string
	// Model asks Anthropic for another model than the configured one (the daily memory writer's);
	// empty is the configured one. Google and Featherless ignore it.
	Model string
	// Timeout bounds the call for a request that needs longer than the provider client's own limit; 0 is
	// the client's.
	Timeout time.Duration
	// WebSearches offers the provider's web search tool with this many searches at most (Anthropic only).
	WebSearches int
}

// maxTokens is the request's output cap.
func (r chatRequest) maxTokens() int {
	if r.MaxTokens > 0 {
		return r.MaxTokens
	}
	return chatMaxOutputTokens
}

// chatAnswer is what the runtime reads from a provider.
type chatAnswer struct {
	Text         string
	Outcome      chatOutcome
	InputTokens  int
	OutputTokens int
	// CacheReadTokens is the part of InputTokens served from the provider's prompt cache.
	CacheReadTokens int
	// CacheWriteTokens is the part of InputTokens the provider wrote to its prompt cache (Anthropic).
	CacheWriteTokens int
	// ThoughtTokens is the thinking the provider billed on top of OutputTokens (Gemini).
	ThoughtTokens int
	// Tagged is set when the text is what the model put between the reply tags.
	Tagged bool
	// TextOnly is set when the answer came from a retry that dropped the request's images.
	TextOnly bool
	// Searches is the number of web searches billed, SearchFailed reports that every one tried failed, and
	// Sources are the pages the answer cites.
	Searches     int
	SearchFailed bool
	Sources      []chatSource
}

// chatProvider is one provider's conversation call.
type chatProvider interface {
	converse(ctx context.Context, req chatRequest) (chatAnswer, error)
}

var (
	// chatAnthropicEndpoint, chatGeminiEndpoint and chatFeatherlessEndpoint are the provider
	// hosts; variables only so a test can point them at an httptest server.
	chatAnthropicEndpoint   = claude.DefaultEndpoint
	chatGeminiEndpoint      = gemini.DefaultEndpoint
	chatFeatherlessEndpoint = featherless.DefaultEndpoint
	// chatProviderHTTP is the transport of every provider; nil is each client's own.
	chatProviderHTTP *http.Client
)

// chatProviderFor returns the adapter of a provider with this server's key and model.
func chatProviderFor(provider string) chatProvider {
	cfg := config.AppConfig
	switch provider {
	case chatconv.ProviderGoogle:
		return chatGeminiProvider{client: &gemini.Client{
			Endpoint: chatGeminiEndpoint, APIKey: cfg.GeminiAPIKey, Model: cfg.ChatGeminiModel, HTTP: chatProviderHTTP,
		}}
	case chatconv.ProviderFeatherless:
		return chatFeatherlessProvider{client: &featherless.Client{
			Endpoint: chatFeatherlessEndpoint, APIKey: cfg.FeatherlessAPIKey, Model: cfg.ChatFeatherlessModel, HTTP: chatProviderHTTP,
		}}
	default:
		return chatAnthropicProvider{client: &claude.Client{
			Endpoint: chatAnthropicEndpoint, APIKey: cfg.AnthropicAPIKey, Model: cfg.ChatAnthropicModel, HTTP: chatProviderHTTP,
		}}
	}
}

type chatAnthropicProvider struct{ client *claude.Client }

func (p chatAnthropicProvider) converse(ctx context.Context, req chatRequest) (chatAnswer, error) {
	var attachments []claude.ConverseAttachment
	for _, a := range req.Attachments {
		if a.isAudio() {
			// The Messages API has no audio input and one audio block fails the whole call, so a clip
			// never reaches this adapter (it is not downloaded for this provider either).
			continue
		}
		attachments = append(attachments, claude.ConverseAttachment{MIMEType: a.MIMEType, Data: a.Data})
	}
	client := p.client
	if req.Model != "" {
		override := *client
		override.Model = req.Model
		client = &override
	}
	reply, err := client.Converse(ctx, claude.ConverseRequest{
		Static: req.Static, Dynamic: req.Dynamic, User: req.User, Background: req.Background, MaxTokens: req.maxTokens(), Attachments: attachments,
		Timeout: req.Timeout, WebSearches: req.WebSearches,
	})
	if err != nil {
		return chatAnswer{}, err
	}
	answer := chatAnswerOf(reply.Text, reply.Outcome == claude.OutcomeRefused, reply.Outcome == claude.OutcomeTruncated,
		reply.InputTokens, reply.OutputTokens)
	answer.CacheReadTokens = reply.CacheReadTokens
	answer.CacheWriteTokens = reply.CacheCreationTokens
	answer.Searches, answer.SearchFailed, answer.Sources = reply.Searches, reply.SearchFailed, reply.Sources
	return answer, nil
}

type chatGeminiProvider struct{ client *gemini.Client }

func (p chatGeminiProvider) converse(ctx context.Context, req chatRequest) (chatAnswer, error) {
	var attachments []gemini.Attachment
	for _, a := range req.Attachments {
		attachments = append(attachments, gemini.Attachment{MIMEType: a.MIMEType, Data: a.Data})
	}
	reply, err := p.client.Generate(ctx, gemini.Request{
		Static: req.Static, Dynamic: req.Dynamic, User: req.User, Background: req.Background, MaxTokens: req.maxTokens(), Attachments: attachments,
		Timeout: req.Timeout,
	})
	if err != nil {
		return chatAnswer{}, err
	}
	answer := chatAnswerOf(reply.Text, reply.Outcome == gemini.OutcomeRefused, reply.Outcome == gemini.OutcomeTruncated,
		reply.InputTokens, reply.OutputTokens)
	answer.CacheReadTokens = reply.CacheReadTokens
	answer.ThoughtTokens = reply.ThoughtsTokens
	return answer, nil
}

type chatFeatherlessProvider struct{ client *featherless.Client }

func (p chatFeatherlessProvider) converse(ctx context.Context, req chatRequest) (chatAnswer, error) {
	var images []featherless.Image
	for _, a := range req.Attachments {
		if a.MIMEType == "image/jpeg" || a.MIMEType == "image/png" || a.MIMEType == "image/webp" {
			images = append(images, featherless.Image{MIMEType: a.MIMEType, Data: a.Data})
		}
	}
	reply, err := p.client.Converse(ctx, featherless.ConverseRequest{
		Static: req.Static, Dynamic: req.Dynamic, User: req.User, Background: req.Background, MaxTokens: req.maxTokens(), Images: images,
		Timeout: req.Timeout,
	})
	if err != nil {
		return chatAnswer{}, err
	}
	answer := chatAnswerOf(reply.Text, reply.Outcome == featherless.OutcomeRefused, reply.Outcome == featherless.OutcomeTruncated,
		reply.InputTokens, reply.OutputTokens)
	answer.CacheReadTokens = reply.CacheReadTokens
	return answer, nil
}

// chatAnswerOf builds the runtime's answer from a provider's reply.
func chatAnswerOf(text string, refused, truncated bool, input, output int) chatAnswer {
	answer := chatAnswer{Text: text, Outcome: chatAnswered, InputTokens: input, OutputTokens: output}
	switch {
	case refused:
		answer.Outcome = chatRefused
	case truncated:
		answer.Outcome = chatTruncated
	}
	return answer
}

// chatErrorClass names a provider error for a log line and the breaker: the HTTP status and the
// error type or status, never the message, which can quote the request.
func chatErrorClass(err error) string {
	var claudeErr *claude.HTTPError
	if errors.As(err, &claudeErr) {
		return "HTTP " + strconv.Itoa(claudeErr.Status) + " " + claudeErr.Type
	}
	var geminiErr *gemini.HTTPError
	if errors.As(err, &geminiErr) {
		return "HTTP " + strconv.Itoa(geminiErr.Status) + " " + geminiErr.GRPCStatus
	}
	var featherlessErr *featherless.HTTPError
	if errors.As(err, &featherlessErr) {
		return strings.TrimSpace("HTTP " + strconv.Itoa(featherlessErr.Status) + " " + featherlessErr.Type)
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case chatEmptyAnswer(err):
		return "empty answer"
	case errors.Is(err, claude.ErrNoReply), errors.Is(err, gemini.ErrNoReply), errors.Is(err, featherless.ErrNoReply):
		return "no reply"
	}
	return "transport error"
}

// chatProviderSpan says whether err calls for a pause of the provider for every group, and for
// how long: a rejected key or account, a 429 whose retry delay is over 2 s (at most 5 minutes) and
// Gemini's per-day quota.
func chatProviderSpan(err error) time.Duration {
	var claudeErr *claude.HTTPError
	if errors.As(err, &claudeErr) {
		if claudeErr.KeyRejected() {
			return memberReqAIKeyPause
		}
		if claudeErr.Status == http.StatusTooManyRequests && claudeErr.RetryDelay > memberReqAILongRateLimit {
			return min(claudeErr.RetryDelay, memberReqAIMaxPause)
		}
		return 0
	}
	var geminiErr *gemini.HTTPError
	if errors.As(err, &geminiErr) {
		if geminiErr.KeyRejected() {
			return memberReqAIKeyPause
		}
		if geminiErr.Status == http.StatusTooManyRequests {
			if geminiErr.DailyQuota {
				return memberReqAIMaxPause
			}
			if geminiErr.RetryDelay > memberReqAILongRateLimit {
				return min(geminiErr.RetryDelay, memberReqAIMaxPause)
			}
		}
		return 0
	}
	var featherlessErr *featherless.HTTPError
	if errors.As(err, &featherlessErr) {
		if featherlessErr.KeyRejected() {
			return memberReqAIKeyPause
		}
		if featherlessErr.Status == http.StatusTooManyRequests && featherlessErr.RetryDelay > memberReqAILongRateLimit {
			return min(featherlessErr.RetryDelay, memberReqAIMaxPause)
		}
	}
	return 0
}

// chatLanguageName is the group language's own name, for the dynamic system text.
func chatLanguageName(ctx context.Context, chatID int64) (code, name string) {
	code = lang.GetGroupLanguage(ctx, chatID)
	name, err := i18n.MustNewTranslator(code).GetString("language_name")
	if err != nil || strings.TrimSpace(name) == "" {
		name = code
	}
	return code, name
}

// chatBuildRequest reads what a turn needs about its group (language, date, voice) and assembles the
// request with chatreply.Assemble, which decides what goes where: the three strings and any validated
// binary attachments. No user ID, username or chat ID is in any of them.
func chatBuildRequest(ctx context.Context, job chatJob, botUsername string, history []chatprompt.Turn, media chatDownloadedMedia) chatRequest {
	code, language := chatLanguageName(ctx, job.chatID)
	now := time.Now().In(chatClock(ctx, job.chatID))
	voice := chatVoiceOfJob(ctx, job)
	trust := chatprompt.TrustUntrusted
	if job.speakerTrusted {
		trust = chatprompt.TrustTrusted
	}
	conversation := chatreply.Conversation{
		Code: code, Language: language, Date: now.Format("2006-01-02"), Now: now, BotUsername: botUsername, Title: job.chatTitle,
		Tone: voice.Tone, Card: voice.Card, Style: voice.ReplyStyle, Trust: trust,
		Days: job.days.View, TodayNotes: job.days.Today, OlderDays: job.days.Older,
		Summary: job.summary, Lore: job.lore, LorebookAlways: job.lorebookAlways,
		MemoryNotes: job.memoryNotes, RecallChunks: job.recallChunks, KnowledgeChunks: job.kbChunks,
		Rules: job.rules, LorebookHits: job.lorebookHits, History: history, Quoted: job.quoted, Message: job.turn,
		Files: media.Files, ActiveFloor: job.activeFloor, MediaNotes: media.mediaNotes(job.audioSeen),
	}
	if len(media.Attachments) > 0 {
		conversation.HasMedia, conversation.NoMediaNotes = true, media.noMediaNotes(job.audioSeen)
	}
	prompt := chatreply.Assemble(conversation)
	return chatRequest{
		Static: prompt.Static, Dynamic: prompt.Dynamic, User: prompt.User, UserNoMedia: prompt.UserNoMedia,
		Background: prompt.Background, Attachments: media.Attachments, NumberedNames: job.numberedNames,
	}
}

// chatBackgroundOf is the cacheable user Background (see chatreply.Background).
func chatBackgroundOf(days chatprompt.DaysView, summary string, lore []string, always []chatprompt.LorebookItem) string {
	return chatreply.Background(days, summary, lore, always)
}
