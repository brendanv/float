package notify

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/brendanv/float/internal/config"
	"github.com/brendanv/float/internal/logstream"
	"github.com/brendanv/float/internal/slogctx"
)

type published struct {
	Topic, Title, Message, Auth string
	Priority                    int
}

// fakeNtfy records publishes, answering with status.
func fakeNtfy(t *testing.T, status func() int) (string, <-chan published) {
	t.Helper()
	got := make(chan published, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p published
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Errorf("decode: %v", err)
		}
		p.Auth = r.Header.Get("Authorization")
		if s := status(); s != http.StatusOK {
			w.Header().Set("Location", "https://example.com/")
			w.WriteHeader(s)
			_, _ = w.Write([]byte(`{"error":"forbidden"}`))
		}
		got <- p
	}))
	t.Cleanup(srv.Close)
	return srv.URL, got
}

func ok() int { return http.StatusOK }

func TestSend(t *testing.T) {
	url, got := fakeNtfy(t, ok)
	cfg := config.NotificationsConfig{ServerURL: url + "/", Topic: "t", AccessToken: "tk_x", Priority: 4}
	if err := Send(t.Context(), cfg, Message{Title: "Überweisung", Body: strings.Repeat("é", 4000)}); err != nil {
		t.Fatal(err)
	}
	p := <-got
	if p.Topic != "t" || p.Title != "Überweisung" || p.Auth != "Bearer tk_x" || p.Priority != 4 {
		t.Errorf("published %+v", p)
	}
	if len(p.Message) > maxMessageBytes || !utf8.ValidString(p.Message) || strings.ContainsRune(p.Message, utf8.RuneError) {
		t.Errorf("message not cleanly truncated: %d bytes", len(p.Message))
	}
}

func TestSendErrors(t *testing.T) {
	for status, want := range map[int]string{
		http.StatusForbidden:        "forbidden",
		http.StatusMovedPermanently: "https://example.com/",
	} {
		url, _ := fakeNtfy(t, func() int { return status })
		err := Send(t.Context(), config.NotificationsConfig{ServerURL: url, Topic: "t"}, Message{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("status %d: err = %v, want %q", status, err, want)
		}
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.NotificationsConfig
		ok   bool
	}{
		{"off", config.NotificationsConfig{}, true},
		{"default server", config.NotificationsConfig{Topic: "my-float_1"}, true},
		{"self-hosted", config.NotificationsConfig{Topic: "t", ServerURL: "http://ntfy.lan:8080/", Priority: 5}, true},
		{"topic with slash", config.NotificationsConfig{Topic: "a/b"}, false},
		{"long topic", config.NotificationsConfig{Topic: strings.Repeat("a", 65)}, false},
		{"priority", config.NotificationsConfig{Topic: "t", Priority: 6}, false},
		{"no scheme", config.NotificationsConfig{Topic: "t", ServerURL: "ntfy.sh"}, false},
		{"scheme", config.NotificationsConfig{Topic: "t", ServerURL: "file:///etc"}, false},
		{"topic in URL", config.NotificationsConfig{Topic: "t", ServerURL: "https://ntfy.sh/t"}, false},
		{"credentials in URL", config.NotificationsConfig{Topic: "t", ServerURL: "https://a:b@ntfy.sh"}, false},
		{"multi-line token", config.NotificationsConfig{Topic: "t", AccessToken: "a\nb"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := Validate(tt.cfg); (err == nil) != tt.ok {
				t.Errorf("Validate = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func TestShouldNotify(t *testing.T) {
	request := func(msg, code, err string) logstream.Entry {
		return logstream.Entry{Level: slog.LevelError, Message: msg,
			Attrs: map[string]string{"request_id": "x", "code": code, "error": err}}
	}
	unattended := map[string]string{slogctx.UnattendedKey: "true", "request_id": "x"}
	tests := []struct {
		name          string
		entry         logstream.Entry
		def, requests bool // want with IncludeRequestErrors off / on
	}{
		{"unattended", logstream.Entry{Level: slog.LevelError, Attrs: unattended}, true, true},
		{"unattended warning", logstream.Entry{Level: slog.LevelWarn, Attrs: unattended}, false, false},
		{"request", request("request failed", "internal", "boom"), false, true},
		{"request cause", request("add transaction failed", "", "boom"), false, false},
		{"bad input", request("request failed", "invalid_argument", "boom"), false, false},
		{"not logged in", request("request failed", "unauthenticated", "boom"), false, false},
		{"client gone", request("request failed", "internal", "hledger: context canceled"), false, false},
		{"streaming request", logstream.Entry{Level: slog.LevelError, Attrs: map[string]string{"error": "boom"}}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldNotify(tt.entry, false); got != tt.def {
				t.Errorf("default = %v, want %v", got, tt.def)
			}
			if got := shouldNotify(tt.entry, true); got != tt.requests {
				t.Errorf("with request errors = %v, want %v", got, tt.requests)
			}
		})
	}
}

// startNotifier runs a Notifier behind a real slog pipeline.
func startNotifier(t *testing.T, cfg config.NotificationsConfig) *slog.Logger {
	t.Helper()
	b := logstream.NewBroadcaster()
	entries, unsubscribe := b.Subscribe(16)
	t.Cleanup(unsubscribe)
	n := New(func() config.NotificationsConfig { return cfg })
	n.window = 50 * time.Millisecond
	go n.Run(t.Context(), entries)
	return slog.New(logstream.NewBroadcastHandler(slog.NewTextHandler(io.Discard, nil), b)).With(slogctx.Unattended())
}

func receive(t *testing.T, got <-chan published) published {
	t.Helper()
	select {
	case p := <-got:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("no notification")
		return published{}
	}
}

func TestNotifierBatchesAndCoolsDown(t *testing.T) {
	url, got := fakeNtfy(t, ok)
	log := startNotifier(t, config.NotificationsConfig{ServerURL: url, Topic: "t"})

	log.Error("fetch failed", "account", "a", "error", errors.New("secret req_1"))
	log.Error("fetch failed", "account", "b", "error", errors.New("secret req_2"))
	p := receive(t, got)
	if p.Title != "float: 2 errors" || strings.Contains(p.Message, "secret") {
		t.Errorf("published %+v, want both errors without details", p)
	}

	// The repeat stays quiet even with a new error text; the new error is sent.
	log.Error("fetch failed", "account", "a", "error", errors.New("secret req_3"))
	log.Error("write failed")
	p = receive(t, got)
	if p.Title != "float: error" || !strings.HasPrefix(p.Message, "write failed") {
		t.Errorf("published %+v, want only the new error", p)
	}
}

func TestNotifierRetriesAfterFailedSend(t *testing.T) {
	statuses := []int{http.StatusForbidden, http.StatusOK}
	url, got := fakeNtfy(t, func() int { s := statuses[0]; statuses = statuses[1:]; return s })
	log := startNotifier(t, config.NotificationsConfig{ServerURL: url, Topic: "t", IncludeDetails: true})

	log.Error("fetch failed", "error", "boom")
	receive(t, got)
	log.Error("fetch failed", "error", "boom")
	if p := receive(t, got); p.Message != "fetch failed: boom" {
		t.Errorf("message = %q, want details", p.Message)
	}
}
