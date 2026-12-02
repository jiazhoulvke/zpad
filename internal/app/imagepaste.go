package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/helloxz/zpad/internal/images"
	"github.com/helloxz/zpad/internal/imgurl"
	"github.com/helloxz/zpad/locales"
)

const (
	// imageUploadTimeout covers a whole upload, body included: a screenshot
	// is a few megabytes and the host answers in seconds, so a request
	// still open after this is gone.
	imageUploadTimeout = 60 * time.Second
	// imageAlbumsTimeout covers listing the albums when the token is
	// checked in the dialog.
	imageAlbumsTimeout = 15 * time.Second
	// imagePlaceholder opens and closes the comment a paste leaves in the
	// buffer while its picture is on its way.
	imagePlaceholder = "<!-- zpad-image:%s -->"
)

// imageWorkers bounds the pictures saved or uploaded at once, so a burst
// of pastes does not open a connection each.
var imageWorkers = make(chan struct{}, 2)

// saveImage stores a picture in its local folder and returns the Markdown
// destination and the folder it went to. It is a variable so tests can
// record a paste without writing a picture.
var saveImage = func(store images.Store, docPath string, data []byte, ext string) (dest, dir string, err error) {
	dest, path, err := store.Save(docPath, data, ext)
	if err != nil {
		return "", "", err
	}
	return dest, filepath.Dir(path), nil
}

// uploadImage puts a picture on ImgURL and returns its address. It is a
// variable so tests can keep the network out of the view.
var uploadImage = func(token string, albumID int, compress bool, name string, data []byte) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), imageUploadTimeout)
	defer cancel()
	img, err := imgurl.Client{Token: token, UserAgent: "ZPad/" + Version}.
		Upload(ctx, name, data, imgurl.UploadOptions{AlbumID: albumID, Compress: compress})
	if err != nil {
		return "", err
	}
	return img.URL, nil
}

// listImageAlbums reads the albums of the account a token names, which also
// says whether the token works. It is a variable for the tests.
var listImageAlbums = func(token string) ([]imgurl.Album, error) {
	ctx, cancel := context.WithTimeout(context.Background(), imageAlbumsTimeout)
	defer cancel()
	return imgurl.Client{Token: token, UserAgent: "ZPad/" + Version}.Albums(ctx)
}

// imagePaste is one picture pasted into a tab whose link the buffer does not
// hold yet. The buffer gets a comment while the picture is saved or
// uploaded, which the link replaces; a result that comes first is written
// in place of the comment, so a fast save never flashes one.
type imagePaste struct {
	tab      *Tab
	token    string
	link     string
	dir      string
	err      error
	done     bool
	inserted bool
	local    bool
}

// imageResult is what a save or an upload produced, sent back to the main
// thread through App.imageResults.
type imageResult struct {
	paste *imagePaste
	link  string
	dir   string
	err   error
}

// imageAlbumResult is what checking a token produced, sent back through
// App.imageAlbumResults as imageResult is.
type imageAlbumResult struct {
	token  string
	albums []imgurl.Album
	err    error
}

// drainImageResults applies the saves, uploads and token checks that
// finished since the last frame. It runs on the main thread as the view
// builds, so the buffer, the selections and the dialog change there alone.
func (a *App) drainImageResults() {
	for {
		select {
		case r := <-a.imageResults:
			a.applyImageResult(r)
		case r := <-a.imageAlbumResults:
			a.applyImageAlbumResult(r)
		default:
			return
		}
	}
}

func (a *App) applyImageAlbumResult(r imageAlbumResult) {
	a.imageVerifying = false
	if r.err != nil {
		a.imageVerifyErr = imageErrorText(r.err)
		a.imageAlbums = nil
		a.imageAlbumsToken = ""
		return
	}
	a.imageAlbums = r.albums
	a.imageAlbumsToken = r.token
	a.imageVerifyErr = ""
}

func (a *App) applyImageResult(r imageResult) {
	p := r.paste
	if p == nil {
		return
	}
	p.done, p.link, p.dir, p.err = true, r.link, r.dir, r.err
	a.imageBusy = max(a.imageBusy-1, 0)
	if p.err != nil {
		if p.inserted {
			replaceEditorText(p.tab.state, p.token, "")
		}
		a.dropImagePaste(p)
		if p.local {
			a.SetErrorToast(locales.ImageSaveFailed(), imageSaveErrorText(p.err))
		} else {
			a.SetErrorToast(locales.ImageUploadFailed(), imageErrorText(p.err))
		}
		return
	}
	if p.inserted {
		replaceEditorText(p.tab.state, p.token, imageLink(p.link))
		if p.local {
			a.imageSavedNotice(p.dir)
		}
		a.dropImagePaste(p)
	}
	if p.local && a.Settings.SidebarOpen {
		// The images folder may be one the sidebar shows.
		a.refreshTrees()
	}
}

