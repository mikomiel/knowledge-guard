// Package buildinfo exposes module version metadata embedded by Go.
package buildinfo

import (
	"runtime/debug"
	"strings"
)

const devVersion = "dev"

// Version returns the embedded module version without a leading "v", or "dev"
// when the binary has no release version metadata.
//
// Go records the checked-out Git tag (vX.Y.Z) in debug.BuildInfo.Main.Version for
// clean tagged builds, which covers `go install ...@vX.Y.Z` and
// scripts/build_wheels.py. Other builds of a checkout record "(devel)" or a
// pseudo-version.
func Version() string {
	return versionFrom(debug.ReadBuildInfo)
}

func versionFrom(read func() (*debug.BuildInfo, bool)) string {
	info, ok := read()
	if !ok || info == nil {
		return devVersion
	}
	v := strings.TrimSpace(info.Main.Version)
	if v == "" || v == "(devel)" {
		return devVersion
	}
	trimmed := strings.TrimPrefix(v, "v")
	if trimmed == "" {
		return devVersion
	}
	return trimmed
}
