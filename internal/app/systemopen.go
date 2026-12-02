package app

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/helloxz/zpad/locales"
)

// openWithSystem opens a path with the default application the system has
// for it. It is a variable so tests can record the path without launching a
// viewer.
var openWithSystem = mygo.Shell.OpenPath

// imageExtensions are the pictures the workspace tree hands to the system
// viewer. SVG is left out on purpose: it is text, and the editor can change
// it, so a double click keeps opening it as a document.
var imageExtensions = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".gif":  true,
	".webp": true,
	".bmp":  true,
	".tif":  true,
	".tiff": true,
	".ico":  true,
	".avif": true,
	".heic": true,
	".heif": true,
}

// isImagePath reports whether path names a picture, by its extension alone:
// the file itself is never read, so no bytes are decoded for it.
func isImagePath(path string) bool {
	return imageExtensions[strings.ToLower(filepath.Ext(path))]
}

// openWithSystemApp opens path in the system's default viewer, telling in a
// toast when the system has no application for it.
func (a *App) openWithSystemApp(path string) {
	if err := openWithSystem(path); err != nil {
		a.SetErrorToast(locales.OpenWithSystemFailed(), err.Error())
	}
}
