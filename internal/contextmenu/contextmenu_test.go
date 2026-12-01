package contextmenu

import (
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
		if installed, _ := Installed(); installed {
			t.Fatal("unsupported platform reports installed")
		}
		return
	}
	before, err := Installed()
	if err != nil {
		t.Fatal(err)
	}
	if err := Add(); err != nil {
		t.Fatalf("Add: %v", err)
	}
	installed, err := Installed()
	if err != nil {
		t.Fatal(err)
	}
	if !installed {
		t.Fatal("menu not installed after Add")
	}
	if before {
		// It was already installed; leave it as we found it.
		return
	}
	if err := Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if installed, err := Installed(); err != nil || installed {
		t.Fatalf("after Remove: installed=%v err=%v", installed, err)
	}
}
