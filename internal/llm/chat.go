package llm

import (
	"context"
	"encoding/json"
	"fmt"
)

type Tool struct {
	Type     string             `json:"type"`
	Function FunctionDefinition `json:"function"`
}
type FunctionDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Parameters  any    `json:"parameters"`
}
type ToolCall struct {
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Function FunctionCall `json:"function"`
}
type FunctionCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolName   string     `json:"tool_name,omitempty"`
}
type ChatClient interface {
	Chat(context.Context, string, []Message, []Tool) (Message, Usage, error)
}

func (c *OllamaClient) Chat(ctx context.Context, model string, messages []Message, tools []Tool) (Message, Usage, error) {
	var result struct {
		Message         Message `json:"message"`
		PromptEvalCount int     `json:"prompt_eval_count"`
		EvalCount       int     `json:"eval_count"`
	}
	payload := map[string]any{"model": model, "messages": messages, "stream": false, "tools": tools}
	if err := postJSON(ctx, c.httpClient, c.endpoint, "", payload, &result); err != nil {
		return Message{}, Usage{}, err
	}
	msg, err := validateMessage(result.Message)
	return msg, Usage{InputTokens: result.PromptEvalCount, OutputTokens: result.EvalCount}, err
}
func (c *VLLMClient) Chat(ctx context.Context, model string, messages []Message, tools []Tool) (Message, Usage, error) {
	// OpenAI-compatible servers encode function arguments as JSON strings.
	wire := make([]Message, len(messages))
	copy(wire, messages)
	for i := range wire {
		wire[i].ToolCalls = append([]ToolCall(nil), wire[i].ToolCalls...)
		for j := range wire[i].ToolCalls {
			tc := &wire[i].ToolCalls[j]
			tc.Type = "function"
			tc.Function.Arguments, _ = json.Marshal(string(tc.Function.Arguments))
		}
	}
	payload := map[string]any{"model": model, "messages": wire, "stream": false}
	if len(tools) > 0 {
		payload["tools"] = tools
		payload["tool_choice"] = "auto"
	}
	var result struct {
		Choices []struct {
			Message Message `json:"message"`
		} `json:"choices"`
		Usage openAIUsage `json:"usage"`
	}
	if err := postJSON(ctx, c.httpClient, c.endpoint, c.apiKey, payload, &result); err != nil {
		return Message{}, Usage{}, err
	}
	if len(result.Choices) == 0 {
		return Message{}, Usage{}, ErrEmptyResponse
	}
	msg := result.Choices[0].Message
	for i := range msg.ToolCalls {
		raw := msg.ToolCalls[i].Function.Arguments
		var value string
		if len(raw) > 0 && raw[0] == '"' {
			if err := json.Unmarshal(raw, &value); err != nil {
				return Message{}, Usage{}, err
			}
			msg.ToolCalls[i].Function.Arguments = json.RawMessage(value)
		}
	}
	msg, err := validateMessage(msg)
	return msg, result.Usage.Usage(), err
}
func validateMessage(msg Message) (Message, error) {
	if msg.Content == "" && len(msg.ToolCalls) == 0 {
		return Message{}, ErrEmptyResponse
	}
	if len(msg.ToolCalls) > 3 {
		return Message{}, fmt.Errorf("too many tool calls")
	}
	for _, tc := range msg.ToolCalls {
		if !json.Valid(tc.Function.Arguments) {
			return Message{}, fmt.Errorf("invalid tool arguments")
		}
	}
	msg.Role = "assistant"
	return msg, nil
}
