package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/helloxz/zpad/internal/images"
	"github.com/helloxz/zpad/internal/imgurl"
	"github.com/helloxz/zpad/internal/settings"
	"github.com/helloxz/zpad/locales"
)

// newImageTestApp opens a file of name in a fresh app, with the editor
// focused, and returns the tab showing it.
func newImageTestApp(t *testing.T, name string) (*App, *ui.Tester, *Tab) {
	t.Helper()
	settingsDir := filepath.Join(t.TempDir(), "data")
	docDir := filepath.Join(t.TempDir(), "docs")
	if err := os.MkdirAll(settingsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(docDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(docDir, name)
	content := "hello\n"
	if strings.HasSuffix(name, ".md") {
		content = "# Title\n\nhello\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := loadDocument(path, 20)
	if err != nil {
		t.Fatal(err)
	}
	a := New(settings.Default(), settingsDir)
	a.addDocument(doc)
	tt := ui.NewTester(a.View, 1200, 800)
	return a, tt, a.activeTab()
}

func pastePNG(tt *ui.Tester, data []byte) {
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, data))))
	tt.Key(ui.Cmd, ui.KeyV)
}

// waitImageText frames until the buffer satisfies want, saying what it held
// when it never did: a save or an upload finishes on its own goroutine and
// comes back through the view.
func waitImageText(t *testing.T, a *App, tt *ui.Tester, tab *Tab, want func(string) bool) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		text := tab.doc.Buffer.String()
		if want(text) {
			return text
		}
		if time.Now().After(deadline) {
			t.Fatalf("buffer stayed %q", text)
		}
		time.Sleep(2 * time.Millisecond)
		tt.Frame()
	}
}

