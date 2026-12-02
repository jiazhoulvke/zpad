//go:build windows

package contextmenu

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

// useTestRoots redirects the shell menu keys to throwaway locations under
// HKCU for the duration of a test. The real "Open in ZPad" entries belong to
// the user, and a test run must never install, repair or remove them.
func useTestRoots(t *testing.T) {
	t.Helper()

	oldFolder, oldBackground := folderKey, backgroundKey
	suffix := "ZPadTest-" + t.Name()
	folderKey = `Software\Classes\Directory\shell\` + suffix
	backgroundKey = `Software\Classes\Directory\Background\shell\` + suffix

	// Clean up anything a previous interrupted run left behind, both before
	// and after the test.
	removeKeys := func() {
		_ = registry.DeleteKey(registry.CURRENT_USER, backgroundKey+`\command`)
		_ = registry.DeleteKey(registry.CURRENT_USER, backgroundKey)
		_ = registry.DeleteKey(registry.CURRENT_USER, folderKey+`\command`)
		_ = registry.DeleteKey(registry.CURRENT_USER, folderKey)
	}
	removeKeys()
	t.Cleanup(func() {
		removeKeys()
		folderKey, backgroundKey = oldFolder, oldBackground
	})
}
