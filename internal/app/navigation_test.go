package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/helloxz/zpad/internal/settings"
)

// A go-back step returns the caret to where the jump started, and a
// following go-forward returns it to the target.
func TestNavigateBackAndForward(t *testing.T) {
	dir := t.TempDir()
	from := docAt(filepath.Join(dir, "from.go"), "one\ntwo\nthree\nfour\n")
	to := docAt(filepath.Join(dir, "to.go"), "alpha\nbeta\ngamma\ndelta\n")
	a := New(settings.Default(), dir)
	a.addDocument(from)
	a.addDocument(to)
	tt := ui.NewTester(a.View, 900, 700)
	for range 2 {
		tt.Frame()
	}

	tabFrom := a.tabForDocument(from)
	p := tabFrom.doc.Buffer.Offset(editor.Pos{Line: 2, Col: 1})
	tabFrom.state.Select(p, p)
	tt.Frame()
	a.pushNav(a.navLocation(tabFrom))

	tabTo := a.tabForDocument(to)
	pos := tabTo.doc.Buffer.Offset(editor.Pos{Line: 3, Col: 2})
	tabTo.state.Select(pos, pos)
	tt.Frame()

	a.navigateBack()
	tt.Frame()
	if got := a.tabForDocument(from).state.CursorPos(); got.Line != 2 || got.Col != 1 {
		t.Fatalf("back landed at %+v, want line 2 col 1", got)
	}
	a.navigateForward()
	tt.Frame()
	if got := a.tabForDocument(to).state.CursorPos(); got.Line != 3 || got.Col != 2 {
		t.Fatalf("forward landed at %+v, want line 3 col 2", got)
	}
}

// Going back skips a location whose file was closed instead of crashing.
func TestNavigateBackSkipsClosedDocument(t *testing.T) {
	dir := t.TempDir()
	a := New(settings.Default(), dir)
	openPath := filepath.Join(dir, "open.go")
	a.navBack = append(a.navBack,
		navLocation{path: openPath, pos: editor.Pos{Line: 2}},
		navLocation{path: filepath.Join(dir, "closed.go"), pos: editor.Pos{Line: 1}})
	a.addDocument(docAt(openPath, "a\nb\nc\n"))
	tt := ui.NewTester(a.View, 900, 700)
	for range 2 {
		tt.Frame()
	}

	a.navigateBack()
	tt.Frame()
	doc := a.findDocument(openPath)
	if doc == nil {
		t.Fatal("the open document vanished")
	}
	if got := a.tabForDocument(doc).state.CursorPos(); got.Line != 2 {
		t.Fatalf("back landed at line %d, want 2", got.Line)
	}
}

func TestPushNavClearsForward(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.navForward = append(a.navForward, navLocation{path: "x", pos: editor.Pos{Line: 1}})
	a.pushNav(navLocation{path: "y", pos: editor.Pos{Line: 2}})
	if len(a.navForward) != 0 {
		t.Fatal("a new jump kept the forward stack")
	}
	if len(a.navBack) != 1 {
		t.Fatalf("back stack = %d, want 1", len(a.navBack))
	}
}

// The mouse's side buttons navigate history, just like Alt+Left/Right.
func TestMouseSideButtonsNavigate(t *testing.T) {
	dir := t.TempDir()
	from := docAt(filepath.Join(dir, "from.go"), "one\ntwo\nthree\n")
	to := docAt(filepath.Join(dir, "to.go"), "alpha\nbeta\ngamma\n")
	a := New(settings.Default(), dir)
	a.addDocument(from)
	a.addDocument(to)
	tt := ui.NewTester(a.View, 900, 700)
	for range 2 {
		tt.Frame()
	}

	tabFrom := a.tabForDocument(from)
	p := tabFrom.doc.Buffer.Offset(editor.Pos{Line: 1, Col: 0})
	tabFrom.state.Select(p, p)
	tt.Frame()
	a.pushNav(a.navLocation(tabFrom))

	tabTo := a.tabForDocument(to)
	q := tabTo.doc.Buffer.Offset(editor.Pos{Line: 2, Col: 0})
	tabTo.state.Select(q, q)
	tt.Frame()

	// Side-button back.
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if got := a.tabForDocument(from).state.CursorPos(); got.Line != 1 {
		t.Fatalf("mouse back landed at line %d, want 1", got.Line)
	}

	// Side-button forward.
	tt.Key(0, ui.KeyForward)
	tt.Frame()
	if got := a.tabForDocument(to).state.CursorPos(); got.Line != 2 {
		t.Fatalf("mouse forward landed at line %d, want 2", got.Line)
	}
}
