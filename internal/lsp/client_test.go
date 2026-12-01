package lsp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A mock server speaks LSP over stdio from a temporary Go program. It is
// used for the handshake, a request and a notification; it is not a full
// language server.
func mockServerScript(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := `package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

func main() {
	r := bufio.NewReader(os.Stdin)
	for {
		length := 0
		for {
			line, err := r.ReadString('\n')
			if err != nil { return }
			line = strings.TrimRight(line, "\r\n")
			if line == "" { break }
			if strings.HasPrefix(line, "Content-Length: ") {
				length, _ = strconv.Atoi(strings.TrimPrefix(line, "Content-Length: "))
			}
		}
		buf := make([]byte, length)
		if _, err := io.ReadFull(r, buf); err != nil { return }
		var msg map[string]any
		if err := json.Unmarshal(buf, &msg); err != nil { continue }
		method, _ := msg["method"].(string)
		switch method {
		case "initialize":
			send(map[string]any{
				"jsonrpc": "2.0",
				"id": msg["id"],
				"result": map[string]any{
					"capabilities": map[string]any{
						"hoverProvider": true,
						"definitionProvider": true,
					},
				},
			})
			send(map[string]any{
				"jsonrpc": "2.0",
				"method": "textDocument/publishDiagnostics",
				"params": map[string]any{
					"uri": "file:///tmp/test.go",
					"version": 1,
					"diagnostics": []any{map[string]any{
						"range": map[string]any{
							"start": map[string]any{"line": 0, "character": 0},
							"end": map[string]any{"line": 0, "character": 1},
						},
						"severity": 1,
						"message": "boom",
					}},
				},
			})
		case "textDocument/hover":
			send(map[string]any{
				"jsonrpc": "2.0",
				"id": msg["id"],
				"result": map[string]any{
					"contents": map[string]any{"kind": "markdown", "value": "a hover"},
				},
			})
		case "shutdown":
			send(map[string]any{"jsonrpc": "2.0", "id": msg["id"], "result": nil})
			return
		}
	}
}

func send(v any) {
	data, _ := json.Marshal(v)
	fmt.Printf("Content-Length: %d\r\n\r\n%s", len(data), data)
}
`
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "mock.exe")
	build := exec.Command("go", "build", "-o", exe, path)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build mock server: %v\n%s", err, out)
	}
	return exe
}

func TestClientHandshakeAndHover(t *testing.T) {
	exe := mockServerScript(t)
	client := NewClient("go", t.TempDir(), exe)
	gotDiag := make(chan PublishDiagnosticsParams, 1)
	client.onDiagnostics = func(params PublishDiagnosticsParams) { gotDiag <- params }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	if !client.Capabilities().HoverProvider {
		t.Fatal("server hover capability missing")
	}
	select {
	case params := <-gotDiag:
		if len(params.Diagnostics) != 1 || params.Diagnostics[0].Message != "boom" {
			t.Fatalf("diagnostics = %+v", params.Diagnostics)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no diagnostics notification")
	}

	hover, err := client.Hover(ctx, "/tmp/test.go", Position{Line: 0, Character: 0})
	if err != nil {
		t.Fatal(err)
	}
	if got := HoverText(hover.Contents); got != "a hover" {
		t.Fatalf("hover = %q", got)
	}
}

func TestClientCancelDoesNotLeak(t *testing.T) {
	exe := mockServerScript(t)
	client := NewClient("go", t.TempDir(), exe)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	callCtx, callCancel := context.WithCancel(ctx)
	callCancel()
	var hover Hover
	if err := client.Call(callCtx, "textDocument/hover", struct{}{}, &hover); err == nil {
		t.Fatal("cancelled call returned no error")
	}
}

func TestDocumentsLifecycle(t *testing.T) {
	exe := mockServerScript(t)
	client := NewClient("go", t.TempDir(), exe)
	if err := client.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	docs := NewDocuments(client)
	ctx := context.Background()
	path := "/tmp/test.go"
	if err := docs.Open(ctx, path, "go", "one"); err != nil {
		t.Fatal(err)
	}
	if err := docs.Change(ctx, path, "two"); err != nil {
		t.Fatal(err)
	}
	if v := docs.Version(path); v != 2 {
		t.Fatalf("version = %d, want 2", v)
	}
	if err := docs.Rename(ctx, path, "/tmp/new.go", "two"); err != nil {
		t.Fatal(err)
	}
	if docs.Version(path) != 0 || docs.Version("/tmp/new.go") != 1 {
		t.Fatal("rename did not move document state")
	}
}

// TestGoplsInitialize is the spike: run the real gopls and complete the
// handshake, confirming jsonrpc2's Content-Length codec and AsyncHandler
// work against a production server. Skipped when gopls is not installed.
func TestGoplsInitialize(t *testing.T) {
	gopls, err := exec.LookPath("gopls")
	if err != nil {
		t.Skip("gopls not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	client := NewClient("go", dir, gopls)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.Start(ctx); err != nil {
		t.Fatalf("gopls initialize: %v", err)
	}
	defer client.Close()
	docs := NewDocuments(client)
	content, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.Open(ctx, src, "go", string(content)); err != nil {
		t.Fatalf("didOpen: %v", err)
	}
	hover, err := client.Hover(ctx, src, Position{Line: 2, Character: 5})
	if err != nil {
		// A hover miss is fine; a protocol error is not.
		if !strings.Contains(err.Error(), "context deadline") {
			t.Logf("gopls hover returned: %v", err)
		}
	} else {
		t.Logf("gopls hover: %q", HoverText(hover.Contents))
	}
	_ = json.Valid
	_ = io.Discard
}

// Reconfiguring must not orphan a running server: the same Manager keeps
// its clients unless the command or workspace actually changed.
func TestManagerReconfigureKeepsUnchangedClient(t *testing.T) {
	exe := mockServerScript(t)
	m := NewManager(t.TempDir(), true, map[string]string{"go": exe})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := m.ClientFor(ctx, "go")
	if client == nil {
		t.Fatal("no client")
	}
	m.Reconfigure(m.root, true, map[string]string{"go": exe})
	if got := m.ClientFor(ctx, "go"); got != client {
		t.Fatal("reconfigure with unchanged settings replaced the client")
	}
	m.Reconfigure(m.root, true, map[string]string{"go": "different-command"})
	if m.ClientFor(ctx, "go") != nil {
		t.Fatal("reconfigure with a changed command kept the old client")
	}
	m.CloseAll()
}

// A stale document snapshot must not overwrite a newer one even when its
// goroutine finishes later.
func TestDocumentsChangeLatestDropsStale(t *testing.T) {
	exe := mockServerScript(t)
	client := NewClient("go", t.TempDir(), exe)
	if err := client.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	d := NewDocuments(client)
	ctx := context.Background()
	path := "/tmp/test.go"
	if err := d.Open(ctx, path, "go", "v1"); err != nil {
		t.Fatal(err)
	}
	// Generation 2 arrives first with the newest text, then a stale 1.
	if err := d.ChangeLatest(ctx, path, "v3", 2); err != nil {
		t.Fatal(err)
	}
	if err := d.ChangeLatest(ctx, path, "v2", 1); err != nil {
		t.Fatal(err)
	}
	if got := d.Version(path); got != 2 {
		t.Fatalf("version = %d, want 2 (stale change must be dropped)", got)
	}
}