// flushImagePastes writes the comment, or the link when it is already known,
// where the tab's pastes went, before the editor of the frame is built.
func (a *App) flushImagePastes(tab *Tab) {
	if len(a.imagePastes) == 0 {
		return
	}
	var inserts []string
	var notices []string
	kept := a.imagePastes[:0]
	for _, p := range a.imagePastes {
		if p.tab != tab || p.inserted {
			kept = append(kept, p)
			continue
		}
		switch {
		case p.done && p.err != nil:
			// The result came before the frame could show a comment.
			continue
		case p.done:
			inserts = append(inserts, imageLink(p.link))
			p.inserted = true
			if p.local {
				notices = append(notices, p.dir)
			}
		default:
			inserts = append(inserts, p.token)
			p.inserted = true
			kept = append(kept, p)
		}
	}
	a.imagePastes = kept
	for _, s := range inserts {
		if tab.state != nil {
			tab.state.Insert(s)
		}
	}
	for _, dir := range notices {
		a.imageSavedNotice(dir)
	}
}

func (a *App) dropImagePaste(p *imagePaste) {
	for i, q := range a.imagePastes {
		if q == p {
			a.imagePastes = append(a.imagePastes[:i], a.imagePastes[i+1:]...)
			return
		}
	}
}

// clipboardPictures sorts the clipboard's files into the pictures a paste
// takes and the pictures it does not.
func clipboardPictures(svc ui.Services) (taken, unsupported []string) {
	files, _ := svc.ReadClipboardData(transfer.FileList, transfer.URIList).Files()
	for _, f := range files {
		switch {
		case images.Ext(f) != "":
			taken = append(taken, f)
		case images.Picture(f):
			unsupported = append(unsupported, f)
		}
	}
	return taken, unsupported
}

// imageInput takes a paste into a Markdown editor when the clipboard holds
// a picture: the Edit menu's edit command, which is how macOS delivers
// Cmd+V, and the key itself elsewhere, where it comes before the menu. A
// text paste is left to the editor.
func (a *App) imageInput(tab *Tab, ev ui.InputEvent) bool {
	if tab == nil || tab.preview || tab.doc == nil || tab.doc.ReadOnly ||
		!isMarkdownDoc(tab.doc) {
		return false
	}
	switch ev.Kind {
	case ui.InputCommand:
		if ev.Text != "paste" && ev.Text != "pasteAndMatchStyle" {
			return false
		}
	case ui.InputKeyDown:
		if ev.Key != ui.KeyV || ev.Mods != ui.Cmd || ev.Repeat {
			return false
		}
	default:
		return false
	}
	if a.frame == nil {
		return false
	}
	svc := a.frame.Services()
	return a.takeImagePaste(svc, tab, svc.ReadClipboard())
}

// takeImagePaste takes a paste of a picture, or of a picture file, and
// reports whether it did. Text pastes stay the editor's.
func (a *App) takeImagePaste(svc ui.Services, tab *Tab, text string) bool {
	if text != "" || tab == nil || tab.doc == nil || tab.doc.ReadOnly ||
		!isMarkdownDoc(tab.doc) {
		return false
	}
	takenFiles, unsupported := clipboardPictures(svc)
	hasPNG := slices.Contains(svc.ClipboardFormats(), transfer.PNG)
	if len(takenFiles) == 0 && len(unsupported) == 0 && !hasPNG {
		return false
	}
	if !a.Settings.ImagePaste {
		a.hintImagePaste()
		return false
	}
	if len(takenFiles) == 0 && len(unsupported) > 0 {
		a.SetToast(locales.ImageUnsupported())
		return true
	}
	if len(takenFiles) > 0 {
		if len(takenFiles) > 1 {
			a.SetToast(locales.ImageOnlyOne())
		}
		path := takenFiles[0]
		info, err := os.Stat(path)
		if err != nil {
			a.SetErrorToast(locales.ImageSaveFailed(), err.Error())
			return true
		}
		if info.Size() > images.MaxBytes {
			a.SetToast(locales.ImageTooLarge())
			return true
		}
		data, err := os.ReadFile(path)
		if err != nil {
			a.SetErrorToast(locales.ImageSaveFailed(), err.Error())
			return true
		}
		if len(data) > images.MaxBytes {
			a.SetToast(locales.ImageTooLarge())
			return true
		}
		return a.startImagePaste(tab, data, images.Ext(path), filepath.Base(path))
	}
	data := clipboardPNG(svc)
	if len(data) == 0 {
		return false
	}
	if len(data) > images.MaxBytes {
		a.SetToast(locales.ImageTooLarge())
		return true
	}
	name := "zpad-" + time.Now().Format("20060102-150405") + ".png"
	return a.startImagePaste(tab, data, ".png", name)
}

// clipboardPNG returns the clipboard's picture as PNG. The backend turns
// the system's own format into one, a screenshot on macOS arriving as TIFF
// and on Windows as a bitmap.
func clipboardPNG(svc ui.Services) []byte {
	for _, item := range svc.ReadClipboardData(transfer.PNG).Items() {
		if data, err := item.Read(transfer.PNG); err == nil && len(data) > 0 {
			return data
		}
	}
	return nil
}

