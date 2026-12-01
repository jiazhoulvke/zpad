package files

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func writeTree(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func walkAll(t *testing.T, root string, cancel <-chan struct{}) []string {
	t.Helper()
	var out []string
	WalkTextFiles(root, cancel, func(path string) bool {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, filepath.ToSlash(rel))
		return true
	})
	sort.Strings(out)
	return out
}

func TestWalkTextFilesSkipsBuiltinsAndHidden(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir,
		"a.txt", "sub/b.go", ".hidden/secret.txt", ".dotfile",
		".git/config", "node_modules/pkg/index.js", "vendor/x.go")
	got := walkAll(t, dir, nil)
	want := []string{"a.txt", "sub/b.go", "vendor/x.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("walk = %q, want %q", got, want)
	}
}

func TestWalkTextFilesRespectsGitignore(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir,
		".gitignore", "keep.go", "drop.log", "build/out.go", "src/a.go", "src/drop.tmp")
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"),
		[]byte("*.log\n/build/\n!drop.log\ntmp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := walkAll(t, dir, nil)
	want := []string{"drop.log", "keep.go", "src/a.go", "src/drop.tmp"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("walk = %q, want %q", got, want)
	}
}

func TestWalkTextFilesNestedGitignore(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, "top/a.go", "sub/b.go", "sub/c.go", "sub/.gitignore")
	if err := os.WriteFile(filepath.Join(dir, "sub", ".gitignore"),
		[]byte("b.go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := walkAll(t, dir, nil)
	want := []string{"sub/c.go", "top/a.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("walk = %q, want %q", got, want)
	}
}

func TestWalkTextFilesCancelStopsEarly(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, "a", "b", "c", "d")
	cancel := make(chan struct{})
	close(cancel)
	if got := walkAll(t, dir, cancel); len(got) != 0 {
		t.Fatalf("cancelled walk returned %q", got)
	}
}

func TestWalkTextFilesStopsWhenFnSaysSo(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, "a", "b", "c")
	calls := 0
	WalkTextFiles(dir, nil, func(string) bool { calls++; return false })
	if calls != 1 {
		t.Fatalf("fn called %d times, want 1", calls)
	}
}

func TestGlobMatch(t *testing.T) {
	cases := []struct {
		name, pat string
		want      bool
	}{
		{"a.go", "*.go", true},
		{"a.txt", "*.go", false},
		{"abc", "a?c", true},
		{"ac", "a?c", false},
		{"src/a.go", "src/*.go", true},
		{"a/b/c.go", "*.go", true},
	}
	for _, c := range cases {
		if got := globMatch(c.name, c.pat); got != c.want {
			t.Errorf("globMatch(%q,%q) = %v, want %v", c.name, c.pat, got, c.want)
		}
	}
}
