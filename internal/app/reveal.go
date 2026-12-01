package app

import (
	"path/filepath"
	"runtime"
	"strings"
)

// revealRequest is a place to land on once a document is open: a path, a
// line and column, and an optional selection length. A reveal across the
// workspace may name a file no tab shows yet, so the request waits in
// pendingReveal until openPaths finishes reading it.
//
// pendingReveal is the main thread's alone. The open path's failure exit is
// reportOpenFailures, which also runs on the main thread; the background
// reader never touches it.
type revealRequest struct {
	path    string // absolute
	line    int    // 0-based
	col     int    // 0-based, bytes from the line start
	selLen  int    // 0 for a caret
	version uint64 // source buffer version, 0 when none
	used    bool   // consumed by flushReveal
}

// revealLocation lands on a place, opening the file first when no tab shows
// it. It never opens a preview tab: a search hit, a definition or a
// navigation step must stay put until the user chooses to close it.
func (a *App) revealLocation(req revealRequest) {
	if req.path == "" {
		return
	}
	path, err := filepath.Abs(req.path)
	if err != nil {
		return
	}
	req.path = path
	if doc := a.findDocument(path); doc != nil {
		a.revealInDocument(doc, req)
		return
	}
	a.pendingReveal[path] = append(a.pendingReveal[path], req)
	// openPaths claims the read so a second ask for the same path shares it.
	if !a.beginLoading(path) {
		return // a read is already on its way; it will flush this request
	}
	a.loadPaths([]string{path}, a.activePane, false)
}

// flushReveal lands every pending request for path on tab, the tab that
// addDocumentAtMode just made. It marks requests used so the failure exit
// cannot land them twice.
func (a *App) flushReveal(path string, tab *Tab) {
	if tab == nil {
		return
	}
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	queue := a.pendingReveal[path]
	for i := range queue {
		if queue[i].used {
			continue
		}
		queue[i].used = true
		a.revealInTab(tab, queue[i])
	}
	delete(a.pendingReveal, path)
}

// dropReveal forgets requests a failed open will never land. Called from
// reportOpenFailures, on the main thread, never from the background reader.
func (a *App) dropReveal(path string) {
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	delete(a.pendingReveal, path)
}

// revealInDocument finds the tab for doc and lands there. A document shared
// across panes uses the active pane's tab, as activateDocument does.
func (a *App) revealInDocument(doc *Document, req revealRequest) {
	a.activateDocument(doc)
	tab := a.tabForDocument(doc)
	if tab != nil {
		if tab.preview {
			tab.preview = false
		}
		a.revealInTab(tab, req)
	}
}

// revealInTab selects r's place in tab's buffer. The line and column are
// clamped to what the buffer still has, so a reveal after an edit cannot
// land past the end of the text.
func (a *App) revealInTab(tab *Tab, r revealRequest) {
	if tab == nil || tab.state == nil {
		return
	}
	buf := tab.doc.Buffer
	snap := buf.Snapshot()
	line := max(0, min(r.line, snap.LineCount()-1))
	start := snap.LineStart(line)
	end := snap.LineEnd(line)
	col := max(0, min(r.col, end-start))
	off := start + col
	if r.selLen > 0 {
		off2 := min(off+r.selLen, end)
		tab.state.Select(off, off2)
	} else {
		tab.state.Select(off, off)
	}
	a.focusEditor = true
}

// samePath compares two file paths with the platform's case sensitivity:
// Windows and macOS file systems are usually case-insensitive, Linux is not.
func samePath(a, b string) bool {
	if a == b {
		return true
	}
	if strings.EqualFold(a, b) {
		// On Linux, names differing only in case are different files. Use
		// the path separator and the OS to decide; a simple build tag-free
		// check is enough here since this only deduplicates open documents.
		return !isCaseSensitiveFS()
	}
	return false
}

// isCaseSensitiveFS reports whether the running platform distinguishes file
// name case. Kept in one place so reveal and the workspace scan agree.
func isCaseSensitiveFS() bool {
	return runtime.GOOS == "linux" || runtime.GOOS == "freebsd" ||
		runtime.GOOS == "openbsd" || runtime.GOOS == "netbsd" ||
		runtime.GOOS == "dragonfly" || runtime.GOOS == "solaris" ||
		runtime.GOOS == "aix"
}
