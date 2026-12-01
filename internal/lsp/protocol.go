// Package lsp is a small Language Server Protocol client. It speaks LSP
// 3.17 over stdio on top of sourcegraph/jsonrpc2 and keeps its own message
// types: only the fields ZPad uses, with json.RawMessage for extensions it
// does not know. The editor renders the results; this package knows no UI.
package lsp

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// DocumentURI is a file:// URI. LSP uses URIs rather than paths, and UTF-16
// offsets rather than UTF-8, so both conversions live here.
type DocumentURI string

// FileURI converts an absolute path to a file URI. Windows drive letters
// become a leading slash and separators become forward slashes.
func FileURI(path string) DocumentURI {
	path = filepath.ToSlash(path)
	// A Windows drive letter needs a leading slash in a file URI; a
	// UNC path already starts with two slashes. Unix paths are absolute.
	if runtime.GOOS == "windows" && len(path) >= 2 && path[1] == ':' {
		path = "/" + path
	}
	u := &url.URL{Scheme: "file", Path: path}
	return DocumentURI(u.String())
}

// Path returns the filesystem path of uri, or "" when it is not a file URI.
func (u DocumentURI) Path() string {
	parsed, err := url.Parse(string(u))
	if err != nil || parsed.Scheme != "file" {
		return ""
	}
	path := parsed.Path
	if runtime.GOOS == "windows" && strings.HasPrefix(path, "/") {
		rest := path[1:]
		if len(rest) >= 2 && rest[1] == ':' {
			path = rest
		}
	}
	path = filepath.FromSlash(path)
	if runtime.GOOS == "windows" {
		path = filepath.Clean(path)
	}
	return path
}

// Position is a zero-based line and UTF-16 character offset in that line.
type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// Range is a span in a document.
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// TextDocumentIdentifier names a document by URI and version.
type TextDocumentIdentifier struct {
	URI     DocumentURI `json:"uri"`
	Version int         `json:"version,omitempty"`
}

// TextDocumentItem opens a document with its initial text.
type TextDocumentItem struct {
	URI        DocumentURI `json:"uri"`
	LanguageID string      `json:"languageId"`
	Version    int         `json:"version"`
	Text       string      `json:"text"`
}

// TextDocumentContentChangeEvent is a full-text change. ZPad sends whole
// snapshots: the buffer is a persistent tree, so a full change is cheap to
// make and far simpler to keep in sync than incremental edits.
type TextDocumentContentChangeEvent struct {
	Text string `json:"text"`
}

// CompletionItem is what a completion list offers.
type CompletionItem struct {
	Label            string          `json:"label"`
	Kind             int             `json:"kind,omitempty"`
	Detail           string          `json:"detail,omitempty"`
	Documentation    json.RawMessage `json:"documentation,omitempty"`
	InsertText       string          `json:"insertText,omitempty"`
	InsertTextFormat int             `json:"insertTextFormat,omitempty"`
	FilterText       string          `json:"filterText,omitempty"`
	SortText         string          `json:"sortText,omitempty"`
	TextEdit         *TextEdit       `json:"textEdit,omitempty"`
}

// TextEdit replaces a range with new text.
type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

// CompletionList is either a list of items or isIncomplete=true with a
// partial list. Both shapes are handled by the caller.
type CompletionList struct {
	IsIncomplete bool             `json:"isIncomplete"`
	Items        []CompletionItem `json:"items"`
}

// MarkupContent is the documented hover form; plain strings are accepted
// for older servers.
type MarkupContent struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// Hover is the response of textDocument/hover.
type Hover struct {
	Contents json.RawMessage `json:"contents"`
	Range    *Range          `json:"range,omitempty"`
}

// Location is a place in a file, for definitions and references.
type Location struct {
	URI   DocumentURI `json:"uri"`
	Range Range       `json:"range"`
}

// Diagnostic is one problem on a range of text.
type Diagnostic struct {
	Range    Range           `json:"range"`
	Severity int             `json:"severity,omitempty"`
	Message  string          `json:"message"`
	Source   string          `json:"source,omitempty"`
	Code     json.RawMessage `json:"code,omitempty"`
}

