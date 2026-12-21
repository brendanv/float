package ledger_test

import (
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/config"
	"github.com/brendanv/float/internal/testgen"
)

func TestUpdateNotificationConfigAccessToken(t *testing.T) {
	str := func(s string) *string { return &s }
	tests := []struct {
		name      string
		serverURL string
		token     *string
		want      string
	}{
		{"omitted keeps", "https://ntfy.lan/", nil, "tk_old"},
		{"set replaces", "https://ntfy.lan", str("tk_new"), "tk_new"},
		{"empty clears", "https://ntfy.lan", str(""), ""},
		{"omitted is dropped for another server", "https://elsewhere.example", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 1, NumTxns: 1})
			h := mustHandlerWithConfig(t, dir, &config.Config{Notifications: config.NotificationsConfig{
				ServerURL: "https://ntfy.lan", Topic: "old", AccessToken: "tk_old",
			}})
			if _, err := h.UpdateNotificationConfig(t.Context(), connect.NewRequest(&floatv1.UpdateNotificationConfigRequest{
				ServerUrl: tt.serverURL, Topic: "new", AccessToken: tt.token,
			})); err != nil {
				t.Fatal(err)
			}
			saved, err := config.Load(filepath.Join(dir, "config.toml"))
			if err != nil {
				t.Fatal(err)
			}
			if got := saved.Notifications; got.Topic != "new" || got.AccessToken != tt.want || got != h.NotificationsConfig() {
				t.Errorf("saved %+v (in memory %+v), want token %q", got, h.NotificationsConfig(), tt.want)
			}
		})
	}
}

func TestUpdateNotificationConfigRejectsInvalid(t *testing.T) {
	h := mustHandlerWithConfig(t, testgen.GenerateDataDir(t, testgen.Options{Seed: 1, NumTxns: 1}), &config.Config{})
	_, err := h.UpdateNotificationConfig(t.Context(), connect.NewRequest(&floatv1.UpdateNotificationConfigRequest{Topic: "a/b"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("err = %v, want InvalidArgument", err)
	}
}
