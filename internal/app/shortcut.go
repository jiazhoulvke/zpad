package app

import (
	"log"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/helloxz/zpad/internal/shortcuts"
	"github.com/helloxz/zpad/locales"
)

// shortcutAction is one command the settings let a user remap.
type shortcutAction string

const (
	shortcutMarkdownPreview shortcutAction = "markdownPreview"
	shortcutDeleteLine      shortcutAction = "deleteLine"
	shortcutFormatJSON      shortcutAction = "formatJSON"
	shortcutSnippets        shortcutAction = "snippets"
	shortcutSoftWrap        shortcutAction = "softWrap"
	shortcutToggleSidebar   shortcutAction = "toggleSidebar"
	shortcutToggleSplit     shortcutAction = "toggleSplit"
	shortcutSearchOpenFiles shortcutAction = "searchOpenFiles"
	shortcutSearchOpenDocs  shortcutAction = "searchOpenDocs"
	shortcutNavigateBack    shortcutAction = "navigateBack"
	shortcutNavigateForward shortcutAction = "navigateForward"
	shortcutLSPReferences   shortcutAction = "lspReferences"
)

// shortcutScope says where an action runs: the window's shortcuts work
// wherever the focus is, while an editor action belongs to the focused
// editor's key map.
type shortcutScope uint8

const (
	shortcutApp shortcutScope = iota
	shortcutEditor
)

type shortcutDef struct {
	id    shortcutAction
	def   string // the shortcut before the user changes it; "" for none
	scope shortcutScope
	run   func(*App, *Tab)
}

// shortcutDefs are the actions the settings let a user remap, in the order
// they show there. Only common, safe actions are here: new, open, save,
// close, undo and the clipboard keep their fixed keys.
var shortcutDefs []shortcutDef

func init() {
	shortcutDefs = []shortcutDef{
		{
			id:    shortcutMarkdownPreview,
			def:   "CmdOrCtrl+Shift+V",
			scope: shortcutApp,
			run: func(a *App, _ *Tab) {
				a.ToggleMarkdownPreview()
			},
		},
		{
			id:    shortcutDeleteLine,
			def:   "CmdOrCtrl+Shift+K",
			scope: shortcutEditor,
			run: func(a *App, tab *Tab) {
				a.DeleteLine(tab)
			},
		},
		{
			id:    shortcutFormatJSON,
			def:   "",
			scope: shortcutApp,
			run: func(a *App, tab *Tab) {
				if tab != nil {
					a.runTextTool(tab, toolJSONFormat)
				}
			},
		},
		{
			id:    shortcutSnippets,
			def:   "CmdOrCtrl+Shift+J",
			scope: shortcutApp,
			run: func(a *App, _ *Tab) {
				a.openSnippets()
			},
		},
		{
			id:    shortcutSoftWrap,
			def:   "Alt+Z",
			scope: shortcutApp,
			run: func(a *App, _ *Tab) {
				a.setSoftWrap(!a.Settings.SoftWrap)
			},
		},
		{
			id:    shortcutToggleSidebar,
			def:   "CmdOrCtrl+B",
			scope: shortcutApp,
			run: func(a *App, _ *Tab) {
				a.toggleSidebar()
			},
		},
		{
			id:    shortcutToggleSplit,
			def:   "CmdOrCtrl+\\",
			scope: shortcutApp,
			run: func(a *App, _ *Tab) {
				a.toggleSplit()
			},
		},
		{
			id:    shortcutSearchOpenFiles,
			def:   "CmdOrCtrl+Shift+F",
			scope: shortcutApp,
			run: func(a *App, _ *Tab) {
				a.openSearchPanel()
			},
		},
		{
			id:    shortcutNavigateBack,
			def:   "Alt+Left",
			scope: shortcutApp,
			run: func(a *App, _ *Tab) {
				a.navigateBack()
			},
		},
		{
			id:    shortcutSearchOpenDocs,
			def:   "CmdOrCtrl+Alt+F",
			scope: shortcutApp,
			run: func(a *App, _ *Tab) {
				a.openSearchPanelOpenFiles()
			},
		},
		{
			id:    shortcutLSPReferences,
			def:   "Shift+F12",
			scope: shortcutApp,
			run: func(a *App, _ *Tab) {
				a.openReferences(refReferences)
			},
		},
		{
			id:    shortcutNavigateForward,
			def:   "Alt+Right",
			scope: shortcutApp,
			run: func(a *App, _ *Tab) {
				a.navigateForward()
			},
		},
	}
}

