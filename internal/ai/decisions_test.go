package ai_test

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brendanv/float/internal/ai"
)

const testAPIKey = "sk-or-secret"

// fakeResponse is one canned Decisions API response.
type fakeResponse struct {
	status     int
	body       string
	retryAfter string
}

// newDecisionServer replies with each response in turn, repeating the last one,
// and counts the requests.
func newDecisionServer(t *testing.T, responses ...fakeResponse) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Drain the body so the server notices a client that goes away.
		_, _ = io.Copy(io.Discard, r.Body)
		n := int(calls.Add(1))
		resp := responses[min(n, len(responses))-1]
		if resp.retryAfter != "" {
			w.Header().Set("Retry-After", resp.retryAfter)
		}
		w.WriteHeader(resp.status)
		_, _ = w.Write([]byte(resp.body))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func newDecisionClient(srv *httptest.Server) *ai.Client {
	return ai.NewClient(testAPIKey, "chat-model", ai.WithDecisionsURL(srv.URL), ai.WithRetryDelay(time.Millisecond))
}

func testQuestion() ai.ChoiceQuestion {
	return ai.ChoiceQuestion{
		Instructions: "Which category?",
		Options: []ai.ChoiceOption{
			{Key: "expenses:groceries", Description: "e.g. Safeway"},
			{Key: "expenses:dining"},
			{Key: "none", Description: `No "listed" category fits`},
		},
	}
}

const goodDecision = `{"model":"typesafe/jev-1.14","answers":{"category":{"type":"choice","choice":"expenses:dining"}}}`

func TestDecideChoice_RequestShape(t *testing.T) {
	var body []byte
	var header http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		header = r.Header
		body, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(goodDecision))
	}))
	defer srv.Close()

	state := map[string]any{"description": "BLUE BOTTLE", "amount": "-6.50 USD"}
	if _, err := newDecisionClient(srv).DecideChoice(t.Context(), ai.DefaultDecisionModel, state, testQuestion()); err != nil {
		t.Fatalf("DecideChoice: %v", err)
	}

	// Compared as text because the order of criteria matters.
	want := `{"model":"typesafe/jev-1.14","provider":{"data_collection":"deny"},` +
		`"state":{"amount":"-6.50 USD","description":"BLUE BOTTLE"},` +
		`"questions":{"category":{"type":"choice","instructions":"Which category?",` +
		`"criteria":{"expenses:groceries":"e.g. Safeway","expenses:dining":null,"none":"No \"listed\" category fits"}}}}`
	if string(body) != want {
		t.Errorf("request body:\n got %s\nwant %s", body, want)
	}
	if got := header.Get("Authorization"); got != "Bearer "+testAPIKey {
		t.Errorf("Authorization = %q", got)
	}
	if got := header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
}

func TestDecideChoice_ParsesAnswer(t *testing.T) {
	usage := `"usage":{"input_tokens":812,"output_tokens":3,"cost":0.00004}`
	wantUsage := ai.DecisionUsage{InputTokens: 812, OutputTokens: 3, Cost: 0.00004}

	tests := []struct {
		name         string
		body         string
		want         ai.ChoiceAnswer
		wantNoAnswer string // substring
	}{
		{
			name: "full answer",
			body: `{"model":"typesafe/jev-1.14-20261101","truncated":true,` + usage + `,"answers":{"category":{
				"type":"choice","choice":"expenses:dining","confidence":0.81,
				"probabilities":{"expenses:dining":0.81,"expenses:groceries":0.15,"expenses:invented":0.04}}}}`,
			want: ai.ChoiceAnswer{
				Choice:        "expenses:dining",
				Confidence:    0.81,
				Probabilities: map[string]float64{"expenses:dining": 0.81, "expenses:groceries": 0.15},
				Model:         "typesafe/jev-1.14-20261101",
				Truncated:     true,
				Usage:         wantUsage,
			},
		},
		{
			name: "optional fields missing",
			body: `{"answers":{"category":{"type":"choice","choice":"none"}}}`,
			want: ai.ChoiceAnswer{Choice: "none", Model: "m"},
		},
		{
			name: "optional fields null",
			body: `{"model":"m","truncated":null,"usage":{"input_tokens":812,"output_tokens":3,"cost":null},
				"answers":{"category":{"type":"choice","choice":"none","confidence":null,"probabilities":null}}}`,
			want: ai.ChoiceAnswer{Choice: "none", Model: "m", Usage: ai.DecisionUsage{InputTokens: 812, OutputTokens: 3}},
		},
		{
			name:         "refusal",
			body:         `{"model":"m",` + usage + `,"answers":{"category":{"type":"refusal"}}}`,
			want:         ai.ChoiceAnswer{Model: "m", Usage: wantUsage},
			wantNoAnswer: "declined",
		},
		{
			name: "option we did not offer",
			body: `{"model":"m",` + usage + `,"answers":{"category":{
				"type":"choice","choice":"expenses:invented","confidence":0.9,"probabilities":{"none":0.1}}}}`,
			want:         ai.ChoiceAnswer{Model: "m", Usage: wantUsage},
			wantNoAnswer: `"expenses:invented"`,
		},
		{
			name:         "missing answer",
			body:         `{"model":"m",` + usage + `,"answers":{}}`,
			want:         ai.ChoiceAnswer{Model: "m", Usage: wantUsage},
			wantNoAnswer: "no answer",
		},
		{
			name:         "empty choice",
			body:         `{"model":"m",` + usage + `,"answers":{"category":{"type":"choice"}}}`,
			want:         ai.ChoiceAnswer{Model: "m", Usage: wantUsage},
			wantNoAnswer: "no answer",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := newDecisionServer(t, fakeResponse{status: http.StatusOK, body: tt.body})
			got, err := newDecisionClient(srv).DecideChoice(t.Context(), "m", nil, testQuestion())
			if err != nil {
				t.Fatalf("DecideChoice: %v", err)
			}
			if got.Choice != tt.want.Choice || got.Confidence != tt.want.Confidence ||
				got.Model != tt.want.Model || got.Truncated != tt.want.Truncated || got.Usage != tt.want.Usage {
				t.Errorf("answer = %+v, want %+v", *got, tt.want)
			}
			if !maps.Equal(got.Probabilities, tt.want.Probabilities) {
				t.Errorf("Probabilities = %v, want %v", got.Probabilities, tt.want.Probabilities)
			}
			if (got.NoAnswer != "") != (tt.wantNoAnswer != "") || !strings.Contains(got.NoAnswer, tt.wantNoAnswer) {
				t.Errorf("NoAnswer = %q, want it to contain %q", got.NoAnswer, tt.wantNoAnswer)
			}
		})
	}
}

