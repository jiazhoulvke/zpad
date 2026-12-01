package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/helloxz/zpad/internal/lsp"
	"github.com/helloxz/zpad/internal/settings"
)

// lspMockServer is the same shape as the core package's mock, but here it
// answers a definition request so the app's navigation wiring can be tested.
func lspMockServer(t *testing.T, target string) string {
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
		switch msg["method"] {
		case "initialize":
			send(map[string]any{"jsonrpc":"2.0", "id":msg["id"], "result":map[string]any{
				"capabilities":map[string]any{"hoverProvider":true, "definitionProvider":true, "referencesProvider":true},
			}})
		case "textDocument/definition":
			send(map[string]any{"jsonrpc":"2.0", "id":msg["id"], "result":map[string]any{
				"uri":"` + target + `", "range":map[string]any{
					"start":map[string]any{"line":1,"character":0}, "end":map[string]any{"line":1,"character":1},
				},
			}})
		case "textDocument/completion":
			send(map[string]any{"jsonrpc":"2.0", "id":msg["id"], "result":map[string]any{
				"isIncomplete":false, "items":[]any{map[string]any{"label":"mockItem","kind":3}},
			}})
		case "textDocument/hover":
			send(map[string]any{"jsonrpc":"2.0", "id":msg["id"], "result":map[string]any{
				"contents":map[string]any{"kind":"markdown","value":"mock hover"},
			}})
		case "shutdown":
			send(map[string]any{"jsonrpc":"2.0", "id":msg["id"], "result":nil})
			return
		}
	}
}

func send(v any) { d,_ := json.Marshal(v); fmt.Printf("Content-Length: %d\r\n\r\n%s", len(d), d) }
`
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "mock.exe")
	build := exec.Command("go", "build", "-o", exe, path)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build mock: %v\n%s", err, out)
	}
	return exe
}

func TestLSPDefinitionPushesNavigationHistory(t *testing.T) {
	dir := t.TempDir()
	fromPath := filepath.Join(dir, "from.go")
	toPath := filepath.Join(dir, "to.go")
	if err := os.WriteFile(toPath, []byte("package main\n\nfunc target() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mock := lspMockServer(t, string(lsp.FileURI(toPath)))

	st := settings.Default()
	st.LSPEnabled = true
	st.LSPServers = map[string]string{"go": mock}
	a := New(st, dir)
	a.root = dir
	a.configureLSPManager()
	t.Cleanup(func() { a.lspMgr.CloseAll() })
	doc := docAt(fromPath, "package main\n\nfunc F() { mockCall() }\n")
	doc.Language = editor.LanguageFor(fromPath)
	a.addDocument(doc)
	tt := ui.NewTester(a.View, 900, 700)
	for range 3 {
		tt.Frame()
	}

	tab := a.tabForDocument(a.findDocument(fromPath))
	if tab == nil {
		t.Fatal("no tab")
	}
	// Drive OnDefinition directly; the mock returns toPath line 1.
	tab.state.Cursor()
	tab.state.Run(editor.GoToDefinition)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(a.navBack) == 0 {
		time.Sleep(20 * time.Millisecond)
		tt.Frame()
	}
	if len(a.navBack) == 0 {
		t.Fatal("definition jump did not push navigation history")
	}
	if a.navBack[0].path != fromPath {
		t.Fatalf("history starts at %q, want %q", a.navBack[0].path, fromPath)
	}
	a.navigateBack()
	tt.Frame()
	if a.tabForDocument(a.findDocument(fromPath)) == nil {
		t.Fatal("back did not return to the source file")
	}
}

func TestLanguageIDMapping(t *testing.T) {
	cases := map[string]string{
		"Go": "go", "TypeScript": "typescript", "Python": "python", "Plain Text": "",
	}
	for name, want := range cases {
		if got := languageID(name); got != want {
			t.Errorf("languageID(%q) = %q, want %q", name, got, want)
		}
	}
}

// The reference panel must not overwrite the search panel's list state.
func TestReferencePanelUsesItsOwnListState(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	a.searchList.Selected = &a.searchSel
	a.searchList.Label = func(int) string { return "search-label" }

	a.refKind = refReferences
	a.refRows = []refRow{{path: "/tmp/x.go", line: 0, col: 0, text: "x"}}
	tt := ui.NewTester(a.View, 900, 700)
	a.refOpen = true
	tt.Frame()

	if got := a.searchList.Label(0); got != "search-label" {
		t.Fatalf("search list label was overwritten to %q", got)
	}
	if a.refList.Selected != &a.refSel {
		t.Fatal("reference list is not bound to its own selection")
	}
}

func TestCompletionKindMapping(t *testing.T) {
	// LSP CompletionItemKind numbers -> MyGo's subset.
	cases := []struct {
		lsp  int
		want editor.CompletionKind
	}{
		{1, editor.CompletionText},
		{2, editor.CompletionKeyword},
		{3, editor.CompletionFunction},
		{5, editor.CompletionField},
		{6, editor.CompletionVariable},
		{9, editor.CompletionModule},
		{12, editor.CompletionFunction},
		{14, editor.CompletionConstant},
		{16, editor.CompletionSnippet},
		{99, editor.CompletionText},
	}
	for _, c := range cases {
		if got := completionKind(c.lsp); got != c.want {
			t.Errorf("completionKind(%d) = %d, want %d", c.lsp, got, c.want)
		}
	}
}
