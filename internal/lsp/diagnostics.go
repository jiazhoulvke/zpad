package lsp

import "sync"

// Diagnostics caches the last publishDiagnostics per URI. The version is
// the one carried by the notification, or the document's synced version
// when the server omits it; the editor uses it to move diagnostics through
// edits made since they were computed.
type Diagnostics struct {
	mu        sync.Mutex
	byURI     map[DocumentURI]diagnosticEntry
	documents *Documents
}

type diagnosticEntry struct {
	version int
	items   []Diagnostic
}

func NewDiagnostics(documents *Documents) *Diagnostics {
	return &Diagnostics{byURI: map[DocumentURI]diagnosticEntry{}, documents: documents}
}

// Set stores a notification. Called from the connection's goroutine; the
// app callback that shows them must marshal to the UI thread itself.
func (d *Diagnostics) Set(params PublishDiagnosticsParams) {
	version := params.Version
	if version == 0 && d.documents != nil {
		version = d.documents.Version(params.URI.Path())
	}
	d.mu.Lock()
	if len(params.Diagnostics) == 0 {
		delete(d.byURI, params.URI)
	} else {
		d.byURI[params.URI] = diagnosticEntry{version: version, items: params.Diagnostics}
	}
	d.mu.Unlock()
}

// Get returns the cached diagnostics of path and the version they describe.
func (d *Diagnostics) Get(path string) ([]Diagnostic, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry := d.byURI[FileURI(absPath(path))]
	return entry.items, entry.version
}

// Drop forgets a file's diagnostics, for example when it is closed.
func (d *Diagnostics) Drop(path string) {
	d.mu.Lock()
	delete(d.byURI, FileURI(absPath(path)))
	d.mu.Unlock()
}
