// Package images stores the pictures pasted into Markdown documents and
// gives the Markdown destination that points at them.
package images

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/helloxz/zpad/internal/atomicfile"
)

// MaxBytes is the largest picture a paste takes, in bytes. The preview caps
// what it decodes at the same size, so a bigger picture would only weigh on
// it.
const MaxBytes = 10 << 20

// The folders local pictures go to.
const (
	// DirApp is ZPad's own images folder, in the user data directory.
	DirApp = "app"
	// DirDocument is the document's folder, in an images subfolder.
	DirDocument = "document"
	// DirCustom is the folder the user chose.
	DirCustom = "custom"
)

// documentDir is the subfolder pictures take beside a document.
const documentDir = "images"

// accepted reports the picture extensions a paste takes. SVG is left out:
// the preview can show one, but a pasted picture is stored as the file a
// Markdown reader expects, and SVG is not what a screenshot or a photo is.
var accepted = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".gif":  true,
	".webp": true,
	".bmp":  true,
}

// pictures are the extensions a paste recognises as a picture, accepted or
// not, so that an unsupported one is reported rather than ignored.
var pictures = map[string]bool{
	".svg":  true,
	".heic": true,
	".heif": true,
	".avif": true,
	".tif":  true,
	".tiff": true,
	".ico":  true,
}

// Ext returns the accepted extension of a picture file's name, lowercased
// with its dot, or "" when a paste does not take that kind.
func Ext(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if accepted[ext] {
		return ext
	}
	return ""
}

// Picture reports whether name looks like a picture, accepted or not.
func Picture(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return accepted[ext] || pictures[ext]
}

// Store is where local pictures go and what link points at them.
type Store struct {
	// AppDir is ZPad's user data directory, the parent of its images
	// folder.
	AppDir string
	// Mode is one of DirApp, DirDocument and DirCustom.
	Mode string
	// Custom is the folder DirCustom saves in.
	Custom string
}

// Target returns the folder a picture for the document at docPath goes to,
// and whether the link to it is relative to the document.
func (s Store) Target(docPath string) (dir string, relative bool) {
	switch s.Mode {
	case DirDocument:
		if docPath != "" {
			return filepath.Join(filepath.Dir(docPath), documentDir), true
		}
	case DirCustom:
		if s.Custom != "" {
			return s.Custom, false
		}
	}
	return filepath.Join(s.AppDir, documentDir), false
}

// Save writes data as a new picture for the document at docPath and returns
// the Markdown destination that points at it and its path on disk.
func (s Store) Save(docPath string, data []byte, ext string) (dest, path string, err error) {
	dir, relative := s.Target(docPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	name, err := uniqueName(dir, ext)
	if err != nil {
		return "", "", err
	}
	if err := atomicfile.WriteMode(dir, name, data, 0o644); err != nil {
		return "", "", err
	}
	path = filepath.Join(dir, name)
	linkDir := ""
	if docPath != "" {
		linkDir = filepath.Dir(docPath)
	}
	return Destination(path, linkDir, relative), path, nil
}

// uniqueName returns a name for a new picture of ext that no file in dir
// takes yet: the time and a little randomness keep a burst of pastes apart.
func uniqueName(dir, ext string) (string, error) {
	if ext == "" {
		ext = ".png"
	}
	for range 8 {
		var b [2]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		name := time.Now().Format("20060102-150405") + "-" +
			hex.EncodeToString(b[:]) + ext
		if _, err := os.Stat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
			return name, nil
		}
	}
	return "", fmt.Errorf("images: no free name in %q", dir)
}

// Destination returns the Markdown destination for a picture at abs, seen
// from linkDir and written as a relative path when relative says so: a
// folder beside the document stays portable, while ZPad's own folder or a
// custom one is named in full.
func Destination(abs, linkDir string, relative bool) string {
	p := abs
	if relative && linkDir != "" {
		if rel, err := filepath.Rel(linkDir, abs); err == nil {
			p = rel
		}
	}
	return Escape(filepath.ToSlash(p))
}

// Escape percent-encodes the characters that would end or steer a Markdown
// link destination: spaces, parentheses, angle brackets, a fragment or a
// query, and the percent sign itself, which the preview decodes again.
func Escape(path string) string {
	var b strings.Builder
	b.Grow(len(path))
	for i := 0; i < len(path); i++ {
		switch c := path[i]; c {
		case ' ', '(', ')', '<', '>', '#', '?', '%', '\\':
			fmt.Fprintf(&b, "%%%02X", c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// SampleDestination is what Destination returns for a sample picture, as
// the settings dialog shows it before a picture is pasted.
func (s Store) SampleDestination(docPath string) string {
	dir, relative := s.Target(docPath)
	linkDir := ""
	if docPath != "" {
		linkDir = filepath.Dir(docPath)
	}
	return Destination(filepath.Join(dir, "20260101-120000-abcd.png"), linkDir, relative)
}

// Folder returns the folder local pictures go to for the document at
// docPath, for the settings dialog to name and open.
func (s Store) Folder(docPath string) string {
	dir, _ := s.Target(docPath)
	return dir
}
