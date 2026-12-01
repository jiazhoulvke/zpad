//go:build !windows

package contextmenu

func supported() bool          { return false }
func installed() (bool, error) { return false, nil }
func add() error               { return nil }
func remove() error            { return nil }
