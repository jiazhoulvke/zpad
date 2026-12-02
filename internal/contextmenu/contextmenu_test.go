package contextmenu

import (
	"golang.org/x/sys/windows/registry"
	"runtime"
	"testing"
)

func TestSupported(t *testing.T) {
	want := runtime.GOOS == "windows"
	if got := Supported(); got != want {
		t.Fatalf("Supported() = %v, want %v", got, want)
	}
}

// On non-Windows the operations are harmless no-ops. On Windows, installing
// and then removing must round-trip without leaving the menu behind.
func TestAddRemoveRoundTrip(t *testing.T) {
	if !Supported() {
		if err := Add(); err != nil {
			t.Fatalf("Add on unsupported platform: %v", err)
		}
		if err := Remove(); err != nil {
			t.Fatalf("Remove on unsupported platform: %v", err)
		}
		if installed, _, _ := Installed(); installed {
			t.Fatal("unsupported platform reports installed")
		}
		return
	}
	useTestRoots(t)
	before, _, err := Installed()
	if err != nil {
		t.Fatal(err)
	}
	if before {
		t.Fatal("test roots should start empty")
	}
	if err := Add(); err != nil {
		t.Fatalf("Add: %v", err)
	}
	installed, _, err := Installed()
	if err != nil {
		t.Fatal(err)
	}
	if !installed {
		t.Fatal("menu not installed after Add")
	}
	if err := Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if installed, _, err := Installed(); err != nil || installed {
		t.Fatalf("after Remove: installed=%v err=%v", installed, err)
	}
}

// A menu that exists but points at a different executable is reported as
// stale rather than absent, so Settings can offer a repair action.
func TestStaleInstallation(t *testing.T) {
	if !Supported() {
		return
	}
	useTestRoots(t)
	// Point the command at a different path to simulate an old install.
	key, _, err := registry.CreateKey(registry.CURRENT_USER, folderKey+`\command`, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	key.SetStringValue("", `"C:\old\ZPad.exe" "%V"`)
	key.Close()
	t.Cleanup(func() { _ = Remove() })

	installed, stale, err := Installed()
	if err != nil {
		t.Fatal(err)
	}
	if installed || !stale {
		t.Fatalf("installed=%v stale=%v, want false/true", installed, stale)
	}
	// Repair via Add, then it should be installed and not stale.
	if err := Add(); err != nil {
		t.Fatal(err)
	}
	installed, stale, err = Installed()
	if err != nil || !installed || stale {
		t.Fatalf("after Add: installed=%v stale=%v err=%v", installed, stale, err)
	}
}
