package modules

import (
	"context"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/jev"
)

// The TypeSafe request, its questions and the reading of the answer live in the leaf
// package xenobot/utils/jev, which scripts/aieval shares. What stays here is what the
// bot chooses: the key, the model version and the client.
const aispamJevModel = jev.DefaultModel

// Swappable so tests can point at an httptest server; nothing else sets them.
var (
	aispamJevEndpoint = jev.DefaultEndpoint
	aispamHTTPClient  = jev.NewHTTPClient()
)

// What the model is asked to judge, and its answer.
type (
	aispamState        = jev.State
	aispamChatState    = jev.ChatState
	aispamSenderState  = jev.SenderState
	aispamMessageState = jev.MessageState
	aispamJevQuestion  = jev.Question
	aispamVerdict      = jev.Verdict
)

// aispamJevDecide asks the model to judge one message, with the model version of
// AISPAM_MODEL. Any failure returns an error and no verdict, and the caller fails open.
// state is an aispamState for /aispam and a raidAIState for the raid-only text check,
// which sends less (WR-03).
func aispamJevDecide(ctx context.Context, apiKey string, state any) (*aispamVerdict, error) {
	model := config.AppConfig.AISpamModel
	if model == "" {
		model = aispamJevModel
	}
	return jev.Client{
		HTTP:     aispamHTTPClient,
		Endpoint: aispamJevEndpoint,
		Key:      apiKey,
		Model:    model,
	}.Decide(ctx, state)
}
