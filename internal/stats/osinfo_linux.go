//go:build linux

package stats

import (
	"os"
	"strings"
)

// osVersion prefers the distribution's own name and version, then falls
// back to the kernel release. Both are plain files, so no process starts.
func osVersion() string {
	if data, err := os.ReadFile("/etc/os-release"); err == nil {
		if v := parseOSRelease(data); v != "" {
			return v
		}
	}
	if data, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		return strings.TrimSpace(string(data))
	}
	return ""
}
