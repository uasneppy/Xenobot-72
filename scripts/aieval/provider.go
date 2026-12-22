package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/claude"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/featherless"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/gemini"
)

// maxOutputTokens is the output cap of a conversation request (chatMaxOutputTokens in xenobot/modules).
const maxOutputTokens = 2000

// request and reply are one conversation call, whatever the provider.
type request struct {
	Static, Dynamic, Background, User string
}

type reply struct {
	text               string
	refused, truncated bool
}

type converse func(context.Context, request) (reply, error)

// providers are the bot's providers with the variable that holds each key and the bot's default model.
var providers = map[string]struct {
	keyName, defaultModel string
	validModel            func(string) bool
}{
	"anthropic":   {"ANTHROPIC_API_KEY", claude.DefaultModel, claude.ValidModel},
	"google":      {"GEMINI_API_KEY", gemini.DefaultModel, gemini.ValidModel},
	"featherless": {"FEATHERLESS_API_KEY", "", featherless.ValidModel},
}

// over joins a client's call with the mapping of its request and its answer.
func over[In, Out any](call func(context.Context, In) (Out, error), in func(request) In, out func(Out) reply) converse {
	return func(ctx context.Context, r request) (reply, error) {
		answer, err := call(ctx, in(r))
		if err != nil {
			return reply{}, err
		}
		return out(answer), nil
	}
}

// newConverse calls the bot's own client of a provider, mapped as the bot maps it.
func newConverse(name, endpoint, key, model string) converse {
	switch name {
	case "google":
		return over((&gemini.Client{Endpoint: endpoint, APIKey: key, Model: model}).Generate,
			func(r request) gemini.Request {
				return gemini.Request{Static: r.Static, Dynamic: r.Dynamic, User: r.User, Background: r.Background, MaxTokens: maxOutputTokens}
			},
			func(o *gemini.Reply) reply {
				return reply{o.Text, o.Outcome == gemini.OutcomeRefused, o.Outcome == gemini.OutcomeTruncated}
			})
	case "featherless":
		return over((&featherless.Client{Endpoint: endpoint, APIKey: key, Model: model}).Converse,
			func(r request) featherless.ConverseRequest {
				return featherless.ConverseRequest{Static: r.Static, Dynamic: r.Dynamic, User: r.User, Background: r.Background, MaxTokens: maxOutputTokens}
			},
			func(o *featherless.Reply) reply {
				return reply{o.Text, o.Outcome == featherless.OutcomeRefused, o.Outcome == featherless.OutcomeTruncated}
			})
	default:
		return over((&claude.Client{Endpoint: endpoint, APIKey: key, Model: model}).Converse,
			func(r request) claude.ConverseRequest {
				return claude.ConverseRequest{Static: r.Static, Dynamic: r.Dynamic, User: r.User, Background: r.Background, MaxTokens: maxOutputTokens}
			},
			func(o *claude.Reply) reply {
				return reply{o.Text, o.Outcome == claude.OutcomeRefused, o.Outcome == claude.OutcomeTruncated}
			})
	}
}

// emptyAnswer reports a call that finished with no visible text: the model's fault, not an outage.
func emptyAnswer(err error) bool {
	return errors.Is(err, claude.ErrEmptyAnswer) || errors.Is(err, gemini.ErrEmptyAnswer) || errors.Is(err, featherless.ErrEmptyAnswer)
}

// failure names a failed call by its status alone, never the provider's message, and says whether the key
// was refused.
func failure(err error) (class string, keyRejected bool) {
	var (
		claudeErr      *claude.HTTPError
		geminiErr      *gemini.HTTPError
		featherlessErr *featherless.HTTPError
	)
	switch {
	case errors.As(err, &claudeErr):
		return fmt.Sprintf("status %d", claudeErr.Status), claudeErr.KeyRejected()
	case errors.As(err, &geminiErr):
		return fmt.Sprintf("status %d", geminiErr.Status), geminiErr.KeyRejected()
	case errors.As(err, &featherlessErr):
		return fmt.Sprintf("status %d", featherlessErr.Status), featherlessErr.KeyRejected()
	}
	return "no readable answer", false
}