// shortcutDefFor finds an action by id.
func shortcutDefFor(id shortcutAction) (shortcutDef, bool) {
	for _, def := range shortcutDefs {
		if def.id == id {
			return def, true
		}
	}
	return shortcutDef{}, false
}

// activeShortcut is a shortcut resolved for this platform: its parsed key
// and the text menus and tooltips show. The index is built when the
// settings change, so no key or frame parses a shortcut string again.
type activeShortcut struct {
	def     shortcutDef
	spec    string
	display string
	combo   shortcuts.Combo
	mods    ui.Modifiers
	key     ui.Key
}

// rebuildShortcutIndex resolves the shortcuts the settings hold. Only
// actions with a usable key are in it; a disabled or invalid one is
// absent, so looking it up gives no key.
func (a *App) rebuildShortcutIndex() {
	a.shortcutIndex = make(map[shortcutAction]activeShortcut, len(shortcutDefs))
	a.activeShortcuts = a.activeShortcuts[:0]
	a.activeAppShortcuts = a.activeAppShortcuts[:0]
	for _, def := range shortcutDefs {
		spec := a.shortcutSpec(def.id)
		if spec == "" {
			continue
		}
		combo, err := shortcuts.Parse(spec)
		if err != nil {
			continue
		}
		if err := shortcuts.Validate(combo); err != nil {
			continue
		}
		mods, key, ok := combo.UI()
		if !ok {
			continue
		}
		entry := activeShortcut{
			def:     def,
			spec:    spec,
			display: shortcutText(spec),
			combo:   combo,
			mods:    mods,
			key:     key,
		}
		a.shortcutIndex[def.id] = entry
		a.activeShortcuts = append(a.activeShortcuts, entry)
		if def.scope == shortcutApp {
			a.activeAppShortcuts = append(a.activeAppShortcuts, entry)
		}
	}
}

// title is the action's name as the settings row and conflict messages
// show it, in the language of the moment.
func (d shortcutDef) title() string {
	switch d.id {
	case shortcutMarkdownPreview:
		return locales.PreviewMarkdown()
	case shortcutDeleteLine:
		return locales.DeleteLine()
	case shortcutFormatJSON:
		return locales.FormatJSON()
	case shortcutSnippets:
		return locales.Snippets()
	case shortcutSoftWrap:
		return locales.SoftWrap()
	case shortcutToggleSidebar:
		return locales.ToggleSidebar()
	case shortcutToggleSplit:
		return locales.ToggleSplit()
	case shortcutSearchOpenFiles:
		return locales.SearchInOpenFiles()
	case shortcutSearchOpenDocs:
		return locales.SearchInOpenFiles()
	case shortcutNavigateBack:
		return locales.NavigateBack()
	case shortcutNavigateForward:
		return locales.NavigateForward()
	case shortcutLSPReferences:
		return locales.LspReferences()
	}
	return string(d.id)
}

// shortcutText writes a shortcut as the platform's menus write it, as
// shortcut tooltips show it: "CmdOrCtrl+Shift+O" is "⌘⇧O" on macOS and
// "Ctrl+Shift+O" elsewhere.
func shortcutText(spec string) string {
	return shortcutTextFor(runtime.GOOS, spec)
}

// shortcutTextFor writes spec for goos. It is separate so a test on any
// platform can check every platform's text.
func shortcutTextFor(goos, spec string) string {
	return shortcuts.Display(spec, goos)
}

// normalizeShortcuts drops overrides this build cannot use, as one naming
// an action that is gone, or a spec whose key is unknown. The default
// stands in for a dropped one.
func (a *App) normalizeShortcuts() {
	reserved := reservedTargets()
	for raw, spec := range a.Settings.Shortcuts {
		id := shortcutAction(raw)
		if _, ok := shortcutDefFor(id); !ok {
			delete(a.Settings.Shortcuts, raw)
			log.Printf("shortcuts: unknown action %q in settings", raw)
			continue
		}
		spec = strings.TrimSpace(spec)
		if spec == "" {
			a.Settings.Shortcuts[raw] = ""
			continue
		}
		a.Settings.Shortcuts[raw] = spec
		combo, err := shortcuts.Parse(spec)
		if err != nil {
			delete(a.Settings.Shortcuts, raw)
			log.Printf("shortcuts: %q: %v", raw, err)
			continue
		}
		if err := shortcuts.Validate(combo); err != nil {
			delete(a.Settings.Shortcuts, raw)
			log.Printf("shortcuts: %q: %v", raw, err)
			continue
		}
		if target, ok := targetOf(combo); ok && reserved[target] {
			delete(a.Settings.Shortcuts, raw)
			log.Printf("shortcuts: %q uses a fixed key", raw)
		}
	}
	if len(a.Settings.Shortcuts) == 0 {
		a.Settings.Shortcuts = nil
	}
}

