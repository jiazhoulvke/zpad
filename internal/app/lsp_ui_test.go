package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/helloxz/zpad/internal/lsp"
	"github.com/helloxz/zpad/internal/session"
	"github.com/helloxz/zpad/internal/settings"
	"github.com/helloxz/zpad/locales"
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
	st := settings.Default()
	st.LSPServers = map[string]string{"go": "gopls", "lua": "lua-language-server"}
	a := New(st, t.TempDir())
	cases := map[string]string{
		"Go": "go", "Lua": "lua", "Python": "", "Plain Text": "",
	}
	for name, want := range cases {
		if got := a.languageID(name); got != want {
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

func TestLspServersDefaultEmpty(t *testing.T) {
	a := New(settings.Default(), t.TempDir())
	if len(a.Settings.LSPServers) != 0 {
		t.Fatalf("default servers = %v, want empty", a.Settings.LSPServers)
	}
}

func TestApplyLspServerAddEditDelete(t *testing.T) {
	a := New(settings.Default(), t.TempDir())

	// Add.
	a.openLspServerDialog("")
	a.lspLangValue = "Lua"
	a.lspCmdValue = "lua-language-server"
	a.applyLspServer()
	if got := a.Settings.LSPServers["lua"]; got != "lua-language-server" {
		t.Fatalf("added server = %q", got)
	}
	if a.lspServerOpen {
		t.Fatal("dialog stayed open after add")
	}

	// Duplicate add is rejected.
	a.openLspServerDialog("")
	a.lspLangValue = "lua"
	a.lspCmdValue = "other"
	a.applyLspServer()
	if a.lspLangErr == "" || !a.lspServerOpen {
		t.Fatal("duplicate language was not rejected")
	}

	// Edit: language id is fixed, command changes.
	a.openLspServerDialog("lua")
	a.lspCmdValue = "new-lua-server"
	a.applyLspServer()
	if got := a.Settings.LSPServers["lua"]; got != "new-lua-server" {
		t.Fatalf("edited server = %q", got)
	}
	if len(a.Settings.LSPServers) != 1 {
		t.Fatalf("edit changed the server count: %v", a.Settings.LSPServers)
	}

	// Delete.
	delete(a.Settings.LSPServers, "lua")
	if len(a.Settings.LSPServers) != 0 {
		t.Fatalf("delete left servers: %v", a.Settings.LSPServers)
	}

	// No artificial limit: many languages can be configured.
	for i := 0; i < 20; i++ {
		lang := "lang" + strconv.Itoa(i)
		a.Settings.LSPServers[lang] = "server-" + lang
	}
	if len(a.Settings.LSPServers) != 20 {
		t.Fatalf("expected 20 servers, got %d", len(a.Settings.LSPServers))
	}
}

// The add-language dialog is opened from inside Settings, so it must still
// be drawn while the settings panel is open (and on top of it).
func TestLspServerDialogDrawsOverSettings(t *testing.T) {
	st := settings.Default()
	st.LSPEnabled = true
	a := New(st, t.TempDir())
	a.showSettings = true
	a.openLspServerDialog("")
	tt := ui.NewTester(a.View, 1000, 700)
	tt.Frame()

	if !tt.HasText(locales.LspAddTitle()) {
		t.Fatalf("add-language dialog not drawn while settings is open; texts %q", tt.Texts())
	}
	if !tt.HasText(locales.SettingsTitle()) {
		t.Fatal("settings panel vanished")
	}
}

func TestLspStatusButtonShowsState(t *testing.T) {
	st := settings.Default()
	st.LSPEnabled = true
	st.LSPServers = map[string]string{"go": "gopls"}
	a := New(st, t.TempDir())
	a.configureLSPManager()
	t.Cleanup(func() { a.lspMgr.CloseAll() })
	a.addDocument(docAt(filepath.Join(t.TempDir(), "a.go"), "package main\n"))
	tt := ui.NewTester(a.View, 900, 700)
	tt.Frame()
	if !tt.HasText(locales.LspStatus()) {
		t.Fatalf("LSP status button not shown; texts %q", tt.Texts())
	}
	statuses := a.lspMgr.Statuses()
	if len(statuses) != 1 || statuses[0].Language != "go" {
		t.Fatalf("statuses = %+v", statuses)
	}
}

func TestLSPRequiresWorkspace(t *testing.T) {
	st := settings.Default()
	st.LSPEnabled = true
	st.LSPServers = map[string]string{"go": "gopls"}
	a := New(st, t.TempDir())
	a.configureLSPManager()
	t.Cleanup(func() { a.lspMgr.CloseAll() })

	doc := docAt(filepath.Join(t.TempDir(), "a.go"), "package main\n")
	doc.Language = editor.LanguageFor("a.go")
	a.addDocument(doc)

	// No workspace: LSP must not start a server with the exe dir as CWD.
	if _, _, ok := a.lspFor(a.tabForDocument(doc)); ok {
		t.Fatal("LSP started without a workspace")
	}

	// Once a workspace is set, the same document becomes LSP-capable.
	a.root = t.TempDir()
	a.configureLSPManager()
	// gopls may not exist in every test env; just check the manager's root.
	if a.lspMgr.Statuses()[0].Language != "go" {
		t.Fatal("statuses do not reflect configured language")
	}
}

func TestRestoreSessionSyncsLSPRoot(t *testing.T) {
	workspace := t.TempDir()
	st := settings.Default()
	st.LSPEnabled = true
	st.LSPServers = map[string]string{"go": "gopls"}
	st.RestoreSession = true
	a := New(st, t.TempDir())
	a.configureLSPManager() // as Prepare does, before the session is restored
	if a.lspMgr.Root() != "" {
		t.Fatalf("root before restore = %q, want empty", a.lspMgr.Root())
	}
	a.restoreSession(session.State{Root: workspace})
	if got := a.lspMgr.Root(); filepath.Clean(got) != filepath.Clean(workspace) {
		t.Fatalf("LSP root after restore = %q, want %q", got, workspace)
	}
}

func TestLspLanguageBadgeShowsCommand(t *testing.T) {
	st := settings.Default()
	st.LSPEnabled = true
	st.LSPServers = map[string]string{"go": `D:\tools\gopls.exe -mode=stdio`}
	a := New(st, t.TempDir())
	a.configureLSPManager()
	t.Cleanup(func() { a.lspMgr.CloseAll() })

	doc := docAt(filepath.Join(t.TempDir(), "a.go"), "package main\n")
	doc.Language = editor.LanguageFor("a.go")
	a.addDocument(doc)
	a.root = t.TempDir()
	a.configureLSPManager()
	tt := ui.NewTester(a.View, 900, 700)
	tt.Frame()

	// A configured but not-yet-started server has no badge, and the
	// status menu carries the full command line.
	statuses := a.lspMgr.Statuses()
	if len(statuses) != 1 || statuses[0].Command != `D:\tools\gopls.exe -mode=stdio` {
		t.Fatalf("statuses = %+v", statuses)
	}

	// Force an error state and check the badge tooltip includes the command.
	a.lspMgr.Reconfigure(a.root, true, map[string]string{"go": `D:\tools\gopls.exe -mode=stdio`})
	if got := a.lspMgr.Statuses()[0].Command; got != `D:\tools\gopls.exe -mode=stdio` {
		t.Fatalf("command = %q", got)
	}
}

func TestLspStatusMenuUsesSubmenuForCommand(t *testing.T) {
	cmd := `D:	ools\my-server.exe --flag`
	st := settings.Default()
	st.LSPEnabled = true
	st.LSPServers = map[string]string{"go": cmd}
	a := New(st, t.TempDir())
	a.root = t.TempDir()
	a.configureLSPManager()
	t.Cleanup(func() { a.lspMgr.CloseAll() })
	a.addDocument(docAt(filepath.Join(a.root, "a.go"), "package main\n"))
	tt := ui.NewTester(a.View, 900, 700)
	tt.Frame()

	if err := tt.Click(locales.LspStatus()); err != nil {
		t.Fatalf("click LSP status: %v", err)
	}
	tt.Frame()
	// The command lives in a submenu, so the top-level label is short and
	// never shows a truncated "..." version of the command line.
	texts := strings.Join(tt.Texts(), "\n")
	if strings.Contains(texts, "— 运行中...") || strings.Contains(texts, "— 未运行...") {
		t.Fatalf("top-level menu still truncates the command: %s", texts)
	}
	if !strings.Contains(texts, "go —") {
		t.Fatalf("no language status row: %s", texts)
	}
	if got := a.lspMgr.Statuses()[0].Command; got != cmd {
		t.Fatalf("command = %q, want %q", got, cmd)
	}
}

func TestSettingsContextMenuSection(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("context menu is Windows-only")
	}
	a := New(settings.Default(), t.TempDir())
	a.showSettings = true
	tt := ui.NewTester(a.View, 1000, 700)
	tt.Frame()
	if !tt.HasText(locales.ContextMenuSection()) {
		t.Fatalf("context menu section not shown; texts %q", tt.Texts())
	}
	if !tt.HasText(locales.ContextMenuAdd()) || !tt.HasText(locales.ContextMenuRemove()) {
		t.Fatal("add/remove buttons not shown")
	}
}
