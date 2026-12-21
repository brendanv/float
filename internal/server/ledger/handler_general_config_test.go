package ledger_test

import (
	"testing"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/config"
	"github.com/brendanv/float/internal/hledger"
	serverledger "github.com/brendanv/float/internal/server/ledger"
	"github.com/brendanv/float/internal/version"
)

func TestGetGeneralConfigReportsVersion(t *testing.T) {
	c, err := hledger.NewWithRunner("hledger", "testdata/simple.journal", versionRunner(t, nil))
	if err != nil {
		t.Fatalf("NewWithRunner: %v", err)
	}
	h := serverledger.NewHandler(c, nil, "", "", nil, nil, &config.Config{Timezone: "America/New_York"}, nil)

	resp, err := h.GetGeneralConfig(t.Context(), connect.NewRequest(&floatv1.GetGeneralConfigRequest{}))
	if err != nil {
		t.Fatalf("GetGeneralConfig: %v", err)
	}
	if got := resp.Msg.Timezone; got != "America/New_York" {
		t.Errorf("Timezone = %q, want America/New_York", got)
	}
	if got, want := resp.Msg.Version, version.String(); got == "" || got != want {
		t.Errorf("Version = %q, want %q", got, want)
	}
}
