package stats

import (
	"strconv"
	"strings"
)

// OSVersion names the system the app runs on, shortened to what the stats
// dashboard needs: "15.3" on macOS, "11 23H2" on Windows, "Ubuntu 24.04"
// on Linux. It returns "" when nothing can be read.
func OSVersion() string {
	return sanitizeVersion(osVersion())
}

// majorMinor drops a macOS patch number: 15.3.1 reads as 15.3.
func majorMinor(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return parts[0]
	}
	return parts[0] + "." + parts[1]
}

// formatWindowsVersion names Windows 11 by its build number, as
// ProductName still says Windows 10 on 11.
func formatWindowsVersion(build, display string) string {
	build = strings.TrimSpace(build)
	display = strings.TrimSpace(display)
	name := ""
	if n, err := strconv.Atoi(build); err == nil {
		switch {
		case n >= 22000:
			name = "11"
		case n > 0:
			name = "10"
		}
	}
	switch {
	case name != "" && display != "":
		return name + " " + display
	case name != "" && build != "":
		return name + " " + build
	case name != "":
		return name
	case display != "":
		return display
	}
	return build
}

// parseOSRelease turns /etc/os-release into "Ubuntu 24.04". VERSION is a
// fallback for distributions that carry no VERSION_ID.
func parseOSRelease(data []byte) string {
	values := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		values[strings.TrimSpace(key)] = value
	}
	name := values["NAME"]
	if name == "" {
		name = values["ID"]
	}
	version := values["VERSION_ID"]
	if version == "" {
		version = values["VERSION"]
	}
	switch {
	case name != "" && version != "":
		return name + " " + version
	case name != "":
		return name
	case version != "":
		return version
	}
	return ""
}

func sanitizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, v)
	if len(v) > 64 {
		v = v[:64]
	}
	return v
}