// PublishDiagnosticsParams is the notification carrying a file's diagnostics.
type PublishDiagnosticsParams struct {
	URI         DocumentURI  `json:"uri"`
	Version     int          `json:"version,omitempty"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// CallHierarchyItem identifies a symbol for call hierarchy requests.
type CallHierarchyItem struct {
	Name           string      `json:"name"`
	Kind           int         `json:"kind"`
	URI            DocumentURI `json:"uri"`
	Range          Range       `json:"range"`
	SelectionRange Range       `json:"selectionRange"`
}

// CallHierarchyIncomingCall names a caller of an item.
type CallHierarchyIncomingCall struct {
	From       CallHierarchyItem `json:"from"`
	FromRanges []Range           `json:"fromRanges"`
}

// InitializeParams is the handshake sent to a server.
type InitializeParams struct {
	ProcessID        int                `json:"processId,omitempty"`
	RootURI          DocumentURI        `json:"rootUri,omitempty"`
	Capabilities     ClientCapabilities `json:"capabilities"`
	WorkspaceFolders []WorkspaceFolder  `json:"workspaceFolders,omitempty"`
}

// WorkspaceFolder names a workspace root.
type WorkspaceFolder struct {
	URI  DocumentURI `json:"uri"`
	Name string      `json:"name"`
}

// ClientCapabilities declares what ZPad supports. Keep it minimal: servers
// fall back gracefully and we do not promise features we cannot render.
type ClientCapabilities struct {
	TextDocument TextDocumentClientCapabilities `json:"textDocument,omitempty"`
	Workspace    WorkspaceClientCapabilities    `json:"workspace,omitempty"`
}

type TextDocumentClientCapabilities struct {
	Completion CompletionClientCapabilities `json:"completion,omitempty"`
	Hover      *struct{}                    `json:"hover,omitempty"`
}

type CompletionClientCapabilities struct {
	CompletionItem struct {
		DocumentationFormat []string `json:"documentationFormat,omitempty"`
		SnippetSupport      bool     `json:"snippetSupport,omitempty"`
	} `json:"completionItem,omitempty"`
}

type WorkspaceClientCapabilities struct {
	WorkspaceFolders bool `json:"workspaceFolders,omitempty"`
	Configuration    bool `json:"configuration,omitempty"`
}

// InitializeResult is the server's capabilities. We only need to know
// whether it can do the features we wire up.
type InitializeResult struct {
	Capabilities ServerCapabilities `json:"capabilities"`
	ServerInfo   *struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"serverInfo,omitempty"`
}

type ServerCapabilities struct {
	HoverProvider      bool `json:"hoverProvider,omitempty"`
	DefinitionProvider bool `json:"definitionProvider,omitempty"`
	CompletionProvider *struct {
		TriggerCharacters []string `json:"triggerCharacters,omitempty"`
	} `json:"completionProvider,omitempty"`
	CallHierarchyProvider bool            `json:"callHierarchyProvider,omitempty"`
	TextDocumentSync      json.RawMessage `json:"textDocumentSync,omitempty"`
}

// OffsetAt converts a UTF-16 character position to a byte offset in text.
// LSP counts UTF-16 code units; the editor counts bytes.
func OffsetAt(text string, pos Position) int {
	line := 0
	offset := 0
	for offset < len(text) && line < pos.Line {
		if text[offset] == '\n' {
			line++
		}
		offset++
	}
	if line < pos.Line {
		return len(text)
	}
	units := 0
	for offset < len(text) && text[offset] != '\n' && units < pos.Character {
		r, size := decodeRune(text[offset:])
		units += utf16.RuneLen(r)
		offset += size
	}
	return offset
}

// PositionAt converts a byte offset in text to an LSP UTF-16 position.
func PositionAt(text string, offset int) Position {
	offset = max(0, min(offset, len(text)))
	line := strings.Count(text[:offset], "\n")
	lineStart := strings.LastIndexByte(text[:offset], '\n') + 1
	character := 0
	for i := lineStart; i < offset; {
		r, size := decodeRune(text[i:])
		character += utf16.RuneLen(r)
		i += size
	}
	return Position{Line: line, Character: character}
}

func decodeRune(s string) (rune, int) {
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && size == 1 {
		return rune(s[0]), 1
	}
	return r, size
}

// pathFor returns a printable path for an LSP URI, for logs and errors.
func pathFor(uri DocumentURI) string {
	path := uri.Path()
	if path == "" {
		return fmt.Sprint(uri)
	}
	return path
}
