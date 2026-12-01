package app

import (
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/helloxz/zpad/internal/settings"
	"github.com/helloxz/zpad/locales"
)

func newShortcutApp(t *testing.T, text string) (*App, *ui.Tester, *Tab) {
	t.Helper()
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.txt", text))
	tt := ui.NewTester(a.View, 900, 700)
	tt.Frame()
	tab := a.activeTab()
	if tab == nil {
		t.Fatal("no active tab")
	}
	return a, tt, tab
}

func TestPreviewShortcutFollowsTheSetting(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/README.md", "# Hi"))
	tt := ui.NewTester(a.View, 900, 700)
	tt.Frame()
	tab := a.activeTab()

	a.Settings.Shortcuts = map[string]string{"markdownPreview": "CmdOrCtrl+Alt+P"}
	a.applyShortcuts()
	tt.Frame()

	tt.Key(ui.Cmd|ui.Alt, ui.KeyP)
	tt.Frame()
	if !tab.preview {
		t.Fatal("the custom key did not start the preview")
	}
	tt.Key(ui.Cmd|ui.Alt, ui.KeyP)
	tt.Frame()
	if tab.preview {
		t.Fatal("the custom key did not return to the source")
	}

	tt.Key(ui.Cmd|ui.Shift, ui.KeyV)
	tt.Frame()
	if tab.preview {
		t.Fatal("the old default still toggles the preview")
	}
	if got, want := a.markdownPreviewShortcut(), shortcutText("CmdOrCtrl+Alt+P"); got != want {
		t.Fatalf("tooltip shortcut = %q, want %q", got, want)
	}
}

func TestDeleteLineShortcutFollowsTheSetting(t *testing.T) {
	a, tt, tab := newShortcutApp(t, "one\ntwo\nthree")

	tt.Key(ui.Cmd|ui.Shift, ui.KeyK)
	tt.Frame()
	if got := tab.doc.Buffer.String(); got != "two\nthree" {
		t.Fatalf("default delete line left %q", got)
	}

	a.Settings.Shortcuts = map[string]string{"deleteLine": "CmdOrCtrl+Shift+9"}
	a.applyShortcuts()
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.Key9)
	tt.Frame()
	if got := tab.doc.Buffer.String(); got != "three" {
		t.Fatalf("custom delete line left %q", got)
	}

	tt.Key(ui.Cmd|ui.Shift, ui.KeyK)
	tt.Frame()
	if got := tab.doc.Buffer.String(); got != "three" {
		t.Fatalf("the old delete line key still works: %q", got)
	}
}

func TestFormatJSONShortcutRunsOnAJSONDocument(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.json", `{"a":1}`))
	tt := ui.NewTester(a.View, 900, 700)
	tt.Frame()
	tab := a.activeTab()

	// No key by default.
	if a.shortcutDisplay(shortcutFormatJSON) != "" {
		t.Fatal("format JSON has a key by default")
	}

	a.Settings.Shortcuts = map[string]string{"formatJSON": "CmdOrCtrl+Alt+J"}
	a.applyShortcuts()
	tt.Frame()
	tt.Key(ui.Cmd|ui.Alt, ui.KeyJ)
	tt.Frame()

	got := tab.doc.Buffer.String()
	if got == `{"a":1}` {
		t.Fatal("the format JSON key did nothing")
	}
	if !strings.Contains(got, "\n") {
		t.Fatalf("formatted JSON = %q, want indented lines", got)
	}
}

func TestShortcutRowStartsRecording(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.txt", "x"))
	a.showSettings = true
	defer a.endShortcutCapture()
	tt := ui.NewTester(a.View, 900, 760)
	tt.Frame()

	tt.Scroll(450, 400, 0, 2000)
	tt.Frame()
	label := a.shortcutDisplay(shortcutMarkdownPreview)
	if label == "" {
		t.Fatal("the preview row shows no key")
	}
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v", label, err)
	}
	tt.Frame()
	if a.shortcutCapture != shortcutMarkdownPreview {
		t.Fatalf("clicking the row started %q, want the preview", a.shortcutCapture)
	}
}

