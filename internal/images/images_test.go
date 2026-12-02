package images

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestExtTakesOnlySupportedPictures(t *testing.T) {
	for _, tc := range []struct {
		name string
		want string
	}{
		{"shot.png", ".png"},
		{"photo.JPG", ".jpg"},
		{"anim.gif", ".gif"},
		{"photo.webp", ".webp"},
		{"old.bmp", ".bmp"},
		{"drawing.svg", ""},
		{"notes.txt", ""},
		{"clip.MP4", ""},
	} {
		if got := Ext(tc.name); got != tc.want {
			t.Errorf("Ext(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPictureNamesUnsupportedPictures(t *testing.T) {
	for _, name := range []string{"a.png", "a.svg", "a.heic", "a.tiff"} {
		if !Picture(name) {
			t.Errorf("Picture(%q) = false", name)
		}
	}
	for _, name := range []string{"a.txt", "a.go", "noextension"} {
		if Picture(name) {
			t.Errorf("Picture(%q) = true", name)
		}
	}
}

func TestTarget(t *testing.T) {
	app := filepath.Join(t.TempDir(), "ZPad")
	doc := filepath.Join(t.TempDir(), "notes", "post.md")
	custom := filepath.Join(t.TempDir(), "pictures")

	for _, tc := range []struct {
		name     string
		store    Store
		docPath  string
		wantDir  string
		relative bool
	}{
		{"app", Store{AppDir: app, Mode: DirApp}, doc, filepath.Join(app, "images"), false},
		{"document", Store{AppDir: app, Mode: DirDocument}, doc, filepath.Join(filepath.Dir(doc), "images"), true},
		{"document unsaved", Store{AppDir: app, Mode: DirDocument}, "", filepath.Join(app, "images"), false},
		{"custom", Store{AppDir: app, Mode: DirCustom, Custom: custom}, doc, custom, false},
		{"custom empty", Store{AppDir: app, Mode: DirCustom}, doc, filepath.Join(app, "images"), false},
		{"unknown mode", Store{AppDir: app, Mode: "elsewhere"}, doc, filepath.Join(app, "images"), false},
	} {
		dir, relative := tc.store.Target(tc.docPath)
		if dir != tc.wantDir || relative != tc.relative {
			t.Errorf("%s: Target = %q relative=%v, want %q relative=%v",
				tc.name, dir, relative, tc.wantDir, tc.relative)
		}
	}
}

func TestEscape(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"images/a.png", "images/a.png"},
		{"/Users/me/Application Support/a.png", "/Users/me/Application%20Support/a.png"},
		{"/a(b)/c.png", "/a%28b%29/c.png"},
		{"/a#b.png", "/a%23b.png"},
		{"/a?b.png", "/a%3Fb.png"},
		{"/a%b.png", "/a%25b.png"},
		{"/a<b>.png", "/a%3Cb%3E.png"},
		{`C:\Users\me\a.png`, "C:%5CUsers%5Cme%5Ca.png"},
	} {
		if got := Escape(tc.in); got != tc.want {
			t.Errorf("Escape(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDestination(t *testing.T) {
	doc := filepath.Join("docs", "post.md")
	abs := filepath.Join("docs", "images", "a.png")
	if got, want := Destination(abs, filepath.Dir(doc), true), "images/a.png"; got != want {
		t.Fatalf("relative destination %q, want %q", got, want)
	}
	if got, want := Destination(abs, filepath.Dir(doc), false), filepath.ToSlash(abs); got != want {
		t.Fatalf("absolute destination %q, want %q", got, want)
	}
}

var imageNamePattern = regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{4}\.png$`)

func TestSaveInZPadsFolder(t *testing.T) {
	app := t.TempDir()
	docDir := t.TempDir()
	doc := filepath.Join(docDir, "post.md")
	store := Store{AppDir: app, Mode: DirApp}

	dest, path, err := store.Save(doc, []byte("PNGDATA"), ".png")
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Dir(path); got != filepath.Join(app, "images") {
		t.Fatalf("saved in %q, want %q", got, filepath.Join(app, "images"))
	}
	if !imageNamePattern.MatchString(filepath.Base(path)) {
		t.Fatalf("name %q does not look like a pasted picture", filepath.Base(path))
	}
	if want := Escape(filepath.ToSlash(path)); dest != want {
		t.Fatalf("destination %q, want %q", dest, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "PNGDATA" {
		t.Fatalf("saved %q", data)
	}
}

func TestSaveBesideTheDocument(t *testing.T) {
	app := t.TempDir()
	docDir := t.TempDir()
	doc := filepath.Join(docDir, "post.md")
	store := Store{AppDir: app, Mode: DirDocument}

	dest, path, err := store.Save(doc, []byte("x"), ".jpg")
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Dir(path); got != filepath.Join(docDir, "images") {
		t.Fatalf("saved in %q, want the document's folder", got)
	}
	if got, want := dest, "images/"+filepath.Base(path); got != want {
		t.Fatalf("destination %q, want %q", got, want)
	}
	if !strings.HasSuffix(path, ".jpg") {
		t.Fatalf("saved %q without the picture's extension", path)
	}
}

func TestSaveCustomFolder(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "pics")
	store := Store{AppDir: t.TempDir(), Mode: DirCustom, Custom: custom}
	dest, path, err := store.Save(filepath.Join(t.TempDir(), "post.md"), []byte("x"), ".png")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != custom {
		t.Fatalf("saved in %q, want %q", filepath.Dir(path), custom)
	}
	if !filepath.IsAbs(dest) && !strings.HasPrefix(dest, "/") {
		t.Fatalf("custom destination %q is not absolute", dest)
	}
}
