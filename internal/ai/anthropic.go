package ai

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// Anthropic is the optional third provider (Claude via the official SDK).
type Anthropic struct {
	key, model string
	client     anthropic.Client
}

// NewAnthropic configures the Anthropic provider; it is unavailable
// without ANTHROPIC_API_KEY.
func NewAnthropic(c Config) *Anthropic {
	m := c.AnthropicModel
	if m == "" {
		m = "claude-sonnet-5-5"
	}
	a := &Anthropic{key: c.AnthropicKey, model: m}
	if c.AnthropicKey != "" {
		a.client = anthropic.NewClient(option.WithAPIKey(c.AnthropicKey))
	}
	return a
}

func (a *Anthropic) Name() string  { return "anthropic" }
func (a *Anthropic) Model() string { return a.model }

func (a *Anthropic) Check(context.Context) error {
	if a.key == "" {
		return errors.New("falta la clave de Anthropic (Configuración de IA o ANTHROPIC_API_KEY)")
	}
	return nil
}

func (a *Anthropic) Chat(ctx context.Context, system string, msgs []Message, tools []ToolDef) (Reply, error) {
	params := anthropic.MessageNewParams{
		Model:     a.model,
		MaxTokens: 4096,
		System:    []anthropic.TextBlockParam{{Text: system}},
	}
	for _, t := range tools {
		props, _ := t.Parameters["properties"]
		var req []string
		if r, ok := t.Parameters["required"].([]string); ok {
			req = r
		}
		params.Tools = append(params.Tools, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{
			Name: t.Name, Description: anthropic.String(t.Description),
			InputSchema: anthropic.ToolInputSchemaParam{Properties: props, Required: req},
		}})
	}
	for i := 0; i < len(msgs); i++ {
		m := msgs[i]
		switch m.Role {
		case "user":
			params.Messages = append(params.Messages, anthropic.NewUserMessage(anthropic.NewTextBlock(m.Content)))
		case "assistant":
			var blocks []anthropic.ContentBlockParamUnion
			if m.Content != "" {
				blocks = append(blocks, anthropic.NewTextBlock(m.Content))
			}
			for _, tc := range m.ToolCalls {
				var input any
				_ = json.Unmarshal(orEmptyObj(tc.Args), &input)
				blocks = append(blocks, anthropic.NewToolUseBlock(tc.ID, input, tc.Name))
			}
			params.Messages = append(params.Messages, anthropic.NewAssistantMessage(blocks...))
		case "tool":
			// Consecutive tool results go in one user message.
			var blocks []anthropic.ContentBlockParamUnion
			for ; i < len(msgs) && msgs[i].Role == "tool"; i++ {
				blocks = append(blocks, anthropic.NewToolResultBlock(msgs[i].ToolCallID, msgs[i].Content, false))
			}
			i--
			params.Messages = append(params.Messages, anthropic.NewUserMessage(blocks...))
		}
	}
	resp, err := a.client.Messages.New(ctx, params)
	if err != nil {
		return Reply{}, err
	}
	var r Reply
	for _, b := range resp.Content {
		switch b.Type {
		case "text":
			r.Text += b.AsText().Text
		case "tool_use":
			tu := b.AsToolUse()
			r.ToolCalls = append(r.ToolCalls, ToolCall{ID: tu.ID, Name: tu.Name, Args: tu.Input})
		}
	}
	return r, nil
}

func (a *Anthropic) JSON(ctx context.Context, system, prompt string, _ map[string]any) (json.RawMessage, error) {
	r, err := a.Chat(ctx, system, []Message{{Role: "user", Content: prompt + "\n\nResponde solo con el objeto JSON."}}, nil)
	if err != nil {
		return nil, err
	}
	return ExtractJSON(r.Text)
}