// shortcutSpec is the accelerator an action uses: the user's override, or
// its default. "" means the action has no key.
func (a *App) shortcutSpec(id shortcutAction) string {
	def, ok := shortcutDefFor(id)
	if !ok {
		return ""
	}
	if spec, ok := a.Settings.Shortcuts[string(id)]; ok {
		if spec == "" {
			return ""
		}
		if combo, err := shortcuts.Parse(spec); err == nil {
			if err := shortcuts.Validate(combo); err == nil {
				return spec
			}
		}
	}
	return def.def
}

// shortcutCombo is the action's key, if it has one this build can use.
func (a *App) shortcutCombo(id shortcutAction) (shortcuts.Combo, bool) {
	entry, ok := a.shortcutIndex[id]
	if !ok {
		return shortcuts.Combo{}, false
	}
	return entry.combo, true
}

// shortcutDisplay is the action's key as a tooltip or menu writes it.
func (a *App) shortcutDisplay(id shortcutAction) string {
	if entry, ok := a.shortcutIndex[id]; ok {
		return entry.display
	}
	return ""
}

// shortcutAccel is the action's key as a menu item's Accelerator takes it.
func (a *App) shortcutAccel(id shortcutAction) string {
	if entry, ok := a.shortcutIndex[id]; ok {
		return entry.spec
	}
	return ""
}

// shortcutTarget is a resolved key, for comparing two shortcuts on the
// platform in use: CmdOrCtrl and Ctrl are one key on Windows and Linux.
type shortcutTarget struct {
	mods ui.Modifiers
	key  ui.Key
}

func targetOf(combo shortcuts.Combo) (shortcutTarget, bool) {
	mods, key, ok := combo.UI()
	return shortcutTarget{mods: mods, key: key}, ok
}

// reservedTargets are the fixed keys, resolved on this platform, for
// dropping a settings override that would collide with one.
func reservedTargets() map[shortcutTarget]bool {
	out := map[shortcutTarget]bool{}
	for _, spec := range reservedShortcuts() {
		combo, err := shortcuts.Parse(spec)
		if err != nil {
			continue
		}
		if target, ok := targetOf(combo); ok {
			out[target] = true
		}
	}
	return out
}

func (a *App) shortcutTargetOf(id shortcutAction) (shortcutTarget, bool) {
	combo, ok := a.shortcutCombo(id)
	if !ok {
		return shortcutTarget{}, false
	}
	return targetOf(combo)
}

// ApplyKeyShortcut adds the action's key to an element's accessible
// shortcut hint, when it has one.
func (a *App) ApplyKeyShortcut(e ui.Element, id shortcutAction) ui.Element {
	entry, ok := a.shortcutIndex[id]
	if !ok {
		return e
	}
	return e.KeyShortcuts(entry.mods, entry.key)
}

// MenuShortcut adds the action's key to a menu item, when it has one.
func (a *App) MenuShortcut(it *ui.MenuItem, id shortcutAction) *ui.MenuItem {
	entry, ok := a.shortcutIndex[id]
	if !ok {
		return it
	}
	return it.Shortcut(entry.mods, entry.key)
}

// shortcutsAllowed reports whether the window's shortcuts may run: no
// dialog of the app's own is over the window, and no shortcut is being
// recorded.
func (a *App) shortcutsAllowed() bool {
	return a.shortcutCapture == "" &&
		!a.showSettings && !a.aboutOpen && !a.renameOpen && !a.createOpen && !a.diffOpen &&
		!a.imageOpen
}

// handleAppShortcuts runs the window's actions whose keys were pressed. A
// focused editor handles them first through its OnInput, so this is for
// the focus elsewhere; a native menu item's accelerator runs first of all.
func (a *App) handleAppShortcuts(c *ui.Context) {
	for i := range a.activeAppShortcuts {
		entry := &a.activeAppShortcuts[i]
		if c.Shortcut(entry.mods, entry.key) && !c.ShortcutRepeated() {
			entry.def.run(a, a.activeTab())
			return
		}
	}
}

