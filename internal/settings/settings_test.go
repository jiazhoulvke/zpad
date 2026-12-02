package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadMissingUsesDefaults(t *testing.T) {
	got, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if want := Default(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestRestoreSessionDefaultsOn(t *testing.T) {
	if !Default().RestoreSession {
		t.Fatal("restore session is off by default")
	}
}

func TestKeepUnsavedDefaultsOn(t *testing.T) {
	if !Default().KeepUnsaved {
		t.Fatal("keeping unsaved content is off by default")
	}
}

// Anonymous usage statistics are on by default; a settings file written
// before the field existed must keep that value instead of reading the
// bool's zero value.
func TestUsageStatsDefaultsOn(t *testing.T) {
	if !Default().UsageStats {
		t.Fatal("usage statistics are off by default")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !got.UsageStats {
		t.Fatal("an older settings file turned usage statistics off")
	}
}

// Vim mode is experimental: a first launch and an upgrade leave it off.
func TestVimModeDefaultsOff(t *testing.T) {
	if Default().VimMode {
		t.Fatal("Vim mode is on by default")
	}
}

// Whitespace shows within selections by default, as VS Code and Sublime do.
func TestWhitespaceDefaultsToSelection(t *testing.T) {
	if got := Default().Whitespace; got != "selection" {
		t.Fatalf("whitespace %q by default, want selection", got)
	}
}

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := Default()
	want.Theme = "dark"
	want.Language = "zh-Hans"
	want.FontSize = 16
	want.LineHeight = 1.7
	want.SoftWrap = true
	want.LineNumbers = "relative"
	want.TabSize = 2
	want.UseTabs = true
	want.ShowGuides = true
	want.Whitespace = "all"
	want.AutoClose = false
	want.DefaultEncoding = "gb18030"
	want.DefaultEOL = "\r\n"
	want.LargeFileMB = 50
	want.SidebarOpen = true
	want.SidebarWidth = 300
	want.ShowHidden = true
	want.RestoreSession = false
	want.ConfirmClose = false
	want.KeepUnsaved = true
	want.UsageStats = false

	if err := Save(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestEnsureWritesOnlyWhenMissing(t *testing.T) {
	dir := t.TempDir()
	s := Default()
	s.Theme = "light"
	if err := Ensure(dir, s); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Theme != "light" {
		t.Fatalf("theme %q, want light", got.Theme)
	}

	// A second call must not overwrite the file.
	if err := Ensure(dir, Default()); err != nil {
		t.Fatal(err)
	}
	got, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Theme != "light" {
		t.Fatalf("theme %q after second Ensure, want light", got.Theme)
	}
}

func TestCorruptFileIsBackedUp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, fileName)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := Default(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want defaults %+v", got, want)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf("backup not written: %v", err)
	}
}

func TestNormalizeClampsOutOfRangeValues(t *testing.T) {
	dir := t.TempDir()
	bad := Default()
	bad.FontSize = 99
	bad.LineHeight = -1
	bad.TabSize = 3
	bad.Whitespace = "everything"
	bad.DefaultEncoding = "latin-1"
	bad.DefaultEOL = "\r\r"
	bad.LargeFileMB = 999
	bad.SidebarWidth = 0

	if err := Save(dir, bad); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := Default()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestSidebarWidthClampsToItsRange(t *testing.T) {
	for _, tc := range []struct{ in, want float32 }{
		{0, DefaultSidebarWidth},
		{-10, DefaultSidebarWidth},
		{100, MinSidebarWidth},
		{MinSidebarWidth, MinSidebarWidth},
		{300, 300},
		{MaxSidebarWidth, MaxSidebarWidth},
		{500, MaxSidebarWidth},
	} {
		if got := ClampSidebarWidth(tc.in); got != tc.want {
			t.Errorf("ClampSidebarWidth(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// Theme ids are checked by the app against the theme registry, so the
// settings file must keep them as written.
func TestThemeIDSurvivesLoad(t *testing.T) {
	dir := t.TempDir()
	s := Default()
	s.Theme = "dracula"
	if err := Save(dir, s); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Theme != "dracula" {
		t.Fatalf("theme %q, want dracula", got.Theme)
	}
}

func TestSavePermissions(t *testing.T) {
	dir := t.TempDir()
	if err := Save(dir, Default()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, fileName))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("permissions %o, want 0600", perm)
	}
}

// Pasting pictures is what a Markdown editor is expected to do, and it
// keeps them on the machine: it is on by default, local, and in ZPad's own
// folder.
func TestImagePasteDefaults(t *testing.T) {
	s := Default()
	if !s.ImagePaste {
		t.Fatal("pasting pictures is off by default")
	}
	if s.ImageStore != "local" {
		t.Fatalf("store %q, want local", s.ImageStore)
	}
	if s.ImageDirMode != "app" {
		t.Fatalf("folder mode %q, want app", s.ImageDirMode)
	}
	if s.ImageToken != "" || s.ImageAlbumID != 0 {
		t.Fatalf("a first launch has image token %q and album %d", s.ImageToken, s.ImageAlbumID)
	}
	if s.ImageCompress {
		t.Fatal("compression is on by default")
	}
}

// An upgrade keeps pasting pictures on: a settings file written before the
// field existed reads as the default, not as the bool's zero value.
func TestOlderSettingsKeepImagePasteOn(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !got.ImagePaste {
		t.Fatal("an older settings file turned pasting pictures off")
	}
}

func TestImageSettingsNormalize(t *testing.T) {
	s := Default()
	s.ImageStore = "ftp"
	s.ImageDirMode = "custom"
	s.ImageDir = "   "
	s.ImageToken = "  sk-test  "
	s.ImageAlbumID = -3
	s.normalize()
	if s.ImageStore != "local" {
		t.Fatalf("store %q, want local", s.ImageStore)
	}
	if s.ImageDirMode != "app" {
		t.Fatalf("folder mode %q, want app without a custom folder", s.ImageDirMode)
	}
	if s.ImageToken != "sk-test" {
		t.Fatalf("token %q, want the spaces trimmed", s.ImageToken)
	}
	if s.ImageAlbumID != 0 {
		t.Fatalf("album %d, want the default", s.ImageAlbumID)
	}

	s = Default()
	s.ImageDirMode = "custom"
	s.ImageDir = "/tmp/pics"
	s.normalize()
	if s.ImageDirMode != "custom" {
		t.Fatalf("folder mode %q, want custom kept with its folder", s.ImageDirMode)
	}
}
