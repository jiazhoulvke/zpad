package lsp

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

// Manager owns the language servers configured by the user. It is off by
// default: no server is started until enabled and a command is supplied for
// a language. Failures are recorded per (language, command) so a missing
// binary does not toast on every keystroke.
type Manager struct {
	mu        sync.Mutex
	enabled   bool
	root      string
	servers   map[string]string
	clients   map[string]*Client
	docs      map[string]*Documents
	diags     map[string]*Diagnostics
	lastError map[string]string
	onDiags   func(language, path string, ds []Diagnostic, version int)
}

func NewManager(root string, enabled bool, servers map[string]string) *Manager {
	if servers == nil {
		servers = map[string]string{}
	}
	return &Manager{
		enabled: enabled, root: root, servers: servers,
		clients: map[string]*Client{}, docs: map[string]*Documents{},
		diags: map[string]*Diagnostics{}, lastError: map[string]string{},
	}
}

// SetOnDiagnostics installs the callback that hands diagnostics to the app.
func (m *Manager) SetOnDiagnostics(fn func(language, path string, ds []Diagnostic, version int)) {
	m.mu.Lock()
	m.onDiags = fn
	m.mu.Unlock()
}

// Reconfigure updates the manager in place, closing and forgetting the
// clients whose command changed or whose language is no longer configured.
// Unlike creating a new Manager, this never orphans a running server: the
// old clients are shut down and the onDiags callback stays installed.
func (m *Manager) Reconfigure(root string, enabled bool, servers map[string]string) {
	if servers == nil {
		servers = map[string]string{}
	}
	m.mu.Lock()
	oldServers := m.servers
	oldRoot := m.root
	m.root, m.enabled, m.servers = root, enabled, servers

	// A server keyed by language depends on the command, the workspace root
	// and the enabled flag. Any change means the old client must go.
	for language, client := range m.clients {
		command := servers[language]
		if !enabled || command == "" || command != oldServers[language] || root != oldRoot {
			delete(m.clients, language)
			delete(m.docs, language)
			delete(m.diags, language)
			m.mu.Unlock()
			client.Close()
			m.mu.Lock()
		}
	}
	m.mu.Unlock()
}

// SetEnabled turns the manager on or off. Turning it off closes every server.
func (m *Manager) SetEnabled(enabled bool) {
	m.mu.Lock()
	m.enabled = enabled
	m.mu.Unlock()
	if !enabled {
		m.CloseAll()
	}
}

// Enabled reports whether language servers may run.
func (m *Manager) Enabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enabled
}

// CommandFor returns the configured command for language, split into the
// executable and its arguments. No shell is involved.
func CommandFor(command string) (string, []string) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", nil
	}
	parts := strings.Fields(command)
	return parts[0], parts[1:]
}

// ClientFor returns the running client for language, starting it on first
// use. It returns nil when LSP is disabled, no command is configured, or the
// server cannot be started; the reason is kept in ErrorFor.
func (m *Manager) ClientFor(ctx context.Context, language string) *Client {
	m.mu.Lock()
	if !m.enabled {
		m.mu.Unlock()
		return nil
	}
	if client := m.clients[language]; client != nil && !client.Closed() {
		m.mu.Unlock()
		return client
	}
	command := m.servers[language]
	name, args := CommandFor(command)
	if name == "" {
		m.mu.Unlock()
		return nil
	}
	// Remember the callback while the lock is held; Start does not need it.
	onDiags := m.onDiags
	m.mu.Unlock()

	client := NewClient(language, m.root, name, args...)
	client.onDiagnostics = func(params PublishDiagnosticsParams) {
		if onDiags == nil {
			return
		}
		onDiags(language, params.URI.Path(), params.Diagnostics, params.Version)
	}
	client.onServerRequest = func(method string, _ json.RawMessage) (any, bool) {
		switch method {
		case "workspace/configuration":
			return []any{map[string]any{}}, true
		case "client/registerCapability", "client/unregisterCapability":
			return nil, true
		}
		return nil, false
	}
	if err := client.Start(ctx); err != nil {
		m.recordError(language, command, err)
		client.Close()
		return nil
	}
	m.mu.Lock()
	// Another goroutine may have started one while we were handshaking.
	if existing := m.clients[language]; existing != nil && !existing.Closed() {
		m.mu.Unlock()
		client.Close()
		return existing
	}
	m.clients[language] = client
	docs, diags := NewDocuments(client), NewDiagnostics(nil)
	diags.documents = docs
	m.docs[language], m.diags[language] = docs, diags
	m.mu.Unlock()
	m.clearError(language, command)
	return client
}

// DocumentsFor returns the document tracker of a language's server.
func (m *Manager) DocumentsFor(language string) *Documents {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.docs[language]
}

// DiagnosticsFor returns the diagnostics cache of a language's server.
func (m *Manager) DiagnosticsFor(language string) *Diagnostics {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.diags[language]
}

// ErrorFor returns the last startup error keyed by (language, command).
func (m *Manager) ErrorFor(language string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastError[language+":"+m.servers[language]]
}

func (m *Manager) recordError(language, command string, err error) {
	m.mu.Lock()
	m.lastError[language+":"+command] = err.Error()
	m.mu.Unlock()
}

func (m *Manager) clearError(language, command string) {
	m.mu.Lock()
	delete(m.lastError, language+":"+command)
	m.mu.Unlock()
}

// Restart closes and forgets a server so the next ClientFor starts a fresh
// one with the current settings.
func (m *Manager) Restart(language string) {
	m.mu.Lock()
	client := m.clients[language]
	delete(m.clients, language)
	delete(m.docs, language)
	delete(m.diags, language)
	m.mu.Unlock()
	if client != nil {
		client.Close()
	}
}

// CloseAll shuts down every server.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	clients := make([]*Client, 0, len(m.clients))
	for _, client := range m.clients {
		clients = append(clients, client)
	}
	m.clients = map[string]*Client{}
	m.docs = map[string]*Documents{}
	m.diags = map[string]*Diagnostics{}
	m.mu.Unlock()
	for _, client := range clients {
		client.Close()
	}
}

// ServerStatus is one configured language's state, for the status menu.
type ServerStatus struct {
	Language string
	Command  string
	Running  bool
	Error    string
}

// Statuses returns the state of every configured language server. The list
// is sorted by language id so the menu is stable.
func (m *Manager) Statuses() []ServerStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ServerStatus, 0, len(m.servers))
	for language, command := range m.servers {
		client := m.clients[language]
		out = append(out, ServerStatus{
			Language: language,
			Command:  command,
			Running:  client != nil && !client.Closed(),
			Error:    m.lastError[language+":"+command],
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Language < out[j].Language })
	return out
}

// Root returns the workspace root the manager starts servers in.
func (m *Manager) Root() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.root
}
