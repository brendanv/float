// Package version reports the build version of the float binaries.
//
// Release builds stamp Version with
//
//	-ldflags "-X github.com/brendanv/float/internal/version.Version=v1.2.3"
//
// Builds without the flag (go run, go build, go install) fall back to the VCS
// revision recorded by the Go toolchain, so a binary is always identifiable.
package version

import (
	"runtime/debug"
	"strings"
)

// Version is set at link time. Empty means "not stamped".
var Version string

// String returns the version to show to users: the stamped Version if set,
// otherwise "dev-<short revision>[-dirty]" from the embedded build info, or
// plain "dev" when none is available.
func String() string {
	if v := strings.TrimSpace(Version); v != "" {
		return v
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	return fromBuildInfo(info.Settings)
}

func fromBuildInfo(settings []debug.BuildSetting) string {
	var rev, modified string
	for _, s := range settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			modified = s.Value
		}
	}
	if rev == "" {
		return "dev"
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	v := "dev-" + rev
	if modified == "true" {
		v += "-dirty"
	}
	return v
}
