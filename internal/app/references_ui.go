package app

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/helloxz/zpad/internal/lsp"
	"github.com/helloxz/zpad/locales"
)

// refKind says which LSP request filled the reference panel.
type refKind uint8

const (
	refReferences refKind = iota
	refCallers
	refImplementations
)

// refRow is one result: a path, a zero-based line and column, and a preview.
type refRow struct {
	path string
	line int
	col  int
	text string
}

// referencesModal shows the places a symbol is used, called, or implemented.
// It follows the search panel's pattern: a list of grouped results, arrow
// keys to choose, Enter to open, Escape to close.
func (a *App) referencesModal(c *ui.Context, t *ui.Theme) {
	if !a.refOpen {
		return
	}
	width, height := c.Size()
	panelW := min(float32(680), width-40)
	if panelW < 280 {
		panelW = max(width-24, 240)
	}
	panelH := min(float32(540), height*0.72)
	if panelH < 220 {
		panelH = max(height-80, 200)
	}
	ui.DialogBase(c, &a.refOpen, func(backdrop, panel ui.Element) {
		c.SetTheme(t)
		backdrop.Background(ui.RGBA(0, 0, 0, 0.35))
		panel.Width(panelW).Height(panelH).Padding(14).Gap(10).
			Background(t.Background).Border(1, t.Border).Radius(14).
			Shadow(0, 16, 48, 0, ui.RGBA(0, 0, 0, 0.28))
		panel.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, a.refTitle()).FontSize(14).Bold().Grow(1)
				ui.Text(c, a.refStatus()).FontSize(12).TextColor(t.TextMuted)
				if b := ui.Button(c, locales.SearchClear()); b.Clicked() {
					a.closeReferences()
				}
			})
			a.searchList.Selected = &a.refSel
			a.searchList.Header = func(int) bool { return false }
			a.searchList.Label = func(i int) string {
				if i < 0 || i >= len(a.refRows) {
					return ""
				}
				r := a.refRows[i]
				return filepath.Base(r.path) + ":" + itoa(r.line+1) + ":" + itoa(r.col+1)
			}
			a.searchList.Key = func(i int) any {
				if i < 0 || i >= len(a.refRows) {
					return i
				}
				r := a.refRows[i]
				return r.path + ":" + itoa(r.line) + ":" + itoa(r.col)
			}
			list := ui.List(c, &a.searchList, len(a.refRows), func(i int) {
				if i < 0 || i >= len(a.refRows) {
					return
				}
				r := a.refRows[i]
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, filepath.Base(r.path)).FontSize(12).Bold().Shrink(0)
					ui.Text(c, r.text).FontSize(12).Grow(1).SingleLine().TruncateMiddle()
				})
			}).Grow(1)
			if list.Submitted() {
				a.openSelectedReference()
			}
		})
	})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func (a *App) refTitle() string {
	switch a.refKind {
	case refCallers:
		return locales.LspCallers()
	case refImplementations:
		return locales.LspImplementations()
	}
	return locales.LspReferences()
}

func (a *App) refStatus() string {
	if a.refBusy {
		return "…"
	}
	if len(a.refRows) == 0 {
		return locales.LspNoResults()
	}
	return itoa(len(a.refRows))
}

// openReferences asks the server for the places related to the symbol at
// the active caret, then shows them in the panel.
func (a *App) openReferences(kind refKind) {
	a.refKind = kind
	a.refRows = nil
	a.refSel = -1
	a.refBusy = true
	a.refOpen = true
	a.refErr = ""
	a.searchList = ui.ListState{}
	a.update()

	tab := a.activeTab()
	if tab == nil || tab.doc == nil {
		a.refBusy = false
		return
	}
	from := a.navLocation(tab)
	client, _, ok := a.lspFor(tab)
	if !ok {
		a.refBusy = false
		a.refErr = locales.LspNoResults()
		return
	}
	offset := tab.state.Cursor()
	text := lspDocumentText(tab)
	pos := lsp.PositionAt(text, offset)
	path := tab.doc.Path

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var locations []lsp.Location
		var err error
		switch kind {
		case refReferences:
			locations, err = client.References(ctx, path, pos, true)
		case refCallers:
			var items []lsp.CallHierarchyItem
			items, err = client.PrepareCallHierarchy(ctx, path, pos)
			if err == nil && len(items) > 0 {
				var calls []lsp.CallHierarchyIncomingCall
				calls, err = client.IncomingCalls(ctx, items[0])
				for _, call := range calls {
					locations = append(locations, lsp.Location{URI: call.From.URI, Range: call.From.Range})
				}
			}
		case refImplementations:
			locations, err = client.Implementations(ctx, path, pos)
		}
		rows := make([]refRow, 0, len(locations))
		for _, loc := range locations {
			locPath := loc.URI.Path()
			if locPath == "" {
				continue
			}
			line := loc.Range.Start.Line
			body := a.readLSPLine(locPath, line)
			rows = append(rows, refRow{
				path: locPath, line: line, col: loc.Range.Start.Character,
				text: strings.TrimSpace(body),
			})
			if len(rows) >= 1000 {
				break
			}
		}
		a.onUI(func() {
			a.refBusy = false
			if err != nil {
				a.refErr = err.Error()
				log.Printf("lsp references: %v", err)
			}
			a.refRows = rows
			if len(rows) > 0 {
				a.refFrom = from
				a.refSel = 0
			}
			a.update()
		})
	}()
}

func (a *App) closeReferences() {
	a.refOpen = false
	a.update()
}

func (a *App) openSelectedReference() {
	if a.refSel < 0 || a.refSel >= len(a.refRows) {
		return
	}
	r := a.refRows[a.refSel]
	a.closeReferences()
	if a.refFrom.path != "" {
		a.pushNav(a.refFrom)
	}
	a.revealLocation(revealRequest{path: r.path, line: r.line, col: r.col})
}

func (a *App) readLSPLine(path string, line int) string {
	doc := a.findDocument(path)
	if doc != nil {
		snap := doc.Buffer.Snapshot()
		if line < 0 || line >= snap.LineCount() {
			return ""
		}
		return snap.Line(line)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if line < 0 || line >= len(lines) {
		return ""
	}
	return lines[line]
}

// lspReferenceContextMenu adds the three reference actions to the editor's
// context menu when a server is available.
func (a *App) lspReferenceContextMenu(tab *Tab, m *ui.Menu) {
	if !a.lspEnabledFor(tab) {
		return
	}
	if m.Item(locales.LspReferences()).Chosen() {
		a.openReferences(refReferences)
	}
	if m.Item(locales.LspCallers()).Chosen() {
		a.openReferences(refCallers)
	}
	if m.Item(locales.LspImplementations()).Chosen() {
		a.openReferences(refImplementations)
	}
}

func (a *App) lspEnabledFor(tab *Tab) bool {
	_, _, ok := a.lspFor(tab)
	return ok
}
