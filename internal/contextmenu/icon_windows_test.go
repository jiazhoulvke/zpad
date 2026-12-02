//go:build windows

package contextmenu

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// The shell menu carries an Icon value pointing at ZPad's own executable,
// so Explorer draws the app icon beside the menu entry.
func TestIconValue(t *testing.T) {
	useTestRoots(t)
	if err := Add(); err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	exe, _ = filepath.Abs(exe)
	for _, root := range []string{folderKey, backgroundKey} {
		k, err := registry.OpenKey(registry.CURRENT_USER, root, registry.QUERY_VALUE)
		if err != nil {
			t.Fatalf("open %s: %v", root, err)
		}
		icon, _, err := k.GetStringValue("Icon")
		k.Close()
		if err != nil {
			t.Fatalf("Icon value %s: %v", root, err)
		}
		want := `"` + exe + `",0`
		if icon != want {
			t.Fatalf("Icon = %q, want %q", icon, want)
		}
		t.Logf("%s Icon = %q", root, icon)
	}
	if err := Remove(); err != nil {
		t.Fatal(err)
	}
}
