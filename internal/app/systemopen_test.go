package app

import (
	"errors"
	"testing"

	"github.com/helloxz/zpad/internal/settings"
	"github.com/helloxz/zpad/locales"
)

// stubOpenWithSystem records the paths the system viewer would open, and
// answers with err.
func stubOpenWithSystem(t *testing.T, calls *[]string, err error) {
	t.Helper()
	old := openWithSystem
	openWithSystem = func(path string) error {
		*calls = append(*calls, path)
		return err
	}
	t.Cleanup(func() { openWithSystem = old })
}

func TestIsImagePath(t *testing.T) {
	for _, tt := range []struct {
		path string
		want bool
	}{
		{"/tmp/a.png", true},
		{"/tmp/a.JPG", true},
		{"/tmp/a.jpeg", true},
		{"/tmp/a.webp", true},
		{"/tmp/a.avif", true},
		// SVG is text the editor can change, so the tree keeps opening it as
		// a document.
		{"/tmp/a.svg", false},
		{"/tmp/a.txt", false},
		{"/tmp/a.png.txt", false},
		{"/tmp/photo", false},
	} {
		if got := isImagePath(tt.path); got != tt.want {
			t.Errorf("isImagePath(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

// A single click on a picture only selects it: launching an application
// belongs to the double click, so browsing a folder does not open viewers.
func TestTreeClickOnImageOnlySelects(t *testing.T) {
	dir := t.TempDir()
	path := treeFile(t, dir, "a.png")
	a, tt := previewTestApp(t, dir)
	var calls []string
	stubOpenWithSystem(t, &calls, nil)

	if err := tt.Click("a.png"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if len(calls) != 0 {
		t.Fatalf("a single click opened %q", calls)
	}
	if n := len(a.left.tabs) + len(a.right.tabs); n != 0 {
		t.Fatalf("a single click opened %d tabs", n)
	}
	if got := a.treeState.Item(a.treeSelected); got != path {
		t.Fatalf("selected %q, want %q", got, path)
	}
}

// A double click on a picture hands it to the system viewer rather than
// trying to read it as text.
func TestTreeDoubleClickOnImageOpensWithSystem(t *testing.T) {
	dir := t.TempDir()
	path := treeFile(t, dir, "a.png")
	a, tt := previewTestApp(t, dir)
	var calls []string
	stubOpenWithSystem(t, &calls, nil)

	row, ok := tt.Find("a.png")
	if !ok {
		t.Fatalf("no a.png in the tree; texts %q", tt.Texts())
	}
	doubleClick(tt, row.X+row.W/2, row.Y+row.H/2)
	tt.Frame()

	if len(calls) != 1 || calls[0] != path {
		t.Fatalf("opened %q, want [%q]", calls, path)
	}
	if n := len(a.left.tabs) + len(a.right.tabs); n != 0 {
		t.Fatalf("a double click on a picture opened %d tabs", n)
	}
}

// A text file keeps its double click: the tab opens for good and no viewer
// is launched.
func TestTreeDoubleClickOnTextStillOpensTab(t *testing.T) {
	dir := t.TempDir()
	treeFile(t, dir, "a.txt")
	a, tt := previewTestApp(t, dir)
	var calls []string
	stubOpenWithSystem(t, &calls, nil)

	row, ok := tt.Find("a.txt")
	if !ok {
		t.Fatalf("no a.txt in the tree; texts %q", tt.Texts())
	}
	doubleClick(tt, row.X+row.W/2, row.Y+row.H/2)
	eventually(t, "a.txt to open", func() bool { return len(a.left.tabs) == 1 })
	if a.left.tabs[0].temporary {
		t.Fatal("a double click left the tab a preview")
	}
	if len(calls) != 0 {
		t.Fatalf("a text file went to the system viewer: %q", calls)
	}
}

// A system with no default application for a picture tells in a toast.
func TestOpenWithSystemFailureTells(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	var calls []string
	stubOpenWithSystem(t, &calls, errors.New("no application"))

	a.openWithSystemApp("/tmp/a.png")

	if len(a.pendingToasts) != 1 {
		t.Fatalf("%d toasts, want 1", len(a.pendingToasts))
	}
	toast := a.pendingToasts[0]
	if toast.Title != locales.OpenWithSystemFailed() {
		t.Fatalf("title %q, want %q", toast.Title, locales.OpenWithSystemFailed())
	}
	if toast.Description != "no application" {
		t.Fatalf("description %q, want the system's error", toast.Description)
	}
}
