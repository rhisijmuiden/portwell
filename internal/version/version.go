// Package version holds build information injected at link time.
package version

import (
	"runtime"
	"strings"
)

// These values are overridden with -ldflags "-X ..." by the build.
var (
	Version = "0.0.0-dev"
	Commit  = "unknown"
	Date    = "unknown"
)

// Channel names.
const (
	ChannelProduction = "production"
	ChannelTest       = "test"
)

// Info describes the running build.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"buildDate"`
	GoVersion string `json:"goVersion"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	// BuildChannel is the channel this binary was built for: test builds
	// carry a "-test" pre-release suffix, everything else is production.
	BuildChannel string `json:"buildChannel"`
}

// Get returns the build information of the running binary.
func Get() Info {
	return Info{
		Version:      Version,
		Commit:       Commit,
		BuildDate:    Date,
		GoVersion:    runtime.Version(),
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		BuildChannel: BuildChannel(Version),
	}
}

// BuildChannel derives the channel from a version string.
func BuildChannel(v string) string {
	if strings.Contains(v, "-test") || strings.Contains(v, "-dev") {
		return ChannelTest
	}
	return ChannelProduction
}
