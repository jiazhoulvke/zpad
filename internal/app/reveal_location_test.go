package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/helloxz/zpad/internal/settings"
)

// A reveal into an already open document lands on its tab without reading
// anything from disk, and leaves the tab permanent rather than a preview.
func TestRevealLocationOpensDocumentAtLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte("package main\n\nfunc main() {\n\tprintln(1)\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := New(settings.Default(), dir)
	tab := a.addDocumentAtMode(-1, docAt(path, "package main\n\nfunc main() {\n\tprintln(1)\n}\n"), false)
	if tab == nil {
		t.Fatal("no tab")
	}
	tab.preview = true
	tt := ui.NewTester(a.View, 900, 700)
	tt.Frame()

	a.revealLocation(revealRequest{path: path, line: 3, col: 1, selLen: 7})
	tt.Frame()

	st := tab.state
	pos := st.CursorPos()
	if pos.Line != 3 || pos.Col != 8 {
		t.Fatalf("cursor at %+v, want line 3 col 8", pos)
	}
	if tab.preview {
		t.Fatal("reveal left a preview tab")
	}
}

// A reveal into a file no tab shows reads it in the background and lands
// once the tab exists. This is the chain the search and LSP share.
func TestRevealLocationOpensUnreadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "latent.go")
	if err := os.WriteFile(path, []byte("one\ntwo\nthree\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := New(settings.Default(), dir)
	tt := ui.NewTester(a.View, 900, 700)

	a.revealLocation(revealRequest{path: path, line: 2, col: 0})
	tt.Frame()

	doc := a.findDocument(path)
	if doc == nil {
		t.Fatal("the revealed file was not opened")
	}
	tab := a.tabForDocument(doc)
	if tab == nil {
		t.Fatal("no tab for the revealed file")
	}
	pos := tab.state.CursorPos()
	if pos.Line != 2 || pos.Col != 0 {
		t.Fatalf("cursor at %+v, want line 2 col 0", pos)
	}
	if len(a.pendingReveal) != 0 {
		t.Fatalf("pendingReveal still holds %d paths", len(a.pendingReveal))
	}
}

// A failed open must drop the queued reveal so nothing lands later against
// a document that never appeared.
func TestFailedOpenDropsPendingReveal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "missing.go")
	a := New(settings.Default(), dir)
	a.pendingReveal[path] = append(a.pendingReveal[path],
		revealRequest{path: path, line: 1, col: 0})

	a.reportOpenFailures([]openFailure{{path: path, name: "missing.go", reason: "absent"}})

	if len(a.pendingReveal[path]) != 0 {
		t.Fatal("failed open left a pending reveal")
	}
}

// Two reveals into the same unread file are served FIFO: the last one wins
// the caret, and no request is left behind.
func TestRevealLocationQueuesMultipleRequests(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lines.txt")
	if err := os.WriteFile(path, []byte("a\nb\nc\nd\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := New(settings.Default(), dir)
	tt := ui.NewTester(a.View, 900, 700)

	a.revealLocation(revealRequest{path: path, line: 1, col: 0})
	a.revealLocation(revealRequest{path: path, line: 3, col: 0})
	tt.Frame()

	doc := a.findDocument(path)
	if doc == nil {
		t.Fatal("no document")
	}
	tab := a.tabForDocument(doc)
	if tab == nil {
		t.Fatal("no tab")
	}
	if pos := tab.state.CursorPos(); pos.Line != 3 {
		t.Fatalf("cursor at line %d, want the last queued reveal's line 3", pos.Line)
	}
	if len(a.pendingReveal) != 0 {
		t.Fatal("queue not drained")
	}
}

func TestRevealInTabIgnoresNil(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.revealInTab(nil, revealRequest{line: 1})
}

func TestRevealLocationIgnoresEmptyPath(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.revealLocation(revealRequest{line: 1})
	if len(a.pendingReveal) != 0 {
		t.Fatal("empty path queued a reveal")
	}
}