// startImagePaste takes a picture the paste gave and sends it to its folder
// or to ImgURL, off the main thread. It reports whether the paste was
// taken, which it is unless no token is set for ImgURL.
func (a *App) startImagePaste(tab *Tab, data []byte, ext, name string) bool {
	local := a.Settings.ImageStore != "imgurl"
	token := strings.TrimSpace(a.Settings.ImageToken)
	if !local && token == "" {
		a.SetToast(locales.ImageNoToken())
		return true
	}
	// The settings belong to the main thread; take what the save needs
	// before the goroutine runs.
	store := images.Store{
		AppDir: a.SettingsDir,
		Mode:   a.Settings.ImageDirMode,
		Custom: a.Settings.ImageDir,
	}
	docPath := tab.doc.Path
	album := a.Settings.ImageAlbumID
	compress := a.Settings.ImageCompress

	p := &imagePaste{tab: tab, token: newImagePlaceholder(), local: local}
	a.imagePastes = append(a.imagePastes, p)
	a.imageBusy++
	go func() {
		imageWorkers <- struct{}{}
		defer func() { <-imageWorkers }()
		var link, dir string
		var err error
		if local {
			link, dir, err = saveImage(store, docPath, data, ext)
		} else {
			link, err = uploadImage(token, album, compress, name, data)
		}
		a.imageResults <- imageResult{paste: p, link: link, dir: dir, err: err}
		a.update()
	}()
	return true
}

// hintImagePaste says once a run that a pasted picture was left alone
// because the feature is off.
func (a *App) hintImagePaste() {
	if a.imageHintShown {
		return
	}
	a.imageHintShown = true
	a.SetToast(locales.ImageDisabledHint())
}

// imageSavedNotice names the folder a local picture went to, once ever: the
// dialog's link preview says the rest.
func (a *App) imageSavedNotice(dir string) {
	if a.Settings.ImageNoticeShown || dir == "" {
		return
	}
	a.Settings.ImageNoticeShown = true
	a.saveSettings()
	a.SetToast(locales.ImageSavedNotice(dir))
}

// imageLink is the Markdown a pasted picture becomes: an image with no alt
// text, which the author writes after the fact if they want one.
func imageLink(dest string) string {
	return "![](" + dest + ")"
}

func newImagePlaceholder() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf(imagePlaceholder, hex.EncodeToString(b[:]))
}

// replaceEditorText replaces the first occurrence of token with text and
// gives the selections back, moved by what the replacement changed, so that
// a user typing elsewhere does not see the caret jump.
func replaceEditorText(st *editor.State, token, text string) bool {
	if st == nil || st.Buffer == nil {
		return false
	}
	content := st.Buffer.String()
	start := strings.Index(content, token)
	if start < 0 {
		return false
	}
	end := start + len(token)
	sels := st.Selections()
	st.Select(start, end)
	if text == "" {
		st.Run(editor.Backspace)
	} else {
		st.Insert(text)
	}
	delta := len(text) - len(token)
	for i := range sels {
		sels[i].Anchor = shiftPasteOffset(sels[i].Anchor, start, end, delta)
		sels[i].Head = shiftPasteOffset(sels[i].Head, start, end, delta)
	}
	st.SetSelections(sels...)
	return true
}

// shiftPasteOffset moves an offset for text replaced in [start, end) with
// text delta bytes longer.
func shiftPasteOffset(off, start, end, delta int) int {
	switch {
	case off <= start:
		return off
	case off >= end:
		return off + delta
	default:
		return end + delta
	}
}

// imageErrorText says why an upload failed: the API's known reasons in the
// app's language, and the others as the API gave them.
func imageErrorText(err error) string {
	var api *imgurl.Error
	if errors.As(err, &api) {
		switch api.Msg {
		case "invalid.token":
			return locales.ImageTokenInvalid()
		case "no.sub":
			return locales.ImageNoPlan()
		case "storage.quota.limit", "daily.limit.exceeded", "monthly.limit.exceeded":
			return locales.ImageQuota()
		case "upload.too.frequent":
			return locales.ImageRate()
		case "unsupported.image.format":
			return locales.ImageUnsupported()
		case "invalid.image", "image.too.small":
			return locales.ImageInvalidImage()
		case "image.too.large":
			return locales.ImageOverLimit()
		}
		if strings.HasPrefix(api.Msg, "Exceeds the maximum size limit") {
			return locales.ImageOverLimit()
		}
		if api.Status == 429 {
			return locales.ImageRate()
		}
		if api.Msg != "" {
			return api.Msg
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return locales.ImageTimeout()
	}
	return err.Error()
}

// imageSaveErrorText says why a local picture could not be written.
func imageSaveErrorText(err error) string {
	if errors.Is(err, os.ErrPermission) {
		return locales.ImagePermission()
	}
	return err.Error()
}
