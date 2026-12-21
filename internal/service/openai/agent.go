package openai

import (
	"context"
	"encoding/json"
	"errors"

	"strings"
	"time"
)

type Tool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
	Run func(context.Context, string) (string, error) `json:"-"`
}

// QueryTool exposes only a single, bounded text argument.
func QueryTool(name, description string, run func(context.Context, string) (string, error)) Tool {
	t := Tool{Type: "function", Run: run}
	t.Function.Name = name
	t.Function.Description = description
	t.Function.Parameters = map[string]any{"type": "object", "properties": map[string]any{"query": map[string]string{"type": "string"}}, "required": []string{"query"}, "additionalProperties": false}
	return t
}

func invoke(ctx context.Context, tools []Tool, call ToolCall) string {
	var args struct {
		Query string `json:"query"`
	}
	if len(call.Function.Arguments) > 2048 || json.Unmarshal([]byte(call.Function.Arguments), &args) != nil || len(args.Query) > 512 || strings.TrimSpace(args.Query) == "" {
		return "Argumen tool tidak valid."
	}
	for _, t := range tools {
		if t.Run != nil && t.Function.Name == call.Function.Name && call.Type == "function" {
			result, err := t.Run(ctx, strings.TrimSpace(args.Query))
			if err != nil {
				return "Tool gagal. Jangan mengarang hasil."
			}
			if len(result) > 4096 {
				return strings.ToValidUTF8(result[:4096], "")
			}
			return result
		}
	}
	return "Tool tidak tersedia."
}

// Agent pins successful rounds to the same provider. Retries and compatibility
// fallbacks share one budget with planning and the final answer.
func (r *Router) Agent(ctx context.Context, preferred string, messages []Message, tools []Tool) (string, error) {
	if r == nil || len(r.providers) == 0 {
		return "", errors.New("provider kosong")
	}
	ctx, cancel := context.WithTimeout(ctx, min(120*time.Second, r.timeout))
	defer cancel()
	index := int((r.next.Add(1) - 1) % uint64(len(r.providers)))
	if preferred != "" {
		for offset := range r.providers {
			candidate := (index + offset) % len(r.providers)
			if r.providers[candidate].Model == preferred {
				index = candidate
				break
			}
		}
	}
	used, failures := 0, 0
	seen := map[string]bool{}
	for attempt := 0; attempt < 5; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if attempt == 4 || used >= 3 {
			tools = nil
		}
		p := r.providers[index]
		msg, err := New(p.BaseURL, p.APIKey, p.Model, r.timeout).complete(ctx, messages, tools, 1536)
		if err != nil {
			var status *httpStatusError
			if len(tools) > 0 && used == 0 && errors.As(err, &status) && (status.StatusCode == 400 || status.StatusCode == 422) {
				tools = nil
				continue
			}
			if shouldFailover(err) && failures+1 < len(r.providers) {
				failures++
				index = (index + 1) % len(r.providers)
				continue
			}
			return "", err
		}
		if len(msg.ToolCalls) == 0 {
			return msg.Content, nil
		}
		if len(tools) == 0 || len(msg.ToolCalls) > 3-used || len(msg.Content) > 8192 {
			return "", errors.New("batas tool")
		}
		messages = append(messages, msg)
		for _, call := range msg.ToolCalls {
			if call.ID == "" || len(call.ID) > 128 || len(call.Function.Name) > 64 || len(call.Function.Arguments) > 2048 || seen[call.ID] {
				return "", errors.New("invalid tool call")
			}
			seen[call.ID] = true
			used++
			messages = append(messages, Message{Role: "tool", ToolCallID: call.ID, Content: invoke(ctx, tools, call)})
		}
	}
	return "", errors.New("batas langkah")
}
