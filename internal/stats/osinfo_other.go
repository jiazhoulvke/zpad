//go:build !darwin && !linux && !windows

package stats

func osVersion() string { return "" }
