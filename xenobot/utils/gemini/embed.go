package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

const (
	// DefaultEmbedModel is the default embedding model (CHAT_EMBED_MODEL).
	DefaultEmbedModel = "gemini-embedding-001"
	// EmbedDim is the embedding length every stored vector has.
	EmbedDim = 768
	// maxEmbedDim bounds a caller-requested dimension.
	maxEmbedDim = 2048
)

type embedContent struct {
	Parts []systemPart `json:"parts"`
}

type embedBody struct {
	Model                string       `json:"model"`
	Content              embedContent `json:"content"`
	OutputDimensionality int          `json:"outputDimensionality"`
}

type embedReply struct {
	Embedding *struct {
		Values []float32 `json:"values"`
	} `json:"embedding"`
	UsageMetadata *struct {
		PromptTokenCount int `json:"promptTokenCount"`
	} `json:"usageMetadata"`
}

// Embed returns the embedding of text from the configured model: one embedContent call on
// the same key-in-header, no-redirect transport as Generate. dim <= 0 means EmbedDim. The
// request carries only the model, the text and the dimension. An answer whose values are
// not exactly dim numbers is an error wrapping ErrNoReply.
func (c *Client) Embed(ctx context.Context, text string, dim int) ([]float32, error) {
	values, _, err := c.EmbedWithUsage(ctx, text, dim)
	return values, err
}

// EmbedWithUsage is Embed that also reports the input tokens of the answer, 0 when it names none.
func (c *Client) EmbedWithUsage(ctx context.Context, text string, dim int) ([]float32, int, error) {
	if c.APIKey == "" {
		return nil, 0, ErrNotConfigured
	}
	if !ValidModel(c.Model) {
		return nil, 0, ErrInvalidModel
	}
	if dim <= 0 {
		dim = EmbedDim
	}
	if dim > maxEmbedDim {
		return nil, 0, notSent(errors.New("gemini: embed: dimension out of range"))
	}
	if strings.TrimSpace(text) == "" {
		return nil, 0, notSent(errors.New("gemini: embed: empty text"))
	}

	payload, err := json.Marshal(embedBody{
		Model:                "models/" + c.Model,
		Content:              embedContent{Parts: []systemPart{{Text: text}}},
		OutputDimensionality: dim,
	})
	if err != nil {
		return nil, 0, notSent(errors.New("gemini: embed: encode request"))
	}

	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	target := c.baseURL() + "/v1beta/models/" + url.PathEscape(c.Model) + ":embedContent"
	body, err := c.exec(ctx, target, payload)
	if err != nil {
		return nil, 0, err
	}
	var reply embedReply
	decodeErr := json.Unmarshal(body, &reply)
	tokens := 0
	if reply.UsageMetadata != nil {
		tokens = reply.UsageMetadata.PromptTokenCount
	}
	if decodeErr != nil || reply.Embedding == nil || len(reply.Embedding.Values) != dim {
		return nil, tokens, fmt.Errorf("%w: embed: reply holds no usable embedding", ErrNoReply)
	}
	return reply.Embedding.Values, tokens, nil
}
