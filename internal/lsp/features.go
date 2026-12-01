package lsp

import (
	"context"
	"encoding/json"
)

// Features are the LSP requests ZPad makes. Each returns raw LSP structures;
// the app turns them into editor completions, hovers and locations.

// Completion asks for completions at a UTF-16 position.
func (c *Client) Completion(ctx context.Context, path string, pos Position) ([]CompletionItem, bool, error) {
	params := struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
		Position     Position               `json:"position"`
	}{TextDocument: TextDocumentIdentifier{URI: FileURI(absPath(path))}, Position: pos}
	var raw json.RawMessage
	if err := c.Call(ctx, "textDocument/completion", params, &raw); err != nil {
		return nil, false, err
	}
	// The result is either a CompletionList or a plain array of items.
	var list CompletionList
	if err := json.Unmarshal(raw, &list); err == nil && list.Items != nil {
		return list.Items, list.IsIncomplete, nil
	}
	var items []CompletionItem
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, false, err
	}
	return items, false, nil
}

// Hover asks for the documentation of the symbol at pos.
func (c *Client) Hover(ctx context.Context, path string, pos Position) (Hover, error) {
	params := struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
		Position     Position               `json:"position"`
	}{TextDocument: TextDocumentIdentifier{URI: FileURI(absPath(path))}, Position: pos}
	var result Hover
	err := c.Call(ctx, "textDocument/hover", params, &result)
	return result, err
}

// Definition asks where the symbol at pos is defined. A server may answer
// with one Location, a list, or nothing.
func (c *Client) Definition(ctx context.Context, path string, pos Position) ([]Location, error) {
	params := struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
		Position     Position               `json:"position"`
	}{TextDocument: TextDocumentIdentifier{URI: FileURI(absPath(path))}, Position: pos}
	var one Location
	if err := c.Call(ctx, "textDocument/definition", params, &one); err == nil && one.URI != "" {
		return []Location{one}, nil
	}
	var many []Location
	if err := c.Call(ctx, "textDocument/definition", params, &many); err != nil {
		return nil, err
	}
	return many, nil
}

// References asks for all uses of the symbol at pos, optionally including
// its declaration.
func (c *Client) References(ctx context.Context, path string, pos Position, includeDeclaration bool) ([]Location, error) {
	params := struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
		Position     Position               `json:"position"`
		Context      struct {
			IncludeDeclaration bool `json:"includeDeclaration"`
		} `json:"context"`
	}{TextDocument: TextDocumentIdentifier{URI: FileURI(absPath(path))}, Position: pos}
	params.Context.IncludeDeclaration = includeDeclaration
	var locations []Location
	err := c.Call(ctx, "textDocument/references", params, &locations)
	return locations, err
}

// PrepareCallHierarchy starts a call hierarchy request for pos.
func (c *Client) PrepareCallHierarchy(ctx context.Context, path string, pos Position) ([]CallHierarchyItem, error) {
	params := struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
		Position     Position               `json:"position"`
	}{TextDocument: TextDocumentIdentifier{URI: FileURI(absPath(path))}, Position: pos}
	var one CallHierarchyItem
	if err := c.Call(ctx, "textDocument/prepareCallHierarchy", params, &one); err == nil && one.URI != "" {
		return []CallHierarchyItem{one}, nil
	}
	var many []CallHierarchyItem
	if err := c.Call(ctx, "textDocument/prepareCallHierarchy", params, &many); err != nil {
		return nil, err
	}
	return many, nil
}

// IncomingCalls returns the callers of item.
func (c *Client) IncomingCalls(ctx context.Context, item CallHierarchyItem) ([]CallHierarchyIncomingCall, error) {
	params := struct {
		Item CallHierarchyItem `json:"item"`
	}{Item: item}
	var calls []CallHierarchyIncomingCall
	err := c.Call(ctx, "callHierarchy/incomingCalls", params, &calls)
	return calls, err
}

// Implementations asks where the interface at pos is implemented.
func (c *Client) Implementations(ctx context.Context, path string, pos Position) ([]Location, error) {
	params := struct {
		TextDocument TextDocumentIdentifier `json:"textDocument"`
		Position     Position               `json:"position"`
	}{TextDocument: TextDocumentIdentifier{URI: FileURI(absPath(path))}, Position: pos}
	var one Location
	if err := c.Call(ctx, "textDocument/implementation", params, &one); err == nil && one.URI != "" {
		return []Location{one}, nil
	}
	var many []Location
	if err := c.Call(ctx, "textDocument/implementation", params, &many); err != nil {
		return nil, err
	}
	return many, nil
}

// HoverText extracts plain text from a hover's contents, which may be a
// string, a MarkupContent, or an array of either.
func HoverText(contents json.RawMessage) string {
	if len(contents) == 0 {
		return ""
	}
	var markup MarkupContent
	if err := json.Unmarshal(contents, &markup); err == nil && markup.Value != "" {
		return markup.Value
	}
	var text string
	if err := json.Unmarshal(contents, &text); err == nil {
		return text
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(contents, &parts); err == nil {
		for _, part := range parts {
			if s := HoverText(part); s != "" {
				return s
			}
		}
	}
	var value struct{ Value string }
	if err := json.Unmarshal(contents, &value); err == nil {
		return value.Value
	}
	return ""
}