func TestShortcutRecording(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.txt", "x"))
	a.showSettings = true
	tt := ui.NewTester(a.View, 900, 760)
	tt.Frame()

	a.startShortcutCapture(shortcutMarkdownPreview)
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.Key9)
	tt.Frame()

	if a.shortcutCapture != "" {
		t.Fatal("the recorder is still waiting after a valid key")
	}
	if got := a.Settings.Shortcuts["markdownPreview"]; got != "CmdOrCtrl+Shift+9" {
		t.Fatalf("stored shortcut %q", got)
	}
	if !a.showSettings {
		t.Fatal("recording closed the settings")
	}
}

func TestShortcutRecordingCancelAndClear(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.txt", "x"))
	a.showSettings = true
	tt := ui.NewTester(a.View, 900, 760)
	tt.Frame()

	a.startShortcutCapture(shortcutMarkdownPreview)
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.Key9)
	tt.Frame()
	if got := a.Settings.Shortcuts["markdownPreview"]; got != "CmdOrCtrl+Shift+9" {
		t.Fatalf("stored shortcut %q", got)
	}

	a.startShortcutCapture(shortcutMarkdownPreview)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.shortcutCapture != "" {
		t.Fatal("Escape did not cancel the recording")
	}
	if !a.showSettings {
		t.Fatal("Escape closed the settings instead of cancelling")
	}
	if got := a.Settings.Shortcuts["markdownPreview"]; got != "CmdOrCtrl+Shift+9" {
		t.Fatalf("cancelling changed the shortcut to %q", got)
	}

	a.startShortcutCapture(shortcutMarkdownPreview)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if got, ok := a.Settings.Shortcuts["markdownPreview"]; !ok || got != "" {
		t.Fatalf("Backspace did not clear the shortcut: %q, %v", got, ok)
	}
	if a.shortcutDisplay(shortcutMarkdownPreview) != "" {
		t.Fatal("the cleared action still shows a key")
	}
}

func TestShortcutRecordingRejectsConflictsAndBareKeys(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.txt", "x"))
	a.showSettings = true
	defer a.endShortcutCapture()
	tt := ui.NewTester(a.View, 900, 760)
	tt.Frame()

	a.startShortcutCapture(shortcutMarkdownPreview)
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyJ)
	tt.Frame()
	if a.shortcutErr == "" {
		t.Fatal("a key another action uses was accepted")
	}
	if a.shortcutCapture == "" {
		t.Fatal("the recorder stopped on a conflict")
	}
	if !tt.HasText(a.shortcutErr) {
		t.Fatalf("the conflict message is not shown: %q", a.shortcutErr)
	}

	tt.Key(0, ui.KeyV)
	tt.Frame()
	if !strings.Contains(a.shortcutErr, locales.ShortcutNeedsModifier()) {
		t.Fatalf("a bare key error = %q, want %q", a.shortcutErr, locales.ShortcutNeedsModifier())
	}
	if a.shortcutCapture == "" {
		t.Fatal("the recorder stopped on a bare key")
	}
}

func TestShortcutEditorConflictIsAllowedWithAWarning(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.txt", "x"))
	a.showSettings = true
	defer a.endShortcutCapture()
	tt := ui.NewTester(a.View, 900, 760)
	tt.Frame()

	a.startShortcutCapture(shortcutMarkdownPreview)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyD)
	tt.Frame()
	if got := a.Settings.Shortcuts["markdownPreview"]; got != "CmdOrCtrl+D" {
		t.Fatalf("editor default key was not assigned: %q", got)
	}
	if a.shortcutWarn == "" || a.shortcutWarnID != shortcutMarkdownPreview {
		t.Fatal("the editor conflict warning is missing")
	}
	if !tt.HasText(a.shortcutWarn) {
		t.Fatalf("the editor conflict warning is not shown: %q", a.shortcutWarn)
	}
}

