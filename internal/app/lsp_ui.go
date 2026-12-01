package app

import (
	"context"
	"log"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/helloxz/zpad/internal/lsp"
	"github.com/helloxz/zpad/locales"
)

// lspState is the app side of one language server. Debounce timers and
// request generations are per editor state: the same document can be open
// in two tabs with different carets, and a late answer must not paint a
// completion list on the wrong one.
type lspState struct {
	gen    atomic.Uint64
	cancel context.CancelFunc
}

// configureLSP attaches the editor callbacks that use a language server.
// It runs on the main thread each frame, so changing the settings takes
// effect without reopening a tab.
func (a *App) configureLSP(tab *Tab, st *editor.State) {
	st.OnCompletion, st.OnHover, st.OnDefinition = nil, nil, nil
	client, lang, ok := a.lspFor(tab)
	if !ok {
		return
	}
	_ = client
	_ = lang
	// The callbacks are filled in by the helpers below, which capture the
	// tab and its editor state.
	a.setLSPCompletion(tab, st)
	a.setLSPHover(tab, st)
	a.setLSPDefinition(tab, st)
}

// lspFor reports whether LSP is usable for tab's document. Untitled,
// read-only, huge and unhighlighted files are left alone: a server cannot
// do useful work on text we cannot even syntax-highlight.
func (a *App) lspFor(tab *Tab) (*lsp.Client, string, bool) {
	if tab == nil || tab.doc == nil || tab.preview {
		return nil, "", false
	}
	doc := tab.doc
	if doc.Path == "" || doc.ReadOnly || doc.Language == nil ||
		doc.Buffer.Len() > largeDegradeBytes || doc.Buffer.LineCount() > maxLines {
		return nil, "", false
	}
	if a.lspMgr == nil || !a.lspMgr.Enabled() {
		return nil, "", false
	}
	// A language server works on a workspace: its index and caches live
	// there. Without a workspace, cmd.Dir would default to ZPad's own
	// directory (the exe folder), which is wrong for every server.
	if a.root == "" {
		return nil, "", false
	}
	lang := a.languageID(doc.Language.Name)
	if lang == "" {
		return nil, "", false
	}
	client := a.lspMgr.ClientFor(context.Background(), lang)
	if client == nil {
		return nil, "", false
	}
	return client, lang, true
}

// languageID returns the LSP language id for a document's language, using
// the editor's name in lower case as the LSP convention. A language is only
// usable when the user configured a server for it, so the settings map is
// the single source of truth and no list of languages is hard-coded.
func (a *App) languageID(name string) string {
	if name == "" || a.lspMgr == nil {
		return ""
	}
	lang := strings.ToLower(name)
	if _, configured := a.Settings.LSPServers[lang]; configured {
		return lang
	}
	return ""
}

// lspDocumentText is a UTF-8 snapshot taken off the main thread. Buffers
// are safe to read from any goroutine.
func lspDocumentText(tab *Tab) string {
	return tab.doc.Buffer.Snapshot().String()
}

// setLSPCompletion wires word-triggered and explicit completion requests.
// Auto requests are debounced; an explicit Ctrl+Space goes at once.
func (a *App) setLSPCompletion(tab *Tab, st *editor.State) {
	state := &lspState{}
	st.OnCompletion = func(req editor.CompletionRequest) {
		delay := 120 * time.Millisecond
		if req.Explicit {
			delay = 0
		}
		gen := state.gen.Add(1)
		if state.cancel != nil {
			state.cancel()
		}
		ctx, cancel := context.WithCancel(context.Background())
		state.cancel = cancel
		a.afterLSPDelay(delay, func() {
			if gen != state.gen.Load() {
				return
			}
			client, _, ok := a.lspFor(tab)
			if !ok {
				return
			}
			text := lspDocumentText(tab)
			pos := lsp.PositionAt(text, req.Offset)
			items, _, err := client.Completion(ctx, tab.doc.Path, pos)
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("lsp completion: %v", err)
				}
				return
			}
			result := make([]editor.Completion, 0, len(items))
			for _, item := range items {
				result = append(result, completionOf(item))
			}
			start := req.Offset - len(req.Prefix)
			a.onUI(func() {
				if gen == state.gen.Load() && a.tabAlive(tab) {
					st.ShowCompletions(start, result)
				}
			})
		})
	}
}

