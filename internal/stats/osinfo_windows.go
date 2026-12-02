//go:build windows

package stats

import "golang.org/x/sys/windows/registry"

// osVersion reads the Windows version from the registry. ProductName still
// says Windows 10 on 11, so the build number decides, and DisplayVersion
// names the release (23H2). No console window is created.
func osVersion() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SOFTWARE\Microsoft\Windows NT\CurrentVersion`,
		registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer k.Close()

	build, _, _ := k.GetStringValue("CurrentBuildNumber")
	display, _, _ := k.GetStringValue("DisplayVersion")
	if display == "" {
		display, _, _ = k.GetStringValue("ReleaseId")
	}
	return formatWindowsVersion(build, display)
}
