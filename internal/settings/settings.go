// Package settings stores ZPad's preferences in the user data directory.
package settings

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/helloxz/zpad/internal/atomicfile"
)

const fileName = "settings.json"

// The sidebar's width at first launch and the range its divider may be
// dragged to, in DIPs. The maximum leaves the editor 440 DIPs in an 800 DIP
// window.
const (
	DefaultSidebarWidth float32 = 240
	MinSidebarWidth     float32 = 180
	MaxSidebarWidth     float32 = 360
)

// ClampSidebarWidth keeps w within the sidebar's range. A missing or
// nonsensical width takes the default.
func ClampSidebarWidth(w float32) float32 {
	if w <= 0 {
		return DefaultSidebarWidth
	}
	if w < MinSidebarWidth {
		return MinSidebarWidth
	}
	if w > MaxSidebarWidth {
		return MaxSidebarWidth
	}
	return w
}

// Settings is everything ZPad remembers between launches.
//
// Fields are exported so the view can read them directly and tests can
// build values without a constructor. Missing fields in an older file keep
// the defaults of Default.
type Settings struct {
	Theme    string `json:"theme"`    // system | light | dark | a named theme id
	Language string `json:"language"` // "" follows the system, else zh-Hans | en

	FontFamily string  `json:"fontFamily"` // "" is the system's monospaced font
	FontSize   float32 `json:"fontSize"`
	LineHeight float32 `json:"lineHeight"`

	SoftWrap    bool   `json:"softWrap"`
	LineNumbers string `json:"lineNumbers"` // absolute | relative | off
	TabSize     int    `json:"tabSize"`
	UseTabs     bool   `json:"useTabs"`
	ShowGuides  bool   `json:"showGuides"`
	// Whitespace says where spaces show as dots and tabs as arrows:
	// selection | none | all | trailing.
	Whitespace string `json:"whitespace"`
	AutoClose  bool   `json:"autoClose"`
	// VimMode makes every editor modal: normal, insert and visual modes,
	// with Vim's motions and operators. It is off by default.
	VimMode bool `json:"vimMode"`

	// LSP enables language servers, and LSPServers maps a language id (as
	// the editor uses it, e.g. "go") to the command that starts its
	// server. Both are manual: LSP is off until the user enables it and
	// supplies a command for a language.
	LSPEnabled bool              `json:"lspEnabled"`
	LSPServers map[string]string `json:"lspServers,omitempty"`

	DefaultEncoding string `json:"defaultEncoding"`   // utf-8 | utf-8-bom | utf-16le | utf-16be | gb18030
	DefaultEOL      string `json:"defaultLineEnding"` // "\n" | "\r\n" | "\r"
	LargeFileMB     int    `json:"largeFileMB"`

	SidebarOpen    bool    `json:"sidebarOpen"`
	SidebarWidth   float32 `json:"sidebarWidth"`
	ShowHidden     bool    `json:"showHidden"`
	RestoreSession bool    `json:"restoreSession"`
	ConfirmClose   bool    `json:"confirmClose"`
	// PreviewTabs opens a file clicked in the workspace tree as a preview
	// tab: the next click replaces it, and a double click, an edit or a
	// save keeps it. Turning it off opens every click for good.
	PreviewTabs bool `json:"previewTabs"`
	// KeepUnsaved keeps unsaved content, including untitled documents, in
	// the user data directory and restores it on the next launch, instead
	// of asking to save it when the window closes or the app quits.
	KeepUnsaved bool `json:"keepUnsaved"`

	// UsageStats sends anonymous installation and platform statistics:
	// version, OS, architecture and a random install id. It never sends a
	// file name, path or content. Turning it off stops all uploads.
	UsageStats bool `json:"usageStats"`

	// ImagePaste turns a paste of a screenshot or a picture file in a
	// Markdown document into a picture link, instead of leaving the paste
	// to do nothing. It is on by default, and local: nothing leaves the
	// machine until ImageStore says ImgURL.
	ImagePaste bool `json:"imagePaste"`
	// ImageStore is where a pasted picture goes: "local" for a folder of
	// this machine, "imgurl" for the ImgURL image host.
	ImageStore string `json:"imageStore"`
	// ImageDirMode is the local folder: "app" for ZPad's images folder,
	// "document" for an images folder beside the document, "custom" for
	// ImageDir.
	ImageDirMode string `json:"imageDirMode"`
	// ImageDir is the folder ImageDirMode "custom" saves in.
	ImageDir string `json:"imageDir"`
	// ImageToken is the ImgURL open API token, starting with sk-. It is
	// kept in this file as it is typed: the file is readable by the user
	// alone, and the dialog shows it masked.
	ImageToken string `json:"imageToken"`
	// ImageAlbumID is the ImgURL album uploads go to, 0 for the default
	// one.
	ImageAlbumID int `json:"imageAlbumID"`
	// ImageCompress asks ImgURL to compress a picture before storing it:
	// less space on the host, and some loss of quality.
	ImageCompress bool `json:"imageCompress"`
	// ImageNoticeShown says the dialog has told the user once where local
	// pictures go, so the note is not repeated on every paste.
	ImageNoticeShown bool `json:"imageNoticeShown"`

	// Shortcuts overrides the keys of the app's common actions, keyed by
	// action id: "markdownPreview" and the like. A missing action keeps its
	// default; an empty string gives it no key.
	Shortcuts map[string]string `json:"shortcuts,omitempty"`
}

