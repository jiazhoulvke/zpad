//go:build !windows

package lsp

import "os/exec"

// hideConsole is a no-op off Windows: only Windows creates a console window
// for a child process started by a GUI app.
func hideConsole(cmd *exec.Cmd) {}
