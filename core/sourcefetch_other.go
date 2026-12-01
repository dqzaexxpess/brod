//go:build !linux && !windows

package core

func osVersion() string { return "" }
