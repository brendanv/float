package version

import (
	"runtime/debug"
	"testing"
)

func TestFromBuildInfo(t *testing.T) {
	tests := []struct {
		name     string
		settings []debug.BuildSetting
		want     string
	}{
		{"no vcs info", nil, "dev"},
		{"clean", []debug.BuildSetting{{Key: "vcs.revision", Value: "e953091abcdef"}, {Key: "vcs.modified", Value: "false"}}, "dev-e953091"},
		{"dirty", []debug.BuildSetting{{Key: "vcs.revision", Value: "e953091abcdef"}, {Key: "vcs.modified", Value: "true"}}, "dev-e953091-dirty"},
		{"short revision", []debug.BuildSetting{{Key: "vcs.revision", Value: "abc"}}, "dev-abc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fromBuildInfo(tt.settings); got != tt.want {
				t.Errorf("fromBuildInfo() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStringPrefersStampedVersion(t *testing.T) {
	old := Version
	t.Cleanup(func() { Version = old })
	Version = " v1.2.3\n"
	if got := String(); got != "v1.2.3" {
		t.Errorf("String() = %q, want v1.2.3", got)
	}
}