// handleEditorShortcut runs a custom action pressed in an editor before the
// editor's own key map and before Vim, so a key the user chose works even
// where the editor or Vim already binds it. It reports whether the event
// was a custom action's. Vim's bare keys, as dd and ciw, have no modifier
// and so never match.
func (a *App) handleEditorShortcut(tab *Tab, ev ui.InputEvent) bool {
	if a.shortcutCapture != "" || tab.preview {
		return false
	}
	for i := range a.activeShortcuts {
		entry := &a.activeShortcuts[i]
		if ev.Mods == entry.mods && ev.Key == entry.key {
			entry.def.run(a, tab)
			return true
		}
	}
	return false
}

// editorInput is a tab editor's OnInput: the custom actions come first, so
// a key the user chose works even where the editor or Vim already binds
// it, then Cmd/Ctrl and the wheel or a pinch, and Vim's modal input when it
// is on.
func (a *App) editorInput(tab *Tab, ev ui.InputEvent) bool {
	if ev.Kind == ui.InputKeyDown && !ev.Repeat && !tab.preview && a.shortcutsAllowed() {
		if a.handleEditorShortcut(tab, ev) {
			return true
		}
	}
	if a.editorFontZoom(tab, ev) {
		return true
	}
	if a.imageInput(tab, ev) {
		return true
	}
	if a.Settings.VimMode && tab.vim != nil {
		return a.vimInput(tab, ev)
	}
	return false
}

// DeleteLine deletes the lines of tab's selections, as MyGo's editor does
// for its own key. A read-only or Markdown preview tab is left alone.
func (a *App) DeleteLine(tab *Tab) {
	if tab == nil {
		tab = a.activeTab()
	}
	if tab == nil || tab.doc.ReadOnly || tab.preview {
		return
	}
	tab.state.Run(editor.DeleteLine)
	a.update()
}

// newEditorState makes the editor state of a document, with the user's
// editor shortcuts in it.
func (a *App) newEditorState(doc *Document) *editor.State {
	st := &editor.State{Buffer: doc.Buffer, ReadOnly: doc.ReadOnly}
	a.applyEditorShortcuts(st)
	return st
}

// applyEditorShortcuts gives st the editor commands the settings remap:
// the user's Delete Line key, and no key for the defaults the app has taken
// away.
func (a *App) applyEditorShortcuts(st *editor.State) {
	if st == nil {
		return
	}
	var bindings []editor.Binding
	if combo, ok := a.shortcutCombo(shortcutDeleteLine); ok {
		if mods, key, ok := combo.UI(); ok {
			bindings = append(bindings, editor.Binding{Mods: mods, Key: key, Command: editor.DeleteLine})
		}
	}
	for _, b := range editor.DefaultBindings() {
		switch b.Command {
		case editor.DeleteLine:
			if !a.shortcutMatchesBinding(shortcutDeleteLine, b) {
				b.Command = editor.NoCommand
				bindings = append(bindings, b)
			}
		case editor.ToggleSoftWrap:
			if a.shadowEditorSoftWrap(b) {
				b.Command = editor.NoCommand
				bindings = append(bindings, b)
			}
		}
	}
	if len(bindings) == 0 {
		bindings = nil
	}
	st.Bindings = bindings
}

// shortcutMatchesBinding reports whether the action's key is exactly the
// binding's, chords included.
func (a *App) shortcutMatchesBinding(id shortcutAction, b editor.Binding) bool {
	if b.ThenKey != 0 {
		return false
	}
	target, ok := a.shortcutTargetOf(id)
	return ok && b.Mods == target.mods && b.Key == target.key
}

// shadowEditorSoftWrap reports whether the editor's own word wrap key must
// be taken away: its per-tab toggle would disagree with the app's setting
// when the action uses another key or none. Only the platform's Alt+Z is
// touched; the editor's Cmd+K Cmd+Z chord on macOS stays.
func (a *App) shadowEditorSoftWrap(b editor.Binding) bool {
	if b.ThenKey != 0 {
		return false
	}
	altZ, err := shortcuts.Parse("Alt+Z")
	if err != nil {
		return false
	}
	mods, key, ok := altZ.UI()
	if !ok || b.Mods != mods || b.Key != key {
		return false
	}
	return !a.shortcutMatchesBinding(shortcutSoftWrap, b)
}

// applyShortcuts rebuilds the resolved shortcuts and the menu, and gives
// every open editor its bindings. The settings call it after a change.
func (a *App) applyShortcuts() {
	a.rebuildShortcutIndex()
	a.InstallMenu()
	for _, p := range []*Pane{&a.left, &a.right} {
		for _, tab := range p.tabs {
			a.applyEditorShortcuts(tab.state)
		}
	}
	a.update()
}