func TestPasteImageSavesInZPadsFolder(t *testing.T) {
	a, tt, tab := newImageTestApp(t, "notes.md")
	data := testPNG(t, 4, 4)

	pastePNG(tt, data)
	text := waitImageText(t, a, tt, tab, func(s string) bool {
		return strings.Contains(s, "![](")
	})
	folder := filepath.Join(a.SettingsDir, "images")
	if !strings.Contains(text, filepath.ToSlash(folder)) {
		t.Fatalf("buffer %q does not link to %q", text, folder)
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("%d pictures saved, want 1", len(entries))
	}
	saved, err := os.ReadFile(filepath.Join(folder, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != string(data) {
		t.Fatal("the saved picture differs from the clipboard's")
	}
	if !a.Settings.ImageNoticeShown {
		t.Fatal("the first local save did not note where pictures go")
	}
	if a.imageBusy != 0 {
		t.Fatalf("%d pictures still on their way", a.imageBusy)
	}
}

func TestPasteImageBesideTheDocument(t *testing.T) {
	a, tt, tab := newImageTestApp(t, "notes.md")
	a.Settings.ImageDirMode = "document"

	pastePNG(tt, testPNG(t, 3, 2))
	text := waitImageText(t, a, tt, tab, func(s string) bool {
		return strings.Contains(s, "![](images/")
	})
	folder := filepath.Join(filepath.Dir(tab.doc.Path), "images")
	if _, err := os.Stat(folder); err != nil {
		t.Fatalf("no images folder beside the document: %v", err)
	}
	if !strings.Contains(text, "![](images/") {
		t.Fatalf("buffer %q", text)
	}
}

// A document never saved has no folder to put a picture beside: its paste
// goes to ZPad's own folder, and the link says so.
func TestPasteImageInUnsavedDocumentUsesZPadsFolder(t *testing.T) {
	dir := t.TempDir()
	a := New(settings.Default(), dir)
	a.Settings.ImageDirMode = "document"
	doc := newUntitled(1, "utf-8")
	doc.Language = editor.LanguageFor("notes.md")
	if doc.Language == nil || doc.Language.Name != "Markdown" {
		t.Fatalf("untitled document is %v, want Markdown", doc.Language)
	}
	a.addDocument(doc)
	tt := ui.NewTester(a.View, 1200, 800)
	tab := a.activeTab()

	pastePNG(tt, testPNG(t, 2, 2))
	text := waitImageText(t, a, tt, tab, func(s string) bool {
		return strings.Contains(s, "![](")
	})
	if !strings.Contains(text, filepath.ToSlash(filepath.Join(dir, "images"))) {
		t.Fatalf("buffer %q does not link to ZPad's folder", text)
	}
}

func TestPasteTextStaysText(t *testing.T) {
	a, tt, tab := newImageTestApp(t, "notes.md")
	tt.SetClipboard("pasted words")
	tt.Key(ui.Cmd, ui.KeyV)
	if got := tab.doc.Buffer.String(); !strings.Contains(got, "pasted words") {
		t.Fatalf("buffer %q lacks the pasted text", got)
	}
	if _, err := os.Stat(filepath.Join(a.SettingsDir, "images")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a text paste wrote a picture")
	}
}

func TestPasteImageInOtherFilesDoesNothing(t *testing.T) {
	a, tt, tab := newImageTestApp(t, "main.go")
	pastePNG(tt, testPNG(t, 2, 2))
	tt.Frame()
	if got := tab.doc.Buffer.String(); got != "hello\n" {
		t.Fatalf("a paste changed %q", got)
	}
	if _, err := os.Stat(filepath.Join(a.SettingsDir, "images")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a paste outside Markdown wrote a picture")
	}
}

func TestPasteImageHintWhenOff(t *testing.T) {
	a, tt, tab := newImageTestApp(t, "notes.md")
	a.Settings.ImagePaste = false
	pastePNG(tt, testPNG(t, 2, 2))
	tt.Frame()
	if got := tab.doc.Buffer.String(); got != "# Title\n\nhello\n" {
		t.Fatalf("a paste with pictures off changed %q", got)
	}
	if !a.imageHintShown {
		t.Fatal("the one hint about pasting pictures being off was not given")
	}
}

func TestPasteImageUploadsToImgURL(t *testing.T) {
	old := uploadImage
	uploadImage = func(token string, albumID int, compress bool, name string, data []byte) (string, error) {
		if token != "sk-test" || albumID != 7 || !compress {
			t.Errorf("uploaded with token %q album %d compress %v", token, albumID, compress)
		}
		if !strings.HasSuffix(name, ".png") {
			t.Errorf("uploaded as %q", name)
		}
		return "https://img.example/shot.png", nil
	}
	t.Cleanup(func() { uploadImage = old })

	a, tt, tab := newImageTestApp(t, "notes.md")
	a.Settings.ImageStore = "imgurl"
	a.Settings.ImageToken = "sk-test"
	a.Settings.ImageAlbumID = 7
	a.Settings.ImageCompress = true

	pastePNG(tt, testPNG(t, 3, 3))
	text := waitImageText(t, a, tt, tab, func(s string) bool {
		return strings.Contains(s, "![](https://img.example/shot.png)")
	})
	if !strings.Contains(text, "![](https://img.example/shot.png)") {
		t.Fatalf("buffer %q", text)
	}
	if _, err := os.Stat(filepath.Join(a.SettingsDir, "images")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an ImgURL paste also wrote a local picture")
	}
}

func TestPasteImageWithoutTokenSaysSo(t *testing.T) {
	a, tt, tab := newImageTestApp(t, "notes.md")
	a.Settings.ImageStore = "imgurl"
	pastePNG(tt, testPNG(t, 2, 2))
	tt.Frame()
	if got := tab.doc.Buffer.String(); got != "# Title\n\nhello\n" {
		t.Fatalf("a paste without a token changed %q", got)
	}
}

func TestPasteImageShowsACommentUntilTheLinkIsReady(t *testing.T) {
	release := make(chan struct{})
	old := saveImage
	saveImage = func(store images.Store, docPath string, data []byte, ext string) (string, string, error) {
		<-release
		return "images/a.png", "images", nil
	}
	t.Cleanup(func() { saveImage = old })

	a, tt, tab := newImageTestApp(t, "notes.md")
	pastePNG(tt, testPNG(t, 2, 2))
	tt.Frame()
	if got := tab.doc.Buffer.String(); !strings.Contains(got, "<!-- zpad-image:") {
		t.Fatalf("buffer %q has no comment while the picture is on its way", got)
	}

	close(release)
	text := waitImageText(t, a, tt, tab, func(s string) bool {
		return strings.Contains(s, "![](images/a.png)")
	})
	if strings.Contains(text, "zpad-image") {
		t.Fatalf("buffer %q kept the comment", text)
	}
}

func TestPasteImageFailureLeavesTheBufferAsItWas(t *testing.T) {
	old := saveImage
	saveImage = func(store images.Store, docPath string, data []byte, ext string) (string, string, error) {
		return "", "", errors.New("disk full")
	}
	t.Cleanup(func() { saveImage = old })

	a, tt, tab := newImageTestApp(t, "notes.md")
	pastePNG(tt, testPNG(t, 2, 2))
	waitImageText(t, a, tt, tab, func(s string) bool {
		return s == "# Title\n\nhello\n"
	})
	if got := tab.doc.Buffer.String(); got != "# Title\n\nhello\n" {
		t.Fatalf("buffer %q", got)
	}
}

func TestPasteImageTooLarge(t *testing.T) {
	_, tt, tab := newImageTestApp(t, "notes.md")
	pastePNG(tt, make([]byte, images.MaxBytes+1))
	tt.Frame()
	if got := tab.doc.Buffer.String(); got != "# Title\n\nhello\n" {
		t.Fatalf("an oversized picture changed %q", got)
	}
}

func TestImageButtonOnlyForMarkdown(t *testing.T) {
	_, tt, _ := newImageTestApp(t, "notes.md")
	if _, ok := tt.Access(locales.ImageSettings()); !ok {
		t.Fatal("the status bar has no images button in Markdown")
	}

	_, tt, _ = newImageTestApp(t, "main.go")
	if _, ok := tt.Access(locales.ImageSettings()); ok {
		t.Fatal("the status bar shows the images button outside Markdown")
	}
}

func TestImageDialogShowsTheLocalSettings(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.openImageSettings()
	tt := ui.NewTester(a.View, 1000, 800)
	for _, want := range []string{
		locales.ImageSettings(),
		locales.ImagePasteLabel(),
		locales.ImagePasteDescription(),
		locales.ImageStoreLabel(),
		locales.ImageDirLabel(),
		locales.ImageLinkLabel(),
		locales.ImageOpenFolder(),
	} {
		if !tt.HasText(want) {
			t.Errorf("the dialog does not show %q", want)
		}
	}
}

func TestImageDialogShowsTheImgURLSettings(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.Settings.ImageStore = "imgurl"
	a.openImageSettings()
	tt := ui.NewTester(a.View, 1000, 800)
	for _, want := range []string{
		locales.ImageTokenLabel(),
		locales.ImageVerify(),
		locales.ImageCompressLabel(),
	} {
		if !tt.HasText(want) {
			t.Errorf("the dialog does not show %q", want)
		}
	}
	if _, ok := tt.Access(locales.ImageSiteLink()); !ok {
		t.Errorf("the dialog does not link %q", locales.ImageSiteLink())
	}
}

func TestPasteImageFromTheEditMenuCommand(t *testing.T) {
	a, tt, tab := newImageTestApp(t, "notes.md")
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, testPNG(t, 2, 2)))))
	tt.Command("paste")
	waitImageText(t, a, tt, tab, func(s string) bool { return strings.Contains(s, "![](") })
}

