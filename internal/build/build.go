// Package build tells which version of this program is running.
package build

import (
	"regexp"
	"runtime/debug"
)

var (
	release = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
	commit  = regexp.MustCompile(`-([0-9a-f]{7})[0-9a-f]{5}(\+dirty)?$`)
)

// Version is what Go took from the Git tag or commit that this was built from.
func Version() string {
	info, isKnown := debug.ReadBuildInfo()
	if !isKnown || info.Main.Version == "" {
		return "unknown"
	}
	return info.Main.Version
}

// Short names a version in a few words, as those between releases are long.
func Short(version string) string {
	if IsRelease(version) {
		return version
	}
	if match := commit.FindStringSubmatch(version); match != nil {
		return "source " + match[1]
	}
	return "source"
}

// IsRelease reports whether a version is a release, rather than something built from source in between.
func IsRelease(version string) bool {
	return release.MatchString(version)
}
