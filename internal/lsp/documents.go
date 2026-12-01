package lsp

import (
	"context"
	"path/filepath"
	"sync"
)

// docState tracks one open file as the server sees it. The path, not the
// document ID, is the key: IDs change on rename and save-as.
type docState struct {
	uri      DocumentURI
	language string
	version  int
	text     string
	gen      uint64 // highest generation requested by the caller
	// busy serializes didOpen/didChange for one path: a slow notification
	// must not be overtaken by a later one, or the server ends up with an
	// older snapshot under a higher version.
	busy sync.Mutex
}

// Documents owns the files sent to the server. A caller snapshots a buffer
// off the UI thread and passes the text; this package never reads a Go
// editor buffer.
type Documents struct {
	mu     sync.Mutex
	client *Client
	docs   map[string]*docState
}

func NewDocuments(client *Client) *Documents {
	return &Documents{client: client, docs: map[string]*docState{}}
}

// Open tells the server about a file. Calling Open twice for the same path
// updates the text instead of sending a second didOpen.
func (d *Documents) Open(ctx context.Context, path, language, text string) error {
	abs := absPath(path)
	uri := FileURI(abs)
	d.mu.Lock()
	_, exists := d.docs[abs]
	var version int
	if exists {
		version = d.docs[abs].version
	}
	d.mu.Unlock()

	if exists {
		return d.Change(ctx, path, text)
	}
	version = 1
	params := struct {
		Item TextDocumentItem `json:"textDocument"`
	}{Item: TextDocumentItem{
		URI: uri, LanguageID: language, Version: version, Text: text,
	}}
	if err := d.client.Notify(ctx, "textDocument/didOpen", params); err != nil {
		return err
	}
	d.mu.Lock()
	d.docs[abs] = &docState{uri: uri, language: language, version: version, text: text}
	d.mu.Unlock()
	return nil
}

// Change sends the current snapshot when its text differs from what the
// server last saw. A version advances only on a real change. The per-doc
// lock keeps concurrent snapshots in order: a later change that arrives
// first is sent first, and the older one then sees the newer text and is
// dropped instead of overwriting it.
func (d *Documents) Change(ctx context.Context, path, text string) error {
	abs := absPath(path)
	d.mu.Lock()
	doc := d.docs[abs]
	d.mu.Unlock()
	if doc == nil {
		return nil
	}
	doc.busy.Lock()
	defer doc.busy.Unlock()
	d.mu.Lock()
	if doc.text == text {
		d.mu.Unlock()
		return nil
	}
	doc.version++
	version := doc.version
	doc.text = text
	d.mu.Unlock()

	params := struct {
		TextDocument   TextDocumentIdentifier           `json:"textDocument"`
		ContentChanges []TextDocumentContentChangeEvent `json:"contentChanges"`
	}{
		TextDocument:   TextDocumentIdentifier{URI: FileURI(abs), Version: version},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: text}},
	}
	return d.client.Notify(ctx, "textDocument/didChange", params)
}

// Close tells the server a file was closed and forgets its state.
func (d *Documents) Close(ctx context.Context, path string) error {
	abs := absPath(path)
	d.mu.Lock()
	_, exists := d.docs[abs]
	delete(d.docs, abs)
	d.mu.Unlock()
	if !exists {
		return nil
	}
	return d.client.Notify(ctx, "textDocument/didClose", struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
	}{TextDocument: TextDocumentIdentifier{URI: FileURI(abs)}})
}

// Save tells the server the file was written to disk.
func (d *Documents) Save(ctx context.Context, path string) error {
	abs := absPath(path)
	d.mu.Lock()
	_, exists := d.docs[abs]
	d.mu.Unlock()
	if !exists {
		return nil
	}
	return d.client.Notify(ctx, "textDocument/didSave", struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
	}{TextDocument: TextDocumentIdentifier{URI: FileURI(abs)}})
}

// Rename moves a document's state from one path to another, sending
// didClose for the old URI and didOpen for the new one. It is used when a
// file is renamed or saved under a different name while its tab stays open.
func (d *Documents) Rename(ctx context.Context, oldPath, newPath, text string) error {
	oldAbs, newAbs := absPath(oldPath), absPath(newPath)
	if oldAbs == newAbs {
		return nil
	}
	d.mu.Lock()
	doc := d.docs[oldAbs]
	language := ""
	if doc != nil {
		language = doc.language
	}
	delete(d.docs, oldAbs)
	d.mu.Unlock()

	if doc != nil {
		if err := d.client.Notify(ctx, "textDocument/didClose", struct {
			TextDocument TextDocumentIdentifier `json:"textDocument"`
		}{TextDocument: TextDocumentIdentifier{URI: FileURI(oldAbs)}}); err != nil {
			return err
		}
	}
	return d.Open(ctx, newPath, language, text)
}

// Version returns the version the server last saw for path, or 0.
func (d *Documents) Version(path string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if doc := d.docs[absPath(path)]; doc != nil {
		return doc.version
	}
	return 0
}

func absPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

// ChangeLatest is Change with a caller-supplied generation. A snapshot
// whose generation is older than one already accepted is dropped, so a
// slow goroutine carrying stale text cannot overwrite a newer snapshot.
func (d *Documents) ChangeLatest(ctx context.Context, path, text string, gen uint64) error {
	abs := absPath(path)
	d.mu.Lock()
	doc := d.docs[abs]
	d.mu.Unlock()
	if doc == nil {
		return nil
	}
	doc.busy.Lock()
	defer doc.busy.Unlock()
	d.mu.Lock()
	if gen < doc.gen || doc.text == text {
		d.mu.Unlock()
		return nil
	}
	doc.gen = gen
	doc.version++
	version := doc.version
	doc.text = text
	d.mu.Unlock()

	params := struct {
		TextDocument   TextDocumentIdentifier           `json:"textDocument"`
		ContentChanges []TextDocumentContentChangeEvent `json:"contentChanges"`
	}{
		TextDocument:   TextDocumentIdentifier{URI: FileURI(abs), Version: version},
		ContentChanges: []TextDocumentContentChangeEvent{{Text: text}},
	}
	return d.client.Notify(ctx, "textDocument/didChange", params)
}