func TestPasteTextFromTheEditMenuCommand(t *testing.T) {
	_, tt, tab := newImageTestApp(t, "notes.md")
	tt.SetClipboard("from the menu")
	tt.Command("paste")
	if got := tab.doc.Buffer.String(); !strings.Contains(got, "from the menu") {
		t.Fatalf("buffer %q lacks the pasted text", got)
	}
}

func TestPasteImageFromTheEditMenuCommandInOtherFilesDoesNothing(t *testing.T) {
	a, tt, tab := newImageTestApp(t, "main.go")
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, testPNG(t, 2, 2)))))
	tt.Command("paste")
	tt.Frame()
	if got := tab.doc.Buffer.String(); got != "hello\n" {
		t.Fatalf("a paste changed %q", got)
	}
	if _, err := os.Stat(filepath.Join(a.SettingsDir, "images")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a paste outside Markdown wrote a picture")
	}
}

func TestImageAlbumRowListsTheAlbums(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.Settings.ImageStore = "imgurl"
	a.Settings.ImageToken = "sk-test"
	a.imageAlbumsToken = "sk-test"
	a.imageAlbums = []imgurl.Album{{ID: 3, Name: "Notes"}}
	a.Settings.ImageAlbumID = 3
	a.openImageSettings()
	tt := ui.NewTester(a.View, 1000, 800)
	if !tt.HasText(locales.ImageAlbumLabel()) || !tt.HasText("Notes") {
		t.Fatalf("the dialog does not list the albums; texts %q", tt.Texts())
	}
}

