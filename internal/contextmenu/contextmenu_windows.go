//go:build windows

package contextmenu

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// The menu appears both when right-clicking a folder and when right-clicking
// the empty background of a folder. Both point to the current user's hive,
// so no administrator rights are needed.
//
// These are variables, not constants, so tests can point them at throwaway
// keys under HKCU. A test run must never add to or remove the user's real
// Explorer menu.
var (
	folderKey     = `Software\Classes\Directory\shell\ZPad`
	backgroundKey = `Software\Classes\Directory\Background\shell\ZPad`
)

const menuLabel = "Open in ZPad"

func supported() bool { return true }

func installed() (bool, bool, error) {
	exe, err := os.Executable()
	if err != nil {
		return false, false, err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return false, false, err
	}
	for _, root := range []string{folderKey, backgroundKey} {
		key, err := registry.OpenKey(registry.CURRENT_USER, root+`\command`, registry.QUERY_VALUE)
		if err == registry.ErrNotExist {
			return false, false, nil
		}
		if err != nil {
			return false, false, err
		}
		value, _, err := key.GetStringValue("")
		key.Close()
		if err != nil {
			return false, false, err
		}
		if !commandMatches(value, exe) {
			return false, true, nil // a menu exists, but points elsewhere
		}
		// An install from before the icon was added is incomplete: report
		// it as not installed so "Add" refreshes it with the icon.
		menuKey, err := registry.OpenKey(registry.CURRENT_USER, root, registry.QUERY_VALUE)
		if err == registry.ErrNotExist {
			return false, true, nil
		}
		if err != nil {
			return false, false, err
		}
		icon, _, err := menuKey.GetStringValue("Icon")
		menuKey.Close()
		if err != nil || icon != `"`+exe+`",0` {
			return false, true, nil
		}
	}
	return true, false, nil
}

func add() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}
	command := commandLine(exe)
	for _, root := range []string{folderKey, backgroundKey} {
		if err := writeMenu(root, command, exe); err != nil {
			return err
		}
	}
	return nil
}

func remove() error {
	var firstErr error
	for _, root := range []string{folderKey, backgroundKey} {
		if err := registry.DeleteKey(registry.CURRENT_USER, root+`\command`); err != nil && !errors.Is(err, registry.ErrNotExist) {
			if firstErr == nil {
				firstErr = err
			}
		}
		if err := registry.DeleteKey(registry.CURRENT_USER, root); err != nil && !errors.Is(err, registry.ErrNotExist) {
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func writeMenu(root, command, exe string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, root, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("create %s: %w", root, err)
	}
	if err := key.SetStringValue("", menuLabel); err != nil {
		key.Close()
		return fmt.Errorf("label %s: %w", root, err)
	}
	// Explorer shows the app's own icon next to the menu entry. The
	// executable carries it as resource 0 (see resources/).
	if err := key.SetStringValue("Icon", `"`+exe+`",0`); err != nil {
		key.Close()
		return fmt.Errorf("icon %s: %w", root, err)
	}
	key.Close()

	cmdKey, _, err := registry.CreateKey(registry.CURRENT_USER, root+`\command`, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("create %s command: %w", root, err)
	}
	defer cmdKey.Close()
	if err := cmdKey.SetStringValue("", command); err != nil {
		return fmt.Errorf("command %s: %w", root, err)
	}
	return nil
}

// commandLine quotes the exe path and passes the folder the user clicked.
// %V is the folder path for both the folder and background menus.
func commandLine(exe string) string {
	return `"` + exe + `" "%V"`
}

func commandMatches(value, exe string) bool {
	want := strings.ToLower(commandLine(exe))
	return strings.ToLower(strings.TrimSpace(value)) == want
}