func (a *App) afterLSPDelay(delay time.Duration, fn func()) {
	if delay <= 0 || a.win == nil {
		go fn()
		return
	}
	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
			fn()
		}
	}()
}

func completionOf(item lsp.CompletionItem) editor.Completion {
	text := item.InsertText
	if text == "" && item.TextEdit != nil {
		text = item.TextEdit.NewText
	}
	doc := lsp.HoverText(item.Documentation)
	return editor.Completion{
		Label: item.Label, Detail: item.Detail,
		Kind:   completionKind(item.Kind),
		Insert: text, FilterText: item.FilterText,
		Documentation: doc,
	}
}

func completionKind(kind int) editor.CompletionKind {
	switch kind {
	case 2:
		return editor.CompletionKeyword
	case 3:
		return editor.CompletionFunction
	case 4:
		return editor.CompletionType
	case 5:
		return editor.CompletionField
	case 6:
		return editor.CompletionVariable
	case 7:
		return editor.CompletionVariable
	case 8:
		return editor.CompletionFunction
	case 9:
		return editor.CompletionModule
	case 10:
		return editor.CompletionVariable
	case 11:
		return editor.CompletionType
	case 12:
		return editor.CompletionFunction
	case 13:
		return editor.CompletionType
	case 14:
		return editor.CompletionConstant
	case 15:
		return editor.CompletionVariable
	case 16:
		return editor.CompletionSnippet
	}
	return editor.CompletionText
}

// setLSPHover wires hover requests. A short debounce avoids a request for
// every word the pointer crosses.
func (a *App) setLSPHover(tab *Tab, st *editor.State) {
	state := &lspState{}
	st.OnHover = func(req editor.HoverRequest) {
		gen := state.gen.Add(1)
		if state.cancel != nil {
			state.cancel()
		}
		ctx, cancel := context.WithCancel(context.Background())
		state.cancel = cancel
		genAtRequest := gen
		a.afterLSPDelay(100*time.Millisecond, func() {
			if genAtRequest != state.gen.Load() {
				return
			}
			client, _, ok := a.lspFor(tab)
			if !ok {
				return
			}
			text := lspDocumentText(tab)
			pos := lsp.PositionAt(text, req.Offset)
			hover, err := client.Hover(ctx, tab.doc.Path, pos)
			if err != nil || ctx.Err() != nil {
				return
			}
			body := lsp.HoverText(hover.Contents)
			if body == "" {
				return
			}
			start, end := req.Offset, req.Offset
			if hover.Range != nil {
				start = lsp.OffsetAt(text, hover.Range.Start)
				end = lsp.OffsetAt(text, hover.Range.End)
			}
			a.onUI(func() {
				if genAtRequest == state.gen.Load() && a.tabAlive(tab) {
					st.ShowHover(start, end, body, nil)
				}
			})
		})
	}
}

// setLSPDefinition goes to the first definition the server reports. The
// current caret is pushed onto the navigation stack only after a usable
// target arrives, so a failed request never pollutes the history.
func (a *App) setLSPDefinition(tab *Tab, st *editor.State) {
	st.OnDefinition = func(offset int) {
		client, _, ok := a.lspFor(tab)
		if !ok {
			return
		}
		from := a.navLocation(tab)
		text := lspDocumentText(tab)
		pos := lsp.PositionAt(text, offset)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		locations, err := client.Definition(ctx, tab.doc.Path, pos)
		if err != nil || len(locations) == 0 {
			return
		}
		target := locations[0]
		path := target.URI.Path()
		if path == "" {
			return
		}
		a.onUI(func() {
			if !a.tabAlive(tab) {
				return
			}
			a.pushNav(from)
			a.revealLocation(revealRequest{
				path: path,
				line: target.Range.Start.Line,
				col:  target.Range.Start.Character,
			})
		})
	}
}

