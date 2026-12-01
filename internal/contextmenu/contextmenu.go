// Package contextmenu installs and removes the OS shell's "Open in ZPad"
// context menu for folders. ZPad opens a folder argument as its workspace,
// so the menu only needs to invoke the app with the folder path.
package contextmenu

// Supported reports whether the current platform can install the shell
// context menu.
func Supported() bool { return supported() }

// Installed reports whether the menu is currently registered and points
// at this executable. stale is true when a menu exists but points at an
// older ZPad path, so the user knows to repair it.
func Installed() (isInstalled, stale bool, err error) { return installed() }

// Add registers the context menu for the current user.
func Add() error { return add() }

// Remove unregisters the context menu for the current user.
func Remove() error { return remove() }
