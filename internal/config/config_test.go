package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/brendanv/float/internal/config"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		path    func(t *testing.T) string
		wantErr bool
		check   func(t *testing.T, cfg *config.Config)
	}{
		{
			name: "valid config parses all fields",
			path: func(t *testing.T) string { return "testdata/config.toml" },
			check: func(t *testing.T, cfg *config.Config) {
				if cfg.Server.Port != 9090 {
					t.Errorf("port: got %d, want 9090", cfg.Server.Port)
				}
				if len(cfg.BankProfiles) != 2 {
					t.Fatalf("bank_profiles: got %d, want 2", len(cfg.BankProfiles))
				}
				if cfg.BankProfiles[0].Name != "Chase Checking" {
					t.Errorf("bank_profiles[0].name: got %q", cfg.BankProfiles[0].Name)
				}
			},
		},
		{
			name:    "missing file returns error",
			path:    func(t *testing.T) string { return "testdata/nonexistent.toml" },
			wantErr: true,
		},
		{
			name: "invalid TOML returns error",
			path: func(t *testing.T) string {
				p := filepath.Join(t.TempDir(), "bad.toml")
				if err := os.WriteFile(p, []byte("not = [valid toml"), 0644); err != nil {
					t.Fatal(err)
				}
				return p
			},
			wantErr: true,
		},
		{
			name: "empty file returns zero-value config",
			path: func(t *testing.T) string {
				p := filepath.Join(t.TempDir(), "empty.toml")
				if err := os.WriteFile(p, []byte{}, 0644); err != nil {
					t.Fatal(err)
				}
				return p
			},
			check: func(t *testing.T, cfg *config.Config) {
				if cfg.Server.Port != 0 {
					t.Errorf("port: got %d, want 0", cfg.Server.Port)
				}
				if len(cfg.BankProfiles) != 0 {
					t.Errorf("bank_profiles: got %d, want 0", len(cfg.BankProfiles))
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := config.Load(tt.path(t))
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.check != nil {
				tt.check(t, cfg)
			}
		})
	}
}

func TestSave_RoundTrip(t *testing.T) {
	original := &config.Config{
		Server: config.ServerConfig{Port: 7777},
		BankProfiles: []config.BankProfile{
			{Name: "My Bank", RulesFile: "rules/mybank.rules"},
		},
		AI: config.AIConfig{DecisionModel: "example/decider-1"},
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := config.Save(path, original); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Server.Port != original.Server.Port {
		t.Errorf("port: got %d, want %d", loaded.Server.Port, original.Server.Port)
	}
	if len(loaded.BankProfiles) != 1 || loaded.BankProfiles[0].Name != "My Bank" {
		t.Errorf("bank_profiles mismatch: got %+v", loaded.BankProfiles)
	}
	if loaded.AI != original.AI {
		t.Errorf("ai: got %+v, want %+v", loaded.AI, original.AI)
	}
}
