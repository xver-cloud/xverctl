// Package version holds the build information, set by the linker.
package version

import (
	"fmt"
	"runtime"
)

var (
	// Version is the semantic version of this build, without the leading v.
	Version = "0.0.0-dev"
	// Commit is the git commit of this build.
	Commit = "none"
	// Date is when this build was made, RFC 3339.
	Date = "unknown"
)

// UserAgent is sent with every request.
func UserAgent() string {
	return fmt.Sprintf("xverctl/%s (%s/%s)", Version, runtime.GOOS, runtime.GOARCH)
}

// ClientHeader is the value of X-Xver-Client. mode is cli or mcp.
func ClientHeader(mode string) string {
	return fmt.Sprintf("xverctl/%s; mode=%s", Version, mode)
}
