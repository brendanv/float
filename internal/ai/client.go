package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const productionBaseURL = "https://openrouter.ai/api/v1/chat/completions"

const (
	maxResponseBytes   = 4 << 20
	maxErrorMessageLen = 500
)

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the chat completions endpoint. Used in tests to point at an httptest.Server.
func WithBaseURL(url string) Option {
	return func(c *Client) { c.baseURL = url }
}

// Client calls OpenRouter: the chat completions API (OpenAI-compatible) and the
// Decisions API.
type Client struct {
	apiKey       string
	model        string // for chat; decisions name theirs per call
	baseURL      string
	decisionsURL string
	retryDelay   time.Duration
	httpClient   *http.Client
}

// ChatMessage is one turn in a conversation.
type ChatMessage struct {
	Role    string `json:"role"` // "system" | "user" | "assistant"
	Content string `json:"content"`
}

// responseFormat instructs the model to return structured JSON.
type responseFormat struct {
	Type       string     `json:"type"` // "json_schema"
	JSONSchema jsonSchema `json:"json_schema"`
}

type jsonSchema struct {
	Name   string         `json:"name"`
	Strict bool           `json:"strict"`
	Schema map[string]any `json:"schema"`
}

func NewClient(apiKey, model string, opts ...Option) *Client {
	c := &Client{
		apiKey:       apiKey,
		model:        model,
		baseURL:      productionBaseURL,
		decisionsURL: productionDecisionsURL,
		retryDelay:   defaultRetryDelay,
		httpClient:   &http.Client{Timeout: 60 * time.Second},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// chat sends messages with a structured output schema and returns the raw JSON
// content from the first choice. The response is guaranteed to match schema.
func (c *Client) chat(ctx context.Context, messages []ChatMessage, schemaName string, schema map[string]any) (string, error) {
	body, err := c.post(ctx, c.baseURL, map[string]any{
		"model":    c.model,
		"messages": messages,
		"response_format": responseFormat{
			Type: "json_schema",
			JSONSchema: jsonSchema{
				Name:   schemaName,
				Strict: true,
				Schema: schema,
			},
		},
	})
	if err != nil {
		return "", err
	}

	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("ai: decode response: %w", err)
	}
	if len(result.Choices) == 0 {
		return "", fmt.Errorf("ai: no choices in response")
	}
	return result.Choices[0].Message.Content, nil
}

// apiError is a failure reported by the API rather than by the connection.
type apiError struct {
	status     int
	message    string
	retryAfter *time.Duration // nil unless the API asked for a specific wait
}

func (e *apiError) Error() string {
	if e.status == http.StatusOK {
		return "ai: API error: " + e.message
	}
	return fmt.Sprintf("ai: API error (HTTP %d): %s", e.status, e.message)
}

// post sends payload as JSON and returns the body of a successful response. A
// failure the API reported is an *apiError.
func (c *Client) post(ctx context.Context, url string, payload any) ([]byte, error) {
	reqBody, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("ai: marshal request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return nil, fmt.Errorf("ai: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("HTTP-Referer", "https://github.com/brendanv/float")
	req.Header.Set("X-Title", "float")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ai: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300
	// OpenRouter can also report an error in a 200, when the upstream provider
	// fails after it has started responding.
	if message, isErr := parseErrorBody(body); !ok || isErr {
		if message == "" {
			// A gateway failure may be an HTML page; its start usually says what broke.
			message = string(body)
		}
		return nil, &apiError{
			status:     resp.StatusCode,
			message:    c.cleanErrorMessage(message),
			retryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
		}
	}
	if readErr != nil {
		return nil, fmt.Errorf("ai: read response: %w", readErr)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("ai: response is larger than %d bytes", maxResponseBytes)
	}
	return body, nil
}

// parseErrorBody reports whether body is an OpenRouter error, and its message.
func parseErrorBody(body []byte) (message string, isErr bool) {
	var envelope struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || envelope.Error == nil {
		return "", false
	}
	return envelope.Error.Message, true
}

// cleanErrorMessage makes text from the remote side fit to show: one line of
// limited length, without the API key should it have been echoed back.
func (c *Client) cleanErrorMessage(message string) string {
	if c.apiKey != "" {
		message = strings.ReplaceAll(message, c.apiKey, "[redacted]")
	}
	message = strings.Join(strings.Fields(message), " ")
	if message == "" {
		return "empty response"
	}
	if len(message) > maxErrorMessageLen {
		message = message[:maxErrorMessageLen] + "..."
	}
	return strings.ToValidUTF8(message, "")
}

// parseRetryAfter reads the seconds form of Retry-After, capped at
// maxRetryDelay. The date form is ignored.
func parseRetryAfter(header string) *time.Duration {
	secs, err := strconv.Atoi(header)
	if err != nil || secs < 0 {
		return nil
	}
	// Cap before multiplying: a huge value would overflow.
	d := time.Duration(min(secs, int(maxRetryDelay/time.Second))) * time.Second
	return &d
}