// Default returns the settings of a first launch.
func Default() Settings {
	return Settings{
		Theme:    "system",
		Language: "",

		FontFamily: "",
		FontSize:   13,
		LineHeight: 1.5,

		SoftWrap:    false,
		LineNumbers: "absolute",
		TabSize:     4,
		UseTabs:     false,
		ShowGuides:  true,
		Whitespace:  "selection",
		AutoClose:   true,
		VimMode:     false,
		LSPEnabled:  false,

		DefaultEncoding: "utf-8",
		DefaultEOL:      "\n",
		LargeFileMB:     20,

		SidebarOpen:    false,
		SidebarWidth:   DefaultSidebarWidth,
		ShowHidden:     false,
		RestoreSession: true,
		ConfirmClose:   true,
		PreviewTabs:    true,
		KeepUnsaved:    true,
		UsageStats:     true,

		ImagePaste:   true,
		ImageStore:   "local",
		ImageDirMode: "app",
	}
}

// Load reads dir/settings.json. A missing file returns the defaults. A
// corrupt file is copied to settings.json.bak and the defaults are used.
func Load(dir string) (Settings, error) {
	s := Default()
	path := filepath.Join(dir, fileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		_ = os.WriteFile(path+".bak", data, 0o600)
		return Default(), nil
	}
	s.normalize()
	return s, nil
}

// Save writes s atomically to dir/settings.json.
func Save(dir string, s Settings) error {
	s.normalize()
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicfile.Write(dir, fileName, data)
}

// Ensure writes s when dir has no settings file yet, so a first launch
// leaves the defaults on disk for the user to inspect and edit.
func Ensure(dir string, s Settings) error {
	path := filepath.Join(dir, fileName)
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return Save(dir, s)
}

func (s *Settings) normalize() {
	// Theme ids are checked against the theme registry by the app, which
	// knows every built-in palette; an empty value only means the user
	// has not chosen one yet.
	if s.Theme == "" {
		s.Theme = "system"
	}
	switch s.Language {
	case "", "zh-Hans", "en":
	default:
		s.Language = ""
	}
	if s.LSPServers != nil {
		for lang, command := range s.LSPServers {
			if strings.TrimSpace(command) == "" {
				delete(s.LSPServers, lang)
			}
		}
	}
	if s.FontSize < 10 || s.FontSize > 28 {
		s.FontSize = 13
	}
	if s.LineHeight < 1.2 || s.LineHeight > 2.0 {
		s.LineHeight = 1.5
	}
	switch s.LineNumbers {
	case "absolute", "relative", "off":
	default:
		s.LineNumbers = "absolute"
	}
	switch s.TabSize {
	case 2, 4, 8:
	default:
		s.TabSize = 4
	}
	switch s.Whitespace {
	case "selection", "none", "all", "trailing":
	default:
		s.Whitespace = "selection"
	}
	switch s.DefaultEncoding {
	case "utf-8", "utf-8-bom", "utf-16le", "utf-16be", "gb18030":
	default:
		s.DefaultEncoding = "utf-8"
	}
	switch s.DefaultEOL {
	case "\n", "\r\n", "\r":
	default:
		s.DefaultEOL = "\n"
	}
	switch s.LargeFileMB {
	case 10, 20, 50:
	default:
		s.LargeFileMB = 20
	}
	switch s.ImageStore {
	case "local", "imgurl":
	default:
		s.ImageStore = "local"
	}
	switch s.ImageDirMode {
	case "app", "document", "custom":
	default:
		s.ImageDirMode = "app"
	}
	s.ImageDir = strings.TrimSpace(s.ImageDir)
	if s.ImageDirMode == "custom" && s.ImageDir == "" {
		s.ImageDirMode = "app"
	}
	s.ImageToken = strings.TrimSpace(s.ImageToken)
	if s.ImageAlbumID < 0 {
		s.ImageAlbumID = 0
	}
	s.SidebarWidth = ClampSidebarWidth(s.SidebarWidth)
}