// syncLSPDocument sends the buffer if its version changed. Called from the
// frame, so it runs on the main thread; the snapshot text is copied first.
func (a *App) syncLSPDocument(tab *Tab) {
	if a.lspMgr == nil || !a.lspMgr.Enabled() || tab == nil || tab.doc == nil || tab.doc.Path == "" {
		return
	}
	lang := a.languageID(docLanguageName(tab.doc))
	if lang == "" {
		return
	}
	docs := a.lspMgr.DocumentsFor(lang)
	if docs == nil {
		return
	}
	text := lspDocumentText(tab)
	path := tab.doc.Path
	if a.lspSyncedText[path] == text {
		return // unchanged since the last sync; do not spawn a goroutine per frame
	}
	a.lspSyncedText[path] = text
	gen := a.lspSyncGen[path] + 1
	a.lspSyncGen[path] = gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if docs.Version(path) == 0 {
			_ = docs.Open(ctx, path, lang, text)
		} else {
			_ = docs.ChangeLatest(ctx, path, text, gen)
		}
	}()
}

func docLanguageName(doc *Document) string {
	if doc.Language == nil {
		return ""
	}
	return doc.Language.Name
}

// publishLSPDiagnostics hands diagnostics to every tab showing the file.
func (a *App) publishLSPDiagnostics(language, path string, items []lsp.Diagnostic, version int) {
	a.onUI(func() {
		doc := a.findDocument(path)
		if doc == nil {
			return
		}
		ds := diagnosticsOf(doc.Buffer.Snapshot().String(), items)
		for _, tab := range a.tabsForDocument(doc) {
			tab.state.SetDiagnostics(uint64(version), ds)
		}
	})
}

func severityOf(severity int) editor.Severity {
	switch severity {
	case 2:
		return editor.SeverityWarning
	case 3:
		return editor.SeverityInfo
	case 4:
		return editor.SeverityHint
	}
	return editor.SeverityError
}

func (a *App) tabsForDocument(doc *Document) []*Tab {
	var out []*Tab
	for _, p := range []*Pane{&a.left, &a.right} {
		for _, tab := range p.tabs {
			if tab.doc == doc {
				out = append(out, tab)
			}
		}
	}
	return out
}

// tabAlive reports whether tab is still shown in either pane.
func (a *App) tabAlive(tab *Tab) bool {
	for _, p := range []*Pane{&a.left, &a.right} {
		for _, t := range p.tabs {
			if t == tab {
				return true
			}
		}
	}
	return false
}

// flushLSPDiagnostics shows the cached diagnostics of tab's document when
// the cache has caught up with the buffer. A stale cache is left alone: the
// editor moves old diagnostics through edits on its own, so replacing them
// with stale ones would lose the correction.
func (a *App) flushLSPDiagnostics(tab *Tab) {
	if a.lspMgr == nil || !a.lspMgr.Enabled() || tab == nil || tab.doc == nil {
		return
	}
	lang := a.languageID(docLanguageName(tab.doc))
	if lang == "" {
		return
	}
	diags := a.lspMgr.DiagnosticsFor(lang)
	if diags == nil {
		return
	}
	items, version := diags.Get(tab.doc.Path)
	if len(items) == 0 {
		return
	}
	ds := diagnosticsOf(tab.doc.Buffer.Snapshot().String(), items)
	tab.state.SetDiagnostics(uint64(version), ds)
}

// configureLSPManager applies the current settings to the manager. Called
// at startup and whenever the user changes the LSP settings.
func (a *App) configureLSPManager() {
	if a.lspMgr == nil {
		return
	}
	servers := map[string]string{}
	for language, command := range a.Settings.LSPServers {
		if strings.TrimSpace(command) != "" {
			servers[language] = command
		}
	}
	// Reconfigure in place: replacing the Manager would orphan every
	// running server and drop its document/diagnostic state.
	a.lspMgr.Reconfigure(a.root, a.Settings.LSPEnabled, servers)
}