func TestShortcutOptionLetterWarnsOnMac(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the Option key is macOS's")
	}
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.txt", "x"))
	a.showSettings = true
	defer a.endShortcutCapture()
	tt := ui.NewTester(a.View, 900, 760)
	tt.Frame()

	a.startShortcutCapture(shortcutMarkdownPreview)
	tt.Frame()
	tt.Key(ui.Alt, ui.KeyX)
	tt.Frame()
	if got := a.Settings.Shortcuts["markdownPreview"]; got != "Alt+X" {
		t.Fatalf("Option+X stored %q", got)
	}
	if !strings.Contains(a.shortcutWarn, locales.ShortcutMacOption()) {
		t.Fatalf("Option+X warning = %q", a.shortcutWarn)
	}
}

func TestShortcutReservedKeyIsRejected(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.txt", "x"))
	a.showSettings = true
	defer a.endShortcutCapture()
	tt := ui.NewTester(a.View, 900, 760)
	tt.Frame()

	a.startShortcutCapture(shortcutMarkdownPreview)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyS)
	tt.Frame()
	if !strings.Contains(a.shortcutErr, locales.ShortcutReserved()) {
		t.Fatalf("saving was accepted: %q", a.shortcutErr)
	}
}

func TestShortcutResetAndPersistence(t *testing.T) {
	dir := t.TempDir()
	a := New(settings.Default(), dir)
	a.addDocument(docAt("/tmp/a.txt", "x"))
	a.showSettings = true
	tt := ui.NewTester(a.View, 900, 760)
	tt.Frame()

	a.startShortcutCapture(shortcutMarkdownPreview)
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.Key9)
	tt.Frame()

	loaded, err := settings.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Shortcuts["markdownPreview"]; got != "CmdOrCtrl+Shift+9" {
		t.Fatalf("saved shortcut %q", got)
	}

	a.resetAllShortcuts()
	tt.Frame()
	if len(a.Settings.Shortcuts) != 0 {
		t.Fatalf("reset left %v", a.Settings.Shortcuts)
	}
	loaded, err = settings.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Shortcuts) != 0 {
		t.Fatalf("reset saved %v", loaded.Shortcuts)
	}
}

func TestShortcutMenuAcceleratorsFollowTheSetting(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.Settings.Shortcuts = map[string]string{
		"snippets":        "CmdOrCtrl+Alt+S",
		"softWrap":        "Alt+Shift+Z",
		"toggleSidebar":   "",
		"searchOpenFiles": "CmdOrCtrl+Alt+F",
	}
	a.applyShortcuts()
	items := a.menuItems()

	if got := findMenuItem(items, locales.InsertSnippetEllipsis()).Accelerator; got != "CmdOrCtrl+Alt+S" {
		t.Errorf("snippets accelerator = %q", got)
	}
	if got := findMenuItem(items, locales.SoftWrap()).Accelerator; got != "Alt+Shift+Z" {
		t.Errorf("word wrap accelerator = %q", got)
	}
	if got := findMenuItem(items, locales.ToggleSidebar()).Accelerator; got != "" {
		t.Errorf("cleared sidebar accelerator = %q", got)
	}
	if got := findMenuItem(items, locales.SearchInOpenFilesEllipsis()).Accelerator; got != "CmdOrCtrl+Alt+F" {
		t.Errorf("search accelerator = %q", got)
	}
}

func TestShortcutSectionShows(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.showSettings = true
	tt := ui.NewTester(a.View, 900, 760)
	tt.Frame()
	for _, want := range []string{
		locales.ShortcutsSection(),
		locales.ShortcutsDescription(),
		locales.PreviewMarkdown(),
		locales.DeleteLine(),
		locales.FormatJSON(),
		locales.Snippets(),
		locales.SoftWrap(),
		locales.ToggleSidebar(),
		locales.ToggleSplit(),
		locales.SearchInOpenFiles(),
		locales.ShortcutNotSet(),
		locales.ShortcutResetAll(),
	} {
		if !tt.HasText(want) {
			t.Errorf("settings do not show %q", want)
		}
	}
	if _, ok := tt.Access(locales.ShortcutHelp()); !ok {
		t.Error("the shortcut help button is missing")
	}
}

