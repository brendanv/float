package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const productionDecisionsURL = "https://openrouter.ai/api/v1/decisions"

// DefaultDecisionModel is the OpenRouter ID of the decision model float uses
// unless told otherwise.
const DefaultDecisionModel = "typesafe/jev-1.14"

// MaxChoiceOptions is the most options a decision model accepts per question.
const MaxChoiceOptions = 255

const (
	defaultRetryDelay = time.Second
	maxRetryDelay     = 5 * time.Second
)

// choiceQuestionID names the single question in each request; the answer comes
// back under the same key.
const choiceQuestionID = "category"

// WithDecisionsURL overrides the Decisions API endpoint. Used in tests to point
// at an httptest.Server.
func WithDecisionsURL(url string) Option {
	return func(c *Client) { c.decisionsURL = url }
}

// ChoiceOption is one answer the model may pick.
type ChoiceOption struct {
	Key         string
	Description string // optional; what the option means or examples of it
}

// ChoiceQuestion asks the model to pick exactly one of Options.
type ChoiceQuestion struct {
	Instructions string
	Options      []ChoiceOption
}

// DecisionUsage is what a decision consumed.
type DecisionUsage struct {
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	Cost         float64 `json:"cost"` // OpenRouter credits (USD)
}

// ChoiceAnswer is the model's answer to a ChoiceQuestion. When NoAnswer is set
// there is no usable answer and Choice, Confidence and Probabilities are empty.
type ChoiceAnswer struct {
	Choice        string
	Confidence    float64            // 0 if the provider sent none
	Probabilities map[string]float64 // only keys that were offered; may be empty
	NoAnswer      string             // human-readable reason, e.g. a refusal
	Model         string
	Truncated     bool          // the provider cut the input to fit the model
	Usage         DecisionUsage // set even when NoAnswer is set
}

type decisionRequest struct {
	Model     string                    `json:"model"`
	Provider  providerPreferences       `json:"provider"`
	State     any                       `json:"state"`
	Questions map[string]choiceQuestion `json:"questions"`
}

type providerPreferences struct {
	DataCollection string `json:"data_collection"`
}

type choiceQuestion struct {
	Type         string         `json:"type"` // "choice"
	Instructions string         `json:"instructions"`
	Criteria     choiceCriteria `json:"criteria"`
}

// choiceCriteria encodes options as a JSON object in the given order. A map
// would be sorted by key, and option order can influence the model.
type choiceCriteria []ChoiceOption

func (cc choiceCriteria) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, opt := range cc {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, err := json.Marshal(opt.Key)
		if err != nil {
			return nil, err
		}
		buf.Write(key)
		buf.WriteByte(':')
		if opt.Description == "" {
			buf.WriteString("null")
			continue
		}
		desc, err := json.Marshal(opt.Description)
		if err != nil {
			return nil, err
		}
		buf.Write(desc)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// DecideChoice asks a decision model to pick one of q.Options given state, which
// is any JSON-marshalable value. A refusal or an unusable answer is not an error;
// it is reported in ChoiceAnswer.NoAnswer.
func (c *Client) DecideChoice(ctx context.Context, model string, state any, q ChoiceQuestion) (*ChoiceAnswer, error) {
	if model == "" {
		return nil, errors.New("ai: decision model is required")
	}
	offered, err := optionKeys(q.Options)
	if err != nil {
		return nil, err
	}

	body, err := c.postWithRetry(ctx, c.decisionsURL, decisionRequest{
		Model: model,
		// Transactions are private: only route to providers that don't collect
		// user data. This is weaker than zero data retention (provider.zdr).
		Provider: providerPreferences{DataCollection: "deny"},
		State:    state,
		Questions: map[string]choiceQuestion{
			choiceQuestionID: {
				Type:         "choice",
				Instructions: q.Instructions,
				Criteria:     choiceCriteria(q.Options),
			},
		},
	})
	if err != nil {
		return nil, err
	}
	return parseChoiceAnswer(body, model, offered)
}

func optionKeys(options []ChoiceOption) (map[string]bool, error) {
	if n := len(options); n < 2 || n > MaxChoiceOptions {
		return nil, fmt.Errorf("ai: a choice needs 2 to %d options, got %d", MaxChoiceOptions, n)
	}
	keys := make(map[string]bool, len(options))
	for i, opt := range options {
		if opt.Key == "" {
			return nil, fmt.Errorf("ai: option %d has an empty key", i)
		}
		if keys[opt.Key] {
			return nil, fmt.Errorf("ai: duplicate option %q", opt.Key)
		}
		keys[opt.Key] = true
	}
	return keys, nil
}

func parseChoiceAnswer(body []byte, model string, offered map[string]bool) (*ChoiceAnswer, error) {
	var result struct {
		Model   string `json:"model"`
		Answers map[string]struct {
			Type          string             `json:"type"` // "choice" | "refusal"
			Choice        string             `json:"choice"`
			Confidence    float64            `json:"confidence"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
		Truncated bool          `json:"truncated"`
		Usage     DecisionUsage `json:"usage"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("ai: decode response: %w", err)
	}

	ans := &ChoiceAnswer{
		Model:     result.Model,
		Truncated: result.Truncated,
		Usage:     result.Usage,
	}
	if ans.Model == "" {
		ans.Model = model
	}

	got, ok := result.Answers[choiceQuestionID]
	switch {
	case ok && got.Type == "refusal":
		ans.NoAnswer = "the model declined to answer"
		return ans, nil
	case !ok || got.Choice == "":
		ans.NoAnswer = "the response had no answer"
		return ans, nil
	case !offered[got.Choice]:
		ans.NoAnswer = fmt.Sprintf("the model picked %q, which was not an option", got.Choice)
		return ans, nil
	}

	ans.Choice = got.Choice
	ans.Confidence = got.Confidence
	ans.Probabilities = make(map[string]float64, len(got.Probabilities))
	for key, p := range got.Probabilities {
		if offered[key] {
			ans.Probabilities[key] = p
		}
	}
	return ans, nil
}

// postWithRetry is post with one retry when the API is rate limiting or failing.
// Anything else (bad request, no credit) would fail the same way again.
func (c *Client) postWithRetry(ctx context.Context, url string, payload any) ([]byte, error) {
	body, err := c.post(ctx, url, payload)
	var apiErr *apiError
	if !errors.As(err, &apiErr) || !apiErr.retryable() {
		return body, err
	}

	delay := c.retryDelay
	if apiErr.retryAfter != nil {
		delay = *apiErr.retryAfter
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("ai: gave up waiting to retry: %w (after %w)", ctx.Err(), err)
	case <-timer.C:
	}
	return c.post(ctx, url, payload)
}

func (e *apiError) retryable() bool {
	return e.status == http.StatusTooManyRequests || e.status >= 500
}
