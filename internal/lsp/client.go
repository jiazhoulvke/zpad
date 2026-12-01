package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/sourcegraph/jsonrpc2"
)

// Client owns one language server process and its JSON-RPC connection. The
// server is started with exec.Command(name, args...): no shell, so a command
// from settings cannot inject extra processes. All calls are made from the
// app's worker goroutines and their results are delivered back to the caller.
type Client struct {
	language string
	command  string
	args     []string
	root     string

	cmd    *exec.Cmd
	stdin  io.WriteCloser
	conn   *jsonrpc2.Conn
	cancel context.CancelFunc

	mu      sync.Mutex
	closed  bool
	caps    ServerCapabilities
	handler *handler

	// onDiagnostics is set by the app before the client starts; it runs on
	// the connection's goroutine, so the app must marshal to the UI thread.
	onDiagnostics func(PublishDiagnosticsParams)
	// onServerRequest handles a request the server sends to us. Returning
	// false leaves it unanswered with MethodNotFound.
	onServerRequest func(method string, params json.RawMessage) (any, bool)
}

// NewClient describes a server without starting it.
func NewClient(language, root, command string, args ...string) *Client {
	return &Client{language: language, root: root, command: command, args: args}
}

// Start spawns the server and performs the initialize handshake.
func (c *Client) Start(ctx context.Context) error {
	if c.command == "" {
		return errors.New("lsp: empty server command")
	}
	c.cmd = exec.Command(c.command, c.args...)
	hideConsole(c.cmd)
	if c.root != "" {
		c.cmd.Dir = c.root
	}
	stdin, err := c.cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := c.cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return err
	}
	c.cmd.Stderr = io.Discard
	if err := c.cmd.Start(); err != nil {
		return err
	}
	c.stdin = stdin

	h := &handler{client: c}
	c.handler = h
	stream := jsonrpc2.NewBufferedStream(&stdioConn{Reader: stdout, Writer: stdin, Closer: stdin},
		jsonrpc2.VSCodeObjectCodec{})
	ctx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.conn = jsonrpc2.NewConn(ctx, stream, jsonrpc2.AsyncHandler(h))

	params := InitializeParams{
		ProcessID:    -1,
		RootURI:      FileURI(c.root),
		Capabilities: c.capabilities(),
	}
	if c.root != "" {
		params.WorkspaceFolders = []WorkspaceFolder{{URI: FileURI(c.root), Name: filepath.Base(c.root)}}
	}
	var result InitializeResult
	callCtx, callCancel := context.WithTimeout(ctx, handshakeTimeout)
	defer callCancel()
	if err := c.conn.Call(callCtx, "initialize", params, &result); err != nil {
		c.Close()
		return fmt.Errorf("lsp: initialize %s: %w", c.language, err)
	}
	c.mu.Lock()
	c.caps = result.Capabilities
	c.mu.Unlock()

	if err := c.conn.Notify(ctx, "initialized", struct{}{}); err != nil {
		log.Printf("lsp: initialized notification for %s: %v", c.language, err)
	}
	return nil
}

func (c *Client) capabilities() ClientCapabilities {
	cc := ClientCapabilities{}
	cc.TextDocument.Completion.CompletionItem.SnippetSupport = false
	cc.TextDocument.Completion.CompletionItem.DocumentationFormat = []string{"markdown", "plaintext"}
	cc.Workspace.Configuration = true
	cc.Workspace.WorkspaceFolders = true
	return cc
}

// Call sends a request and waits for its result. The caller's context can
// cancel an in-flight request, which is how a debounced completion is
// superseded without leaving work on the server.
func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	c.mu.Lock()
	conn := c.conn
	closed := c.closed
	c.mu.Unlock()
	if conn == nil || closed {
		return ErrClosed
	}
	return conn.Call(ctx, method, params, result)
}

// Notify sends a notification; there is no response to wait for.
func (c *Client) Notify(ctx context.Context, method string, params any) error {
	c.mu.Lock()
	conn := c.conn
	closed := c.closed
	c.mu.Unlock()
	if conn == nil || closed {
		return ErrClosed
	}
	return conn.Notify(ctx, method, params)
}

// Capabilities returns what the server said it supports.
func (c *Client) Capabilities() ServerCapabilities {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.caps
}

// Closed reports whether the client has been closed.
func (c *Client) Closed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// Close shuts down the connection and the process. It is safe to call twice.
func (c *Client) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	conn := c.conn
	cancel := c.cancel
	cmd := c.cmd
	c.mu.Unlock()

	if conn != nil {
		// LSP requires shutdown then exit before the process is killed,
		// so the server can flush its caches and child processes.
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = conn.Call(shutdownCtx, "shutdown", nil, nil)
		_ = conn.Notify(context.Background(), "exit", nil)
		shutdownCancel()
		_ = conn.Close()
	}
	if cancel != nil {
		cancel()
	}
	if cmd != nil && cmd.Process != nil {
		// Give a server that answered shutdown a moment to exit on its own:
		// a clean exit also reaps the children it spawned (e.g. go list).
		done := make(chan struct{})
		go func() {
			_, _ = cmd.Process.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
			_ = cmd.Process.Kill()
			<-done
		}
	}
}

var ErrClosed = errors.New("lsp: client closed")

const handshakeTimeout = 10 * time.Second

// stdioConn joins the child's stdout and stdin into one io.ReadWriteCloser,
// which jsonrpc2.NewBufferedStream needs.
type stdioConn struct {
	io.Reader
	io.Writer
	io.Closer
}

// handler receives everything the server sends us. jsonrpc2's Handler is
// called with the connection's read loop blocked, so a request that needs
// to call the server back must be handled in its own goroutine; the client
// wraps us in jsonrpc2.AsyncHandler for that reason.
type handler struct {
	client *Client
}

func (h *handler) Handle(ctx context.Context, conn *jsonrpc2.Conn, req *jsonrpc2.Request) {
	if !req.Notif {
		h.handleCall(ctx, conn, req)
		return
	}
	h.handleNotify(req)
}

func (h *handler) handleCall(ctx context.Context, conn *jsonrpc2.Conn, req *jsonrpc2.Request) {
	client := h.client
	if client.onServerRequest == nil {
		_ = conn.ReplyWithError(ctx, req.ID, &jsonrpc2.Error{
			Code: jsonrpc2.CodeMethodNotFound, Message: "not supported by zpad",
		})
		return
	}
	// A server request such as workspace/configuration may itself need a
	// round trip to the server; keep the read loop free.
	go func() {
		var params json.RawMessage
		if req.Params != nil {
			params = *req.Params
		}
		result, ok := client.onServerRequest(req.Method, params)
		if !ok {
			_ = conn.ReplyWithError(context.Background(), req.ID, &jsonrpc2.Error{
				Code: jsonrpc2.CodeMethodNotFound, Message: "not supported by zpad",
			})
			return
		}
		_ = conn.Reply(context.Background(), req.ID, result)
	}()
}

func (h *handler) handleNotify(req *jsonrpc2.Request) {
	if req.Method != "textDocument/publishDiagnostics" || req.Params == nil {
		return
	}
	var params PublishDiagnosticsParams
	if err := json.Unmarshal(*req.Params, &params); err != nil {
		log.Printf("lsp: bad publishDiagnostics: %v", err)
		return
	}
	if h.client.onDiagnostics != nil {
		h.client.onDiagnostics(params)
	}
}