// lspDocumentRenamed tells the server that a tab's file moved. The buffer
// text is already the new file's content, so a didClose + didOpen keeps the
// server's view in step without re-reading the file.
func (a *App) lspDocumentRenamed(oldPath, newPath string, doc *Document) {
	if a.lspMgr == nil || !a.lspMgr.Enabled() || oldPath == newPath || doc == nil {
		return
	}
	lang := a.languageID(docLanguageName(doc))
	if lang == "" {
		return
	}
	docs := a.lspMgr.DocumentsFor(lang)
	if docs == nil || docs.Version(oldPath) == 0 {
		return
	}
	text := doc.Buffer.Snapshot().String()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = docs.Rename(ctx, oldPath, newPath, text)
	}()
}

// diagnosticsOf converts LSP diagnostics once, from a single snapshot
// string: copying the whole buffer for every diagnostic would make a large
// file with many problems stall the UI thread.
func diagnosticsOf(text string, items []lsp.Diagnostic) []editor.Diagnostic {
	ds := make([]editor.Diagnostic, 0, len(items))
	for _, item := range items {
		ds = append(ds, editor.Diagnostic{
			Start:    lsp.OffsetAt(text, item.Range.Start),
			End:      lsp.OffsetAt(text, item.Range.End),
			Severity: severityOf(item.Severity),
			Message:  item.Message,
			Source:   item.Source,
		})
	}
	return ds
}

// lspStatusButton shows whether language servers are configured and running.
// Clicking it opens a menu with one line per configured language and a
// reconnect action, so the user can see and retry a failed server without
// digging through settings.
func (a *App) lspStatusButton(c *ui.Context, t *ui.Theme) {
	if a.lspMgr == nil || len(a.Settings.LSPServers) == 0 {
		return
	}
	statuses := a.lspMgr.Statuses()
	running, failed := 0, 0
	for _, s := range statuses {
		if s.Running {
			running++
		} else if s.Error != "" {
			failed++
		}
	}
	label := locales.LspStatus()
	color := t.TextMuted
	if failed > 0 {
		color = t.Danger
	} else if running > 0 {
		color = t.Success
	}
	ui.PopoverMenuButton(c, label, func(m *ui.Menu) {
		if !a.lspMgr.Enabled() {
			m.Item(locales.LspStatusDisabled()).Disabled(true)
			return
		}
		if a.root == "" {
			m.Item(locales.LspStatusNoWorkspace()).Disabled(true)
			return
		}
		for _, s := range statuses {
			state := locales.LspStatusStopped()
			if s.Running {
				state = locales.LspStatusRunning()
			} else if s.Error != "" {
				state = locales.LspStatusError() + ": " + s.Error
			}
			command, errText := s.Command, s.Error
			m.Submenu(s.Language+" — "+state, func(mm *ui.Menu) {
				mm.Item(command).Disabled(true)
				if errText != "" {
					mm.Item(errText).Disabled(true)
				}
			})
		}
		m.Separator()
		for _, s := range statuses {
			lang := s.Language
			if m.Item(locales.LspStatusReconnect() + " · " + lang).Chosen() {
				a.lspMgr.Restart(lang)
				a.update()
			}
		}
	}, menuButtonCursorOptions()).FontSize(11).Padding(0, 3).TextColor(color).Cursor(ui.CursorPointer)
}

// lspLanguageBadge puts a small mark after the status-bar language name
// when a language server is configured for it: a green check while the
// server is running, a red cross after a failed start. The tooltip shows
// the full command line, and the error when there was one.
func (a *App) lspLanguageBadge(c *ui.Context, t *ui.Theme, doc *Document) {
	if a.lspMgr == nil || doc == nil || doc.Language == nil {
		return
	}
	lang := strings.ToLower(doc.Language.Name)
	for _, status := range a.lspMgr.Statuses() {
		if status.Language != lang {
			continue
		}
		tooltip := status.Command
		if status.Error != "" {
			tooltip += "\n" + status.Error
		}
		if status.Running {
			ui.Icon(c, iconCheck).FontSize(11).TextColor(t.Success).Tooltip(tooltip)
		} else if status.Error != "" {
			ui.Icon(c, iconClose).FontSize(11).TextColor(t.Danger).Tooltip(tooltip)
		}
		return
	}
}
