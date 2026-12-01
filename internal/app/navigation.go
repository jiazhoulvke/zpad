package app

import "github.com/egoist/mygo/ui/editor"

// navLocation is one entry in the go-back history. It uses the file path,
// never Document.ID, which changes on rename and is empty for new files.
type navLocation struct {
	path string
	pos  editor.Pos
}

// navLocation captures where a jump started, for a later "go back".
func (a *App) navLocation(tab *Tab) navLocation {
	if tab == nil || tab.doc == nil {
		return navLocation{}
	}
	return navLocation{path: tab.doc.Path, pos: tab.state.CursorPos()}
}

// pushNav records where a jump started and drops the forward stack, as a
// browser does when following a new link.
func (a *App) pushNav(loc navLocation) {
	if loc.path == "" {
		return
	}
	a.navBack = append(a.navBack, loc)
	a.navForward = a.navForward[:0]
}

// navigateBack returns to the location before the last jump.
func (a *App) navigateBack() {
	for len(a.navBack) > 0 {
		loc := a.navBack[len(a.navBack)-1]
		a.navBack = a.navBack[:len(a.navBack)-1]
		current := a.navLocation(a.activeTab())
		if current.path != "" {
			a.navForward = append(a.navForward, current)
		}
		if a.findDocument(loc.path) == nil {
			continue // the file was closed; skip it
		}
		a.revealLocation(revealRequest{path: loc.path, line: loc.pos.Line, col: loc.pos.Col})
		return
	}
}

// navigateForward redoes a location the user went back from.
func (a *App) navigateForward() {
	for len(a.navForward) > 0 {
		loc := a.navForward[len(a.navForward)-1]
		a.navForward = a.navForward[:len(a.navForward)-1]
		current := a.navLocation(a.activeTab())
		if current.path != "" {
			a.navBack = append(a.navBack, current)
		}
		if a.findDocument(loc.path) == nil {
			continue
		}
		a.revealLocation(revealRequest{path: loc.path, line: loc.pos.Line, col: loc.pos.Col})
		return
	}
}
