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
}

// Embed returns the embedding of text from the configured model: one embedContent call on
// the same key-in-header, no-redirect transport as Generate. dim <= 0 means EmbedDim. The
// request carries only the model, the text and the dimension. An answer whose values are
// not exactly dim numbers is an error wrapping ErrNoReply.
func (c *Client) Embed(ctx context.Context, text string, dim int) ([]float32, error) {
	if c.APIKey == "" {
		return nil, ErrNotConfigured
	}
	if !ValidModel(c.Model) {
		return nil, ErrInvalidModel
	}
	if dim <= 0 {
		dim = EmbedDim
	}
	if dim > maxEmbedDim {
		return nil, errors.New("gemini: embed: dimension out of range")
	}
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("gemini: embed: empty text")
	}

	payload, err := json.Marshal(embedBody{
		Model:                "models/" + c.Model,
		Content:              embedContent{Parts: []systemPart{{Text: text}}},
		OutputDimensionality: dim,
	})
	if err != nil {
		return nil, errors.New("gemini: embed: encode request")
	}

	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	target := c.baseURL() + "/v1beta/models/" + url.PathEscape(c.Model) + ":embedContent"
	body, err := c.exec(ctx, target, payload)
	if err != nil {
		return nil, err
	}
	var reply embedReply
	if json.Unmarshal(body, &reply) != nil || reply.Embedding == nil || len(reply.Embedding.Values) != dim {
		return nil, fmt.Errorf("%w: embed: reply holds no usable embedding", ErrNoReply)
	}
	return reply.Embedding.Values, nil
}
