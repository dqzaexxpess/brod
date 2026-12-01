//go:build !windows

package main

// announceStartupFailure: вне Windows у демона есть stderr, отдельного сообщения не нужно.
func announceStartupFailure(string) {}