func TestShortcutSectionNarrow(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.showSettings = true
	tt := ui.NewTester(a.View, 520, 700)
	tt.Frame()
	if !tt.HasText(locales.ShortcutsSection()) {
		t.Fatalf("narrow settings do not show the shortcut section; texts %q", tt.Texts())
	}
	if !tt.HasText(locales.ShortcutNotSet()) {
		t.Fatal("narrow settings do not show the unset JSON shortcut")
	}
}

func TestVimCustomDeleteLineWorksInNormalMode(t *testing.T) {
	a, tt, tab := vimApp(t, "one\ntwo\nthree")
	a.Settings.Shortcuts = map[string]string{"deleteLine": "Ctrl+Shift+9"}
	a.applyShortcuts()
	tt.Frame()

	tt.Key(ui.Ctrl|ui.Shift, ui.Key9)
	tt.Frame()
	if got := tab.doc.Buffer.String(); got != "two\nthree" {
		t.Fatalf("custom delete line in Vim normal mode left %q", got)
	}

	// Vim's own bare-key command still works.
	tt.Type("dd")
	tt.Frame()
	if got := tab.doc.Buffer.String(); got != "three" {
		t.Fatalf("dd after the custom key left %q", got)
	}
}

func TestVimAppShortcutWorksInNormalMode(t *testing.T) {
	a, tt, _ := vimApp(t, "abc")
	tt.Key(ui.Cmd|ui.Shift, ui.KeyJ)
	tt.Frame()
	if !a.snippetsOpen {
		t.Fatal("the snippets shortcut did not open its panel in Vim normal mode")
	}
}

func TestShortcutSettingsDropAFixedKey(t *testing.T) {
	s := settings.Default()
	s.Shortcuts = map[string]string{
		"markdownPreview": "CmdOrCtrl+Shift+B",
		"deleteLine":      "",
	}
	a := New(s, t.TempDir())
	if got := a.shortcutSpec(shortcutMarkdownPreview); got != "CmdOrCtrl+Shift+V" {
		t.Fatalf("a fixed key was kept as preview: %q", got)
	}
	if got, ok := a.Settings.Shortcuts["deleteLine"]; !ok || got != "" {
		t.Fatalf("a disabled action was not kept: %q, %v", got, ok)
	}
}

func TestVimFixedBrowserShortcutWorks(t *testing.T) {
	a, tt, _ := vimApp(t, "abc")
	a.addDocument(docAt("/tmp/index.html", "<h1>x</h1>"))
	tt.Frame()

	var calls []string
	stubOpenInBrowser(t, &calls)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyB)
	tt.Frame()
	if len(calls) != 1 || calls[0] != "/tmp/index.html" {
		t.Fatalf("the fixed browser shortcut opened %q in Vim mode", calls)
	}
}

func TestShortcutIndexRebuilds(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	if got := len(a.activeShortcuts); got != 11 {
		t.Fatalf("default active shortcuts = %d, want 11", got)
	}
	if got := len(a.activeAppShortcuts); got != 10 {
		t.Fatalf("default app shortcuts = %d, want 10", got)
	}
	if _, ok := a.shortcutIndex[shortcutFormatJSON]; ok {
		t.Fatal("format JSON has a key by default")
	}

	a.Settings.Shortcuts = map[string]string{"formatJSON": "CmdOrCtrl+Alt+J"}
	a.applyShortcuts()
	if got := len(a.activeShortcuts); got != 12 {
		t.Fatalf("active shortcuts after setting JSON = %d, want 12", got)
	}
	entry, ok := a.shortcutIndex[shortcutFormatJSON]
	if !ok || entry.spec != "CmdOrCtrl+Alt+J" {
		t.Fatalf("JSON entry = %+v, %v", entry, ok)
	}
	if got, want := a.shortcutDisplay(shortcutFormatJSON), shortcutText("CmdOrCtrl+Alt+J"); got != want {
		t.Fatalf("JSON display = %q, want %q", got, want)
	}
}

func TestEditorShortcutNoAllocation(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.addDocument(docAt("/tmp/a.txt", "x"))
	tab := a.activeTab()
	ev := ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyV}
	if allocs := testing.AllocsPerRun(200, func() { a.handleEditorShortcut(tab, ev) }); allocs != 0 {
		t.Fatalf("a plain key allocated %v times per run", allocs)
	}
}
