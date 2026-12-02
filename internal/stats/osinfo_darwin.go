//go:build darwin

package stats

import (
	"strings"
	"syscall"
)

// osVersion reads macOS's product version without starting a process:
// sw_vers would be a shell away, and the sysctl is right there.
func osVersion() string {
	raw, err := syscall.Sysctl("kern.osproductversion")
	if err != nil {
		return ""
	}
	return majorMinor(strings.TrimRight(raw, "\x00"))
}
