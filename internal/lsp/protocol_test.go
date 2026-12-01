package lsp

import (
	"path/filepath"
	"testing"
)

func TestFileURIRoundTrip(t *testing.T) {
	path := "/tmp/a b/go/main.go"
	uri := FileURI(path)
	if uri != "file:///tmp/a%20b/go/main.go" {
		t.Fatalf("FileURI = %q", uri)
	}
	if got := uri.Path(); got != filepath.FromSlash(path) {
		t.Fatalf("Path() = %q, want %q", got, path)
	}
}

func TestOffsetPositionRoundTrip(t *testing.T) {
	text := "package main\n// 中文 comment\nfunc main() {}\n"
	for _, off := range []int{0, 12, 16, 22, 30, len(text)} {
		pos := PositionAt(text, off)
		if got := OffsetAt(text, pos); got != off {
			t.Fatalf("offset %d -> pos %+v -> offset %d", off, pos, got)
		}
	}
}

func TestPositionAtUTF16(t *testing.T) {
	text := "a😀b\n"
	// The emoji is two UTF-16 units, so 'b' is at character 3.
	if got := PositionAt(text, 5); got.Line != 0 || got.Character != 3 {
		t.Fatalf("PositionAt(5) = %+v, want line 0 character 3", got)
	}
	if got := OffsetAt(text, Position{Line: 0, Character: 3}); got != 5 {
		t.Fatalf("OffsetAt(character 3) = %d, want 5", got)
	}
}

func TestHoverTextShapes(t *testing.T) {
	cases := []struct{ raw, want string }{
		{`"plain"`, "plain"},
		{`{"kind":"markdown","value":"**bold**"}`, "**bold**"},
		{`[{"kind":"plaintext","value":"a"}]`, "a"},
	}
	for _, c := range cases {
		if got := HoverText([]byte(c.raw)); got != c.want {
			t.Errorf("HoverText(%s) = %q, want %q", c.raw, got, c.want)
		}
	}
}
