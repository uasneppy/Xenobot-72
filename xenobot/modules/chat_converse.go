package modules

import (
	"context"
	"errors"
	"net/http"
	"time"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/featherless"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/gemini"
)

// The one place a provider call is made and measured. Every lane (conversation, brief, reaction,
// inspect, referendum, tie-breaker) goes through chatConverse, so the vision fallback, the
// duration and token log and the empty-answer rule exist once.

// chatCall names the lane (an aiusage.Lane constant) and the chat of one provider call, for the log
// line and the usage counts.
type chatCall struct {
	Lane   string
	ChatID int64
}

// chatEmptyAnswer reports whether err is a provider answer that finished normally with no visible
// text (reasoning that used the whole output budget, a blank completion). It is a capacity signal,
// not a provider fault: the caller shows its malfunction line, but nothing counts it against the
// provider's breaker.
func chatEmptyAnswer(err error) bool {
	return errors.Is(err, claude.ErrEmptyAnswer) || errors.Is(err, gemini.ErrEmptyAnswer) || errors.Is(err, featherless.ErrEmptyAnswer)
}

// chatModelName is the model a request to provider asks for, for the log line: the request's own for
// Anthropic when it names one, otherwise the configured one.
func chatModelName(provider, requested string) string {
	cfg := config.AppConfig
	if cfg == nil {
		return ""
	}
	switch provider {
	case chatconv.ProviderGoogle:
		return cfg.ChatGeminiModel
	case chatconv.ProviderFeatherless:
		return cfg.ChatFeatherlessModel
	default:
		if requested != "" {
			return requested
		}
		return cfg.ChatAnthropicModel
	}
}

// chatMediaRejected reports whether err is the provider refusing the request's attachments rather
// than failing: a 400 or 413 (a Featherless model also a 422; it may simply not take images) to a
// request that carries some. A password-protected or broken file, a clip it cannot decode and a
// request over its size limit all answer so, and counting them as outages would let one member's file
// pause the provider for the whole group. A rejected key is never that.
func chatMediaRejected(provider string, req chatRequest, err error) bool {
	if len(req.Attachments) == 0 {
		return false
	}
	switch provider {
	case chatconv.ProviderFeatherless:
		return chatIsFeatherlessMediaReject(err)
	case chatconv.ProviderGoogle:
		var gErr *gemini.HTTPError
		return errors.As(err, &gErr) && chatIsRefusedRequest(gErr.Status) && !gErr.KeyRejected()
	default:
		var cErr *claude.HTTPError
		return errors.As(err, &cErr) && chatIsRefusedRequest(cErr.Status) && !cErr.KeyRejected()
	}
}

// chatIsRefusedRequest reports a status that refuses what the request holds.
func chatIsRefusedRequest(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge
}

// chatConverse makes one provider call. When the provider rejects the request's attachments
// (chatMediaRejected), it retries once with every attachment dropped and marks the answer TextOnly:
// the model may simply not take them, but nothing is remembered, so a later request tries its media
// again and an unrelated 400 (context length, an unsupported parameter) never switches media off for
// other chats. The retry's prompt is req.UserNoMedia when the caller built one, so its notes say the
// pictures and audio are unavailable instead of describing attachments that are no longer there. The
// first error is not returned, so it counts toward nothing; only the retry's result does. root is the
// pool's context: a shutdown skips the retry.
func chatConverse(ctx, root context.Context, call chatCall, provider string, req chatRequest) (chatAnswer, error) {
	start := time.Now()
	answer, err := chatRequestProvider(ctx, call, provider, req)
	if err != nil && root.Err() == nil && chatMediaRejected(provider, req, err) {
		log.WithFields(log.Fields{"chat_id": call.ChatID, "lane": call.Lane, "provider": provider}).
			Debugf("[Chat] the provider rejected the attachments (%s), retrying without them", chatErrorClass(err))
		req.Attachments = nil
		if req.UserNoMedia != "" {
			req.User = req.UserNoMedia
		}
		answer, err = chatRequestProvider(ctx, call, provider, req)
		answer.TextOnly = err == nil
	}
	chatLogCall(call, provider, req.Model, time.Since(start), answer, err)
	if err == nil {
		// The reply channel (chatprompt.ReplyNote): a plain-text request asked for its final message between
		// tags, so a plan the model wrote outside them never leaves this function. An answer with no tags, a
		// JSON object for instance, is returned as it came, and any tag the model left unmatched is removed
		// so none is ever shown.
		answer.Text, answer.Tagged = chatprompt.ExtractReply(answer.Text)
		answer.Text = chatPlainNames(chatprompt.StripReplyTags(answer.Text), req.NumberedNames)
	}
	return answer, err
}

// chatRequestProvider sends one request and counts it.
func chatRequestProvider(ctx context.Context, call chatCall, provider string, req chatRequest) (chatAnswer, error) {
	sent := ctx.Err() == nil
	answer, err := chatProviderOf(provider).converse(ctx, req)
	name := aiProviderName(provider)
	var used aiTokens
	if err == nil {
		used = aiTokensOfAnswer(name, answer)
	}
	aiCountCall(sent, call.ChatID, call.Lane, name, err, answer.Outcome == chatRefused, used)
	return answer, err
}

// chatLogCall writes the one line every provider call leaves: lane, provider, model, how long it
// took, the token counts (input, output, cached input, thinking), the outcome and, for an empty
// answer, its finish reason. IDs, numbers and an error class only; never a message, a name, a
// provider message or a key.
func chatLogCall(call chatCall, provider, requested string, took time.Duration, answer chatAnswer, err error) {
	fields := log.Fields{
		"chat_id": call.ChatID, "lane": call.Lane, "provider": provider, "model": chatModelName(provider, requested),
		"duration_ms": took.Milliseconds(),
	}
	if err != nil {
		fields["outcome"] = "error"
		fields["error"] = chatErrorClass(err)
		var gemEmpty *gemini.EmptyAnswerError
		var fEmpty *featherless.EmptyAnswerError
		switch {
		case errors.As(err, &gemEmpty):
			fields["outcome"] = "empty"
			fields["finish"] = gemEmpty.FinishReason
			fields["in"], fields["out"], fields["thoughts"] = gemEmpty.InputTokens, gemEmpty.OutputTokens, gemEmpty.ThoughtsTokens
		case errors.As(err, &fEmpty):
			fields["outcome"] = "empty"
			fields["finish"] = fEmpty.FinishReason
			fields["in"], fields["out"] = fEmpty.InputTokens, fEmpty.OutputTokens
		case chatEmptyAnswer(err):
			fields["outcome"] = "empty"
		}
		log.WithFields(fields).Debug("[Chat] provider call")
		return
	}
	switch answer.Outcome {
	case chatRefused:
		fields["outcome"] = "refused"
	case chatTruncated:
		fields["outcome"] = "truncated"
	default:
		fields["outcome"] = "answered"
	}
	fields["in"], fields["out"] = answer.InputTokens, answer.OutputTokens
	fields["cache_read"], fields["thoughts"] = answer.CacheReadTokens, answer.ThoughtTokens
	fields["cache_write"] = answer.CacheWriteTokens
	if answer.TextOnly {
		fields["text_only"] = true
	}
	log.WithFields(fields).Debug("[Chat] provider call")
}