func TestImageErrorText(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&imgurl.Error{Msg: "invalid.token"}, locales.ImageTokenInvalid()},
		{&imgurl.Error{Msg: "no.sub"}, locales.ImageNoPlan()},
		{&imgurl.Error{Msg: "daily.limit.exceeded"}, locales.ImageQuota()},
		{&imgurl.Error{Msg: "upload.too.frequent"}, locales.ImageRate()},
		{&imgurl.Error{Msg: "invalid.image"}, locales.ImageInvalidImage()},
		{&imgurl.Error{Msg: "Exceeds the maximum size limit of 20MB"}, locales.ImageOverLimit()},
		{&imgurl.Error{Status: 429}, locales.ImageRate()},
		{context.DeadlineExceeded, locales.ImageTimeout()},
		{errors.New("boom"), "boom"},
	} {
		if got := imageErrorText(tc.err); got != tc.want {
			t.Errorf("imageErrorText(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestImageVerifyLoadsAlbums(t *testing.T) {
	old := listImageAlbums
	listImageAlbums = func(token string) ([]imgurl.Album, error) {
		if token != "sk-test" {
			t.Errorf("checked token %q", token)
		}
		return []imgurl.Album{{ID: 1, Name: "Notes"}}, nil
	}
	t.Cleanup(func() { listImageAlbums = old })

	a := New(settings.Default(), t.TempDir())
	a.Settings.ImageStore = "imgurl"
	a.Settings.ImageToken = "sk-test"
	a.openImageSettings()
	tt := ui.NewTester(a.View, 1000, 800)
	a.startImageVerify()
	for i := 0; i < 100 && a.imageAlbumsToken == ""; i++ {
		time.Sleep(2 * time.Millisecond)
		tt.Frame()
	}
	if a.imageAlbumsToken != "sk-test" || len(a.imageAlbums) != 1 || a.imageAlbums[0].Name != "Notes" {
		t.Fatalf("checked into %q %+v", a.imageAlbumsToken, a.imageAlbums)
	}
	if a.imageVerifying {
		t.Fatal("the check is still running")
	}
}

func TestImageVerifyReportsABadToken(t *testing.T) {
	old := listImageAlbums
	listImageAlbums = func(string) ([]imgurl.Album, error) {
		return nil, &imgurl.Error{Msg: "invalid.token"}
	}
	t.Cleanup(func() { listImageAlbums = old })

	a := New(settings.Default(), t.TempDir())
	a.Settings.ImageStore = "imgurl"
	a.Settings.ImageToken = "bad"
	a.openImageSettings()
	tt := ui.NewTester(a.View, 1000, 800)
	a.startImageVerify()
	for i := 0; i < 100 && a.imageVerifyErr == ""; i++ {
		time.Sleep(2 * time.Millisecond)
		tt.Frame()
	}
	if a.imageVerifyErr != locales.ImageTokenInvalid() {
		t.Fatalf("error %q, want %q", a.imageVerifyErr, locales.ImageTokenInvalid())
	}
	if a.imageVerifying {
		t.Fatal("the check is still running")
	}
}

func TestPastedImageLinkLoadsInThePreview(t *testing.T) {
	// A space in ZPad's folder: the link escapes it, and the preview's
	// lookup must take it back.
	appDir := filepath.Join(t.TempDir(), "Application Support")
	docDir := t.TempDir()
	docPath := filepath.Join(docDir, "post.md")
	data := testPNG(t, 3, 2)
	a := New(settings.Default(), t.TempDir())

	for _, tc := range []struct {
		name  string
		store images.Store
	}{
		{"app folder", images.Store{AppDir: appDir, Mode: images.DirApp}},
		{"beside the document", images.Store{AppDir: appDir, Mode: images.DirDocument}},
	} {
		dest, _, err := tc.store.Save(docPath, data, ".png")
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		// The preview's own loader, which unescapes the link first.
		doc := &Document{Path: docPath}
		src, err := a.markdownOptions(doc, ui.LightTheme()).LoadImage(dest)
		if err != nil {
			t.Fatalf("%s: preview of %q: %v", tc.name, dest, err)
		}
		bm, ok := src.(*ui.Bitmap)
		if !ok {
			t.Fatalf("%s: loaded %T, want a bitmap", tc.name, src)
		}
		if w, h := bm.Size(); w != 3 || h != 2 {
			t.Fatalf("%s: bitmap %d×%d, want 3×2", tc.name, w, h)
		}
	}
}

func TestImageStorageSegmentedControl(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.openImageSettings()
	tt := ui.NewTester(a.View, 1000, 800)
	if err := tt.Click(locales.ImageStoreImgurl()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.Settings.ImageStore != "imgurl" {
		t.Fatalf("store %q, want imgurl", a.Settings.ImageStore)
	}
	if !tt.HasText(locales.ImageTokenLabel()) {
		t.Fatal("the ImgURL fields did not appear")
	}
	if err := tt.Click(locales.ImageStoreLocal()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.Settings.ImageStore != "local" {
		t.Fatalf("store %q, want local", a.Settings.ImageStore)
	}
	if !tt.HasText(locales.ImageDirLabel()) {
		t.Fatal("the local fields did not come back")
	}
}

func TestImageCompressRowOnlyForImgURL(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.openImageSettings()
	tt := ui.NewTester(a.View, 1000, 800)
	if tt.HasText(locales.ImageCompressLabel()) {
		t.Fatal("a local store offers compression")
	}

	a.Settings.ImageStore = "imgurl"
	tt.Frame()
	if !tt.HasText(locales.ImageCompressLabel()) || !tt.HasText(locales.ImageCompressDescription()) {
		t.Fatal("an ImgURL store does not offer compression")
	}
	// The switch is there too: turning it on saves the setting.
	info, ok := tt.AccessByRole(ui.RoleSwitch, locales.ImageCompressLabel())
	if !ok {
		t.Fatal("the compression switch has no accessible name")
	}
	tt.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	tt.Frame()
	if !a.Settings.ImageCompress {
		t.Fatal("the compression switch did not change the setting")
	}
}

func TestImageMenuEntryExists(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	for _, top := range a.menuItems() {
		if top.Label != locales.MenuView() {
			continue
		}
		for _, item := range top.Submenu {
			if item.Label == locales.ImageSettingsEllipsis() {
				return
			}
		}
	}
	t.Fatal("the View menu has no images entry")
}
