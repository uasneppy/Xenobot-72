package gemini

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

// VideoMP4 is the one video type the client sends, and only in a transcription.
const VideoMP4 = "video/mp4"

// lowMediaResolution is the lowest resolution a whole request can ask for.
const lowMediaResolution = "MEDIA_RESOLUTION_LOW"

// TranscribeRequest asks for what is said in one clip: an audio clip of AudioMIMETypes or an MP4 video.
// Instruction is the code-owned system text; the clip is the whole user turn, so it is data only.
type TranscribeRequest struct {
	Instruction string
	Clip        Attachment
	MaxTokens   int
}

type transcriptSchema struct {
	Type       string                       `json:"type"`
	Properties map[string]map[string]string `json:"properties"`
	Required   []string                     `json:"required"`
}

type transcribeConfig struct {
	generationConfig
	ResponseMIMEType string           `json:"responseMimeType"`
	ResponseSchema   transcriptSchema `json:"responseSchema"`
	MediaResolution  string           `json:"mediaResolution,omitempty"`
}

type transcribeBody struct {
	SystemInstruction systemContent    `json:"systemInstruction"`
	Contents          []content        `json:"contents"`
	GenerationConfig  transcribeConfig `json:"generationConfig"`
	SafetySettings    []safetySetting  `json:"safetySettings"`
}

// Transcribe sends one clip and asks for {"transcript": "..."} back. A video is asked for at the lowest
// media resolution. The reply's text is that JSON as the model wrote it; the caller reads it. Errors and
// outcomes are Generate's.
func (c *Client) Transcribe(ctx context.Context, in TranscribeRequest) (*Reply, error) {
	if c.APIKey == "" {
		return nil, ErrNotConfigured
	}
	if !ValidModel(c.Model) {
		return nil, ErrInvalidModel
	}
	video := in.Clip.MIMEType == VideoMP4
	supported := video && len(in.Clip.Data) > 0 && len(in.Clip.Data) <= MaxAudioBytes ||
		in.Clip.IsAudio() && attachmentSupported(in.Clip)
	if !supported {
		return nil, ErrUnsupportedAttachment
	}
	if in.MaxTokens <= 0 || strings.TrimSpace(in.Instruction) == "" {
		return nil, notSent(errors.New("gemini: incomplete request"))
	}

	base := buildBody(Request{Static: in.Instruction, MaxTokens: in.MaxTokens}, c.Options)
	body := transcribeBody{
		SystemInstruction: base.SystemInstruction,
		Contents: []content{{Role: "user", Parts: []part{{InlineData: &inlineData{
			MIMEType: in.Clip.MIMEType, Data: base64.StdEncoding.EncodeToString(in.Clip.Data),
		}}}}},
		GenerationConfig: transcribeConfig{
			generationConfig: base.GenerationConfig,
			ResponseMIMEType: "application/json",
			ResponseSchema: transcriptSchema{
				Type:       "OBJECT",
				Properties: map[string]map[string]string{"transcript": {"type": "STRING"}},
				Required:   []string{"transcript"},
			},
		},
		SafetySettings: base.SafetySettings,
	}
	if video {
		body.GenerationConfig.MediaResolution = lowMediaResolution
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, notSent(errors.New("gemini: encode request"))
	}

	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	data, err := c.exec(ctx, c.baseURL()+"/v1beta/models/"+url.PathEscape(c.Model)+":generateContent", payload)
	if err != nil {
		return nil, err
	}
	reply, err := parseReply(data)
	return reply, withUsage(data, err)
}
