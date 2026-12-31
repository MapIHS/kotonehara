package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/MapIHS/kotonehara/internal/service/httpclient"
	"github.com/MapIHS/kotonehara/internal/textutil"
)

const maxResponseBytes = 8 * 1024 * 1024

type Client struct {
	BaseURL string
	APIKey  string
	Model   string
	HTTP    *http.Client
}

// Provider is one upstream and model in a router rotation.
type Provider struct {
	Name    string
	BaseURL string
	APIKey  string
	Model   string
}

// Router chooses providers round-robin and retries another provider only for
// transient failures (network errors, timeout, 413, 429, and 5xx responses).
type Router struct {
	providers []Provider
	timeout   time.Duration
	next      atomic.Uint64
}

type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type Message struct {
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Role       string     `json:"role"`
	Content    string     `json:"content"`
}

type chatCompletionRequest struct {
	Tools     []Tool    `json:"tools,omitempty"`
	MaxTokens int       `json:"max_tokens,omitempty"`
	Model     string    `json:"model"`
	Messages  []Message `json:"messages"`
	Stream    bool      `json:"stream"`
}

type chatCompletionResponse struct {
	Choices []struct {
		Message struct {
			Content   json.RawMessage `json:"content"`
			ToolCalls []ToolCall      `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Error json.RawMessage `json:"error,omitempty"`
}

func New(baseURL, apiKey, model string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 90 * time.Second
	}

	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		APIKey:  strings.TrimSpace(apiKey),
		Model:   strings.TrimSpace(model),
		HTTP:    httpclient.New("", timeout).HTTP,
	}
}

func NewRouter(providers []Provider, timeout time.Duration) *Router {
	active := make([]Provider, 0, len(providers))
	for _, provider := range providers {
		provider.BaseURL = strings.TrimRight(strings.TrimSpace(provider.BaseURL), "/")
		provider.APIKey = strings.TrimSpace(provider.APIKey)
		provider.Model = strings.TrimSpace(provider.Model)
		if provider.BaseURL != "" && provider.APIKey != "" && provider.Model != "" {
			active = append(active, provider)
		}
	}
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	return &Router{providers: active, timeout: timeout}
}

func (r *Router) ChatCompletion(ctx context.Context, messages []Message) (string, error) {
	if r == nil || len(r.providers) == 0 {
		return "", fmt.Errorf("tidak ada provider AI aktif")
	}

	start := int((r.next.Add(1) - 1) % uint64(len(r.providers)))
	var lastErr error
	for offset := range r.providers {
		provider := r.providers[(start+offset)%len(r.providers)]
		answer, err := New(provider.BaseURL, provider.APIKey, provider.Model, r.timeout).ChatCompletion(ctx, messages)
		if err == nil {
			return answer, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if !shouldFailover(err) {
			return "", fmt.Errorf("provider %s: %w", providerName(provider), err)
		}
		lastErr = fmt.Errorf("provider %s: %w", providerName(provider), err)
	}
	return "", fmt.Errorf("semua provider AI tidak tersedia: %w", lastErr)
}

func providerName(provider Provider) string {
	if provider.Name != "" {
		return provider.Name
	}
	return provider.BaseURL
}

func shouldFailover(err error) bool {
	var statusErr *httpStatusError
	if errors.As(err, &statusErr) {
		return statusErr.StatusCode == http.StatusRequestEntityTooLarge ||
			statusErr.StatusCode == http.StatusTooManyRequests ||
			statusErr.StatusCode >= http.StatusInternalServerError
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

func (c *Client) ChatCompletion(ctx context.Context, messages []Message) (string, error) {
	msg, err := c.complete(ctx, messages, nil, 0)
	if len(msg.ToolCalls) > 0 {
		return "", errors.New("unexpected tool call")
	}
	return msg.Content, err
}

func (c *Client) complete(ctx context.Context, messages []Message, tools []Tool, limit int) (Message, error) {
	if c == nil {
		return Message{}, fmt.Errorf("openai client nil")
	}
	if c.APIKey == "" {
		return Message{}, fmt.Errorf("OPENAI_API_KEY belum diatur")
	}
	if c.BaseURL == "" {
		return Message{}, fmt.Errorf("OPENAI_BASE_URL belum diatur")
	}
	if c.Model == "" {
		return Message{}, fmt.Errorf("OPENAI_MODEL belum diatur")
	}
	if len(messages) == 0 {
		return Message{}, fmt.Errorf("pesan kosong")
	}

	endpoint := chatCompletionsEndpoint(c.BaseURL)
	payload, err := json.Marshal(chatCompletionRequest{
		Model:    c.Model,
		Messages: messages, Tools: tools, MaxTokens: limit,
	})
	if err != nil {
		return Message{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return Message{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return Message{}, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return Message{}, err
	}
	if len(body) > maxResponseBytes {
		return Message{}, fmt.Errorf("respons AI terlalu besar")
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return Message{}, openAIHTTPStatusError(resp.StatusCode, body)
	}

	var out chatCompletionResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return Message{}, err
	}
	if len(out.Choices) == 0 {
		if len(out.Error) > 0 {
			return Message{}, fmt.Errorf("openai api: %s", decodeOpenAIError(out.Error))
		}
		return Message{}, fmt.Errorf("openai api tidak mengembalikan pilihan jawaban")
	}

	content := strings.TrimSpace(decodeOpenAIContent(out.Choices[0].Message.Content))
	calls := out.Choices[0].Message.ToolCalls
	if content == "" && len(calls) == 0 {
		return Message{}, fmt.Errorf("openai api mengembalikan jawaban kosong")
	}
	return Message{Role: "assistant", Content: content, ToolCalls: calls}, nil
}

func chatCompletionsEndpoint(baseURL string) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(baseURL, "/chat/completions") {
		return baseURL
	}
	return baseURL + "/chat/completions"
}

func decodeOpenAIContent(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}

	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, part := range parts {
			if strings.TrimSpace(part.Text) == "" {
				continue
			}
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(part.Text)
		}
		return b.String()
	}

	return strings.TrimSpace(string(raw))
}

type httpStatusError struct {
	StatusCode int
	Message    string
}

func (e *httpStatusError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("openai api http %d", e.StatusCode)
	}
	return fmt.Sprintf("openai api http %d: %s", e.StatusCode, e.Message)
}

// LogReason leaves out Message, which can repeat part of the conversation.
func (e *httpStatusError) LogReason() string { return fmt.Sprintf("HTTP %d", e.StatusCode) }

// ServerFault is false only for a refused question: users cannot do anything
// about the account or the models of a provider.
func (e *httpStatusError) ServerFault() bool { return e.StatusCode != http.StatusBadRequest }

func openAIHTTPStatusError(statusCode int, body []byte) error {
	message := ""

	var payload struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if len(body) > 0 && json.Unmarshal(body, &payload) == nil {
		message = strings.TrimSpace(payload.Message)
		if message == "" && len(payload.Error) > 0 {
			message = decodeOpenAIError(payload.Error)
		}
	}

	if message == "" {
		message = textutil.Truncate(strings.Join(strings.Fields(string(body)), " "), 220, "")
	}

	if message == "" {
		return &httpStatusError{StatusCode: statusCode}
	}
	return &httpStatusError{StatusCode: statusCode, Message: message}
}

func decodeOpenAIError(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}

	var obj struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    string `json:"code"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		parts := make([]string, 0, 3)
		if obj.Message != "" {
			parts = append(parts, obj.Message)
		}
		if obj.Type != "" {
			parts = append(parts, "type="+obj.Type)
		}
		if obj.Code != "" {
			parts = append(parts, "code="+obj.Code)
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}

	return strings.TrimSpace(string(raw))
}