func TestDecideChoice_RejectsInvalidQuestion(t *testing.T) {
	options := func(n int) []ai.ChoiceOption {
		opts := make([]ai.ChoiceOption, n)
		for i := range opts {
			opts[i].Key = "option" + strconv.Itoa(i)
		}
		return opts
	}
	tests := []struct {
		name    string
		model   string
		options []ai.ChoiceOption
		wantErr string // empty when the request should be sent
	}{
		{"no model", "", options(2), "model is required"},
		{"one option", "m", options(1), "2 to 255 options, got 1"},
		{"too many options", "m", options(ai.MaxChoiceOptions + 1), "2 to 255 options, got 256"},
		{"most options", "m", options(ai.MaxChoiceOptions), ""},
		{"empty key", "m", []ai.ChoiceOption{{Key: "a"}, {Description: "b"}}, "option 1 has an empty key"},
		{"duplicate key", "m", []ai.ChoiceOption{{Key: "a"}, {Key: "a"}}, `duplicate option "a"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, calls := newDecisionServer(t, fakeResponse{status: http.StatusOK, body: goodDecision})
			_, err := newDecisionClient(srv).DecideChoice(t.Context(), tt.model, nil, ai.ChoiceQuestion{Options: tt.options})
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("DecideChoice: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want it to contain %q", err, tt.wantErr)
			}
			if n := calls.Load(); n != 0 {
				t.Errorf("sent %d requests, want 0", n)
			}
		})
	}
}

func TestDecideChoice_HTTPErrors(t *testing.T) {
	apiErr := func(status int, msg string) fakeResponse {
		return fakeResponse{status: status, body: string(openRouterError(msg))}
	}
	ok := fakeResponse{status: http.StatusOK, body: goodDecision}

	tests := []struct {
		name      string
		responses []fakeResponse
		wantCalls int32
		wantErr   []string // substrings; nil when the call should succeed
	}{
		{"429 then success", []fakeResponse{apiErr(429, "slow down"), ok}, 2, nil},
		{"500 then success", []fakeResponse{apiErr(500, "oops"), ok}, 2, nil},
		{"524 then success", []fakeResponse{apiErr(524, "timeout"), ok}, 2, nil},
		{"529 then success", []fakeResponse{apiErr(529, "overloaded"), ok}, 2, nil},
		{"retry-after 0", []fakeResponse{{status: 429, retryAfter: "0"}, ok}, 2, nil},
		{"persistent 429", []fakeResponse{apiErr(429, "slow down")}, 2, []string{"HTTP 429", "slow down"}},
		{"503 then 402", []fakeResponse{apiErr(503, "down"), apiErr(402, "no credit")}, 2, []string{"HTTP 402", "no credit"}},
		{"400", []fakeResponse{apiErr(400, "bad request")}, 1, []string{"HTTP 400", "bad request"}},
		{"401", []fakeResponse{apiErr(401, "bad key "+testAPIKey)}, 1, []string{"HTTP 401", "bad key [redacted]"}},
		{"402", []fakeResponse{apiErr(402, "no credit")}, 1, []string{"HTTP 402", "no credit"}},
		{"413", []fakeResponse{apiErr(413, "too big")}, 1, []string{"HTTP 413", "too big"}},
		{"error in a 200", []fakeResponse{apiErr(200, "upstream failed")}, 1, []string{"API error: upstream failed"}},
		{"HTML body", []fakeResponse{{status: 403, body: "<html>\n  <h1>Blocked</h1>\n</html>"}}, 1, []string{"HTTP 403", "<html> <h1>Blocked</h1> </html>"}},
		{"empty body", []fakeResponse{{status: 404}}, 1, []string{"HTTP 404", "empty response"}},
		{"long body", []fakeResponse{{status: 403, body: "x" + strings.Repeat("é", 5000)}}, 1, []string{"HTTP 403", "xé", "é..."}},
		{"200 that is not JSON", []fakeResponse{{status: 200, body: "<html>"}}, 1, []string{"decode response"}},
		{"huge 200", []fakeResponse{{status: 200, body: strings.Repeat(" ", 5<<20)}}, 1, []string{"larger than"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, calls := newDecisionServer(t, tt.responses...)
			got, err := newDecisionClient(srv).DecideChoice(t.Context(), "m", nil, testQuestion())
			if n := calls.Load(); n != tt.wantCalls {
				t.Errorf("sent %d requests, want %d", n, tt.wantCalls)
			}
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("DecideChoice: %v", err)
				}
				if got.Choice != "expenses:dining" {
					t.Errorf("Choice = %q", got.Choice)
				}
				return
			}
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to contain %q", err, want)
				}
			}
			if strings.Contains(err.Error(), testAPIKey) {
				t.Errorf("error contains the API key: %q", err)
			}
			if len(err.Error()) > 600 {
				t.Errorf("error is %d bytes long", len(err.Error()))
			}
		})
	}
}

func TestDecideChoice_CancelDuringBackoff(t *testing.T) {
	srv, calls := newDecisionServer(t, fakeResponse{status: 429, body: string(openRouterError("slow down"))})
	cl := ai.NewClient(testAPIKey, "", ai.WithDecisionsURL(srv.URL), ai.WithRetryDelay(time.Hour))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := cl.DecideChoice(ctx, "m", nil, testQuestion())
		done <- err
	}()
	// The delay is an hour, so once the first response is out the only way back
	// is cancellation.
	for calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("DecideChoice did not return after cancellation")
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("sent %d requests, want 1", n)
	}
}

func TestParseRetryAfter(t *testing.T) {
	tests := []struct {
		header string
		want   time.Duration // -1 for "not given"
	}{
		{"", -1},
		{"0", 0},
		{"2", 2 * time.Second},
		{"60", 5 * time.Second},
		{"9223372036854775807", 5 * time.Second},
		{"-1", -1},
		{"Wed, 21 Oct 2026 07:28:00 GMT", -1},
	}
	for _, tt := range tests {
		got := ai.ParseRetryAfter(tt.header)
		if tt.want < 0 {
			if got != nil {
				t.Errorf("ParseRetryAfter(%q) = %v, want nil", tt.header, *got)
			}
		} else if got == nil || *got != tt.want {
			t.Errorf("ParseRetryAfter(%q) = %v, want %v", tt.header, got, tt.want)
		}
	}
}

func TestChat_ReportsHTTPStatus(t *testing.T) {
	tests := []struct {
		name string
		resp fakeResponse
		want string
	}{
		{"API error", fakeResponse{status: 402, body: string(openRouterError("no credit"))}, "ai: API error (HTTP 402): no credit"},
		{"HTML error page", fakeResponse{status: 502, body: "<h1>Bad gateway</h1>"}, "ai: API error (HTTP 502): <h1>Bad gateway</h1>"},
		{"error status with a valid completion", fakeResponse{status: 500, body: `{"choices":[]}`}, `ai: API error (HTTP 500): {"choices":[]}`},
		{"error in a 200", fakeResponse{status: 200, body: string(openRouterError("upstream failed"))}, "ai: API error: upstream failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, calls := newDecisionServer(t, tt.resp)
			cl := ai.NewClient(testAPIKey, "m", ai.WithBaseURL(srv.URL))
			_, _, err := cl.TranslateQuery(t.Context(), "rent", nil, "")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
			if n := calls.Load(); n != 1 {
				t.Errorf("sent %d requests, want 1: chat does not retry", n)
			}
		})
	}
}
